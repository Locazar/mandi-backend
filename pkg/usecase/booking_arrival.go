package usecase

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	svcbooking "github.com/rohit221990/mandi-backend/pkg/service/booking"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

var (
	ErrNoShowWindowClosed = errors.New("it is too late to change this no-show")
	ErrNextSlotBusy       = errors.New("the next booking starts too soon to serve in full")
	ErrNoNextSlot         = errors.New("there is no free slot left today")
	ErrNotLate            = errors.New("this customer is not late")
)

// Late actions the owner can pick for a customer who arrived past the grace period.
const (
	LateShorten  = "SHORTEN"
	LateFull     = "FULL"
	LateNextSlot = "NEXT_SLOT"
)

const sweepLookback = 48 * time.Hour

// lazyCfg resolves a booking's config at most once, and only when asked.
type lazyCfg struct {
	uc  *bookingUseCase
	ctx context.Context
	b   *domain.Booking
	cfg svcbooking.ResolvedConfig
	err error
	ok  bool
}

func (uc *bookingUseCase) lazy(ctx context.Context, b *domain.Booking) *lazyCfg {
	return &lazyCfg{uc: uc, ctx: ctx, b: b}
}

func (l *lazyCfg) get() (svcbooking.ResolvedConfig, error) {
	if !l.ok {
		l.cfg, l.err = l.uc.bookingCfg(l.ctx, l.b)
		l.ok = true
	}
	return l.cfg, l.err
}

// noShowChangeAllowed enforces the time limits on leaving NO_SHOW: undo within
// the undo window, change to completed within the change window. Only the
// owner (or the system, never) may do either.
func noShowChangeAllowed(cfg svcbooking.ResolvedConfig, b *domain.Booking, to domain.BookingStatus, actor domain.BookingEventActor, now time.Time) error {
	if actor != domain.ActorSeller {
		return ErrInvalidTransition
	}
	if b.NoShowAt == nil {
		// Marked before no-show times were recorded: only the longer window applies.
		return nil
	}
	var limit time.Duration
	switch to {
	case domain.BookingConfirmed:
		limit = time.Duration(cfg.Int("noshow.undoWindowMin")) * time.Minute
	case domain.BookingCompleted:
		limit = time.Duration(cfg.Int("noshow.completeWindowHours")) * time.Hour
	default:
		return ErrInvalidTransition
	}
	if now.After(b.NoShowAt.Add(limit)) {
		return ErrNoShowWindowClosed
	}
	return nil
}

// onCheckIn records how late the customer is and, when the shop chose an
// automatic answer, applies it. Within the grace period lateness is recorded
// but changes nothing. With "ask me each time" the owner decides afterwards
// (LateOptions / ApplyLateAction).
func (uc *bookingUseCase) onCheckIn(ctx context.Context, l *lazyCfg, b *domain.Booking, now time.Time) (autoAction string, err error) {
	if b.StartAt == nil || !now.After(*b.StartAt) {
		return "", nil // early or on time
	}
	cfg, err := l.get()
	if err != nil {
		return "", err
	}
	late := int(now.Sub(*b.StartAt) / time.Minute)
	b.LateMinutes = late
	if late <= cfg.Int("late.graceMin") {
		return "", nil
	}
	switch a := cfg.String("late.action"); a {
	case "SHORTEN":
		return LateShorten, nil
	case "FULL":
		return LateFull, nil
	}
	return "", nil // ASK: the owner chooses with one tap
}

// shortenToFit makes the service fit the booked slot: it starts now and still
// ends when the booking was due to end.
func shortenToFit(b *domain.Booking, now time.Time) error {
	if b.EndAt == nil || !b.EndAt.After(now) {
		return fmt.Errorf("%w: no time is left in this slot", ErrInvalidInput)
	}
	b.PlannedDurationMin = int(b.EndAt.Sub(now) / time.Minute)
	if b.PlannedDurationMin < 1 {
		return fmt.Errorf("%w: no time is left in this slot", ErrInvalidInput)
	}
	return nil
}

// nextBookingStart is when the provider's next booking after b begins, if any.
func (uc *bookingUseCase) nextBookingStart(ctx context.Context, b *domain.Booking) (*time.Time, error) {
	if b.ResourceID == nil || b.StartAt == nil || b.EndAt == nil {
		return nil, nil
	}
	next, err := uc.bookings.ListActiveByResource(ctx, *b.ResourceID, *b.StartAt, b.EndAt.Add(24*time.Hour))
	if err != nil {
		return nil, err
	}
	for _, o := range next {
		if o.ID != b.ID && o.StartAt != nil && !o.StartAt.Before(*b.EndAt) {
			return o.StartAt, nil
		}
	}
	return nil, nil
}

// LateOptions describes what the owner can do about a late customer.
func (uc *bookingUseCase) LateOptions(ctx context.Context, bookingID, shopID string) (*ucinterfaces.LateOptions, error) {
	b, err := uc.bookings.GetBookingByID(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.ShopID != shopID {
		return nil, ErrBookingForbidden
	}
	if b.Status != domain.BookingCheckedIn || b.StartAt == nil || b.EndAt == nil {
		return nil, ErrInvalidTransition
	}
	cfg, err := uc.bookingCfg(ctx, b)
	if err != nil {
		return nil, err
	}
	now := uc.clock.Now()
	out := &ucinterfaces.LateOptions{LateMinutes: b.LateMinutes, GraceMin: cfg.Int("late.graceMin"), Default: cfg.String("late.action")}
	out.NeedsDecision = b.LateMinutes > out.GraceMin
	if left := b.EndAt.Sub(now); left >= time.Minute {
		out.ShortenedMinutes = int(left / time.Minute)
	}
	full := now.Add(time.Duration(b.PlannedDurationMin) * time.Minute)
	if next, err := uc.nextBookingStart(ctx, b); err != nil {
		return nil, err
	} else if next == nil || !next.Before(full) {
		out.NextSlotFree = true
	}
	out.ServeInFullEnd = &full
	if t, err := uc.nextFreeStart(ctx, b, cfg, now); err == nil {
		out.NextFreeStart = t
	}
	return out, nil
}

// nextFreeStart is the earliest start today (on the slot grid) where the
// booking could be moved, or nil.
func (uc *bookingUseCase) nextFreeStart(ctx context.Context, b *domain.Booking, cfg svcbooking.ResolvedConfig, now time.Time) (*time.Time, error) {
	step := time.Duration(cfg.Int("slot.stepMin")) * time.Minute
	if step <= 0 {
		step = 15 * time.Minute
	}
	location := loc(cfg)
	local := now.In(location)
	endOfDay := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, location)
	t := now.Truncate(step)
	if t.Before(now) {
		t = t.Add(step)
	}
	for ; t.Before(endOfDay); t = t.Add(step) {
		targets, err := uc.moveCandidates(ctx, b, cfg, t)
		if err != nil {
			return nil, err
		}
		if len(targets) > 0 {
			ts := t.UTC()
			return &ts, nil
		}
	}
	return nil, nil
}

// ApplyLateAction carries out the owner's one-tap choice for a late customer.
func (uc *bookingUseCase) ApplyLateAction(ctx context.Context, bookingID, shopID, action string) (*domain.Booking, error) {
	b, err := uc.bookings.GetBookingByID(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.ShopID != shopID {
		return nil, ErrBookingForbidden
	}
	if b.Status != domain.BookingCheckedIn || b.StartAt == nil || b.EndAt == nil {
		return nil, ErrInvalidTransition
	}
	cfg, err := uc.bookingCfg(ctx, b)
	if err != nil {
		return nil, err
	}
	if b.LateMinutes <= cfg.Int("late.graceMin") {
		return nil, ErrNotLate
	}
	now := uc.clock.Now()
	switch action {
	case LateShorten:
		if err := shortenToFit(b, now); err != nil {
			return nil, err
		}
		if err := uc.save(ctx, b, "LATE_SHORTENED", domain.ActorSeller, map[string]any{"minutes": b.PlannedDurationMin}); err != nil {
			return nil, err
		}
	case LateFull:
		if err := uc.serveInFull(ctx, b, now); err != nil {
			return nil, err
		}
	case LateNextSlot:
		t, err := uc.nextFreeStart(ctx, b, cfg, now)
		if err != nil {
			return nil, err
		}
		if t == nil {
			return nil, ErrNoNextSlot
		}
		if err := uc.moveBooking(ctx, b, cfg, *t, domain.ActorSeller, "LATE_MOVED", nil); err != nil {
			return nil, err
		}
		uc.notifyCustomer(b, "booking_moved", "Your appointment was moved", "You arrived late, so the shop moved your appointment to the next free time. Please check the time in your booking.")
	default:
		return nil, fmt.Errorf("%w: unknown late action", ErrInvalidInput)
	}
	return b, nil
}

// serveInFull extends the booking so the customer gets the full planned
// service from now, if the provider's next booking leaves room.
func (uc *bookingUseCase) serveInFull(ctx context.Context, b *domain.Booking, now time.Time) error {
	newEnd := now.Add(time.Duration(b.PlannedDurationMin) * time.Minute)
	if !newEnd.After(*b.EndAt) {
		newEnd = *b.EndAt // nothing to extend
	} else if b.ResourceID != nil {
		blocks, err := uc.bookings.ListBlocks(ctx, b.ShopID, *b.ResourceID, *b.EndAt, newEnd)
		if err != nil {
			return err
		}
		if len(blocks) > 0 {
			return ErrTimeBlocked
		}
	}
	orig := *b.EndAt
	b.EndAt = &newEnd
	err := uc.save(ctx, b, "LATE_SERVED_IN_FULL", domain.ActorSeller, map[string]any{"end": newEnd})
	var overlap repointerfaces.ErrBookingOverlap
	if errors.As(err, &overlap) {
		b.EndAt = &orig
		return ErrNextSlotBusy
	}
	if err != nil {
		b.EndAt = &orig
	}
	return err
}

// startEarly pulls a booking forward when the customer is here before their
// slot and the provider (and chair) are free: the service runs from now for
// the planned length and the rest of the slot opens up. Best-effort: when the
// earlier time is not free the booking simply keeps its time and the service
// still starts.
func (uc *bookingUseCase) startEarly(ctx context.Context, b *domain.Booking, now time.Time) {
	if b.StartAt == nil || b.EndAt == nil || !now.Before(*b.StartAt) {
		return
	}
	origStart, origEnd := *b.StartAt, *b.EndAt
	dur := origEnd.Sub(origStart)
	start, end := now, now.Add(dur)
	b.StartAt, b.EndAt = &start, &end
	err := uc.save(ctx, b, "STARTED_EARLY", domain.ActorSeller, map[string]any{"from": origStart, "to": start})
	if err == nil {
		return
	}
	b.StartAt, b.EndAt = &origStart, &origEnd
	var overlap repointerfaces.ErrBookingOverlap
	if !errors.As(err, &overlap) {
		log.Printf("WARN booking %s: could not start early: %v", b.ID, err)
	}
}

// UndoNoShow reverses a wrongly marked no-show within the undo window. The
// slot may have been given away meanwhile; then the owner is told.
func (uc *bookingUseCase) UndoNoShow(ctx context.Context, bookingID, shopID string) (*domain.Booking, error) {
	b, err := uc.bookings.GetBookingByID(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.ShopID != shopID {
		return nil, ErrBookingForbidden
	}
	if b.Status != domain.BookingNoShow {
		return nil, ErrInvalidTransition
	}
	return uc.Transition(ctx, bookingID, shopID, domain.BookingConfirmed, domain.ActorSeller, "undo no-show", "")
}

// WaitMore holds off the "mark as no-show?" prompt for a few more minutes.
func (uc *bookingUseCase) WaitMore(ctx context.Context, bookingID, shopID string) (*domain.Booking, error) {
	b, err := uc.bookings.GetBookingByID(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.ShopID != shopID {
		return nil, ErrBookingForbidden
	}
	if b.Status != domain.BookingConfirmed {
		return nil, ErrInvalidTransition
	}
	cfg, err := uc.bookingCfg(ctx, b)
	if err != nil {
		return nil, err
	}
	until := uc.clock.Now().Add(time.Duration(cfg.Int("late.waitMoreMin")) * time.Minute)
	b.WaitUntil, b.ArrivalPromptAt = &until, nil
	if err := uc.save(ctx, b, "WAIT_MORE", domain.ActorSeller, map[string]any{"until": until}); err != nil {
		return nil, err
	}
	return b, nil
}

// ── "I'm running late" ──────────────────────────────────────────────────────

// ReportRunningLate records the customer's "running late, N minutes" so the
// owner can decide before the start time. No automatic no-show happens while
// that decision is open.
func (uc *bookingUseCase) ReportRunningLate(ctx context.Context, code string, minutes int) (*domain.Booking, error) {
	if minutes < 1 || minutes > 180 {
		return nil, fmt.Errorf("%w: minutes must be between 1 and 180", ErrInvalidInput)
	}
	b, err := uc.bookings.GetBookingByCode(ctx, code)
	if err != nil {
		return nil, err
	}
	if b.Status != domain.BookingConfirmed || b.StartAt == nil {
		return nil, ErrInvalidTransition
	}
	now := uc.clock.Now()
	b.RunningLateMin, b.RunningLateAt, b.LateDecision = &minutes, &now, nil
	if err := uc.save(ctx, b, "RUNNING_LATE", domain.ActorCustomer, map[string]any{"minutes": minutes}); err != nil {
		return nil, err
	}
	uc.notifySeller(b, "booking_running_late", "Customer is running late",
		fmt.Sprintf("A customer will be about %d min late. Allow the delay or ask them to reschedule.", minutes), "booked")
	return b, nil
}

// DecideRunningLate is the owner's answer: ALLOW shifts the booking later when
// the next slot is free; RESCHEDULE asks the customer to pick another time
// (which then does not use up their reschedules).
func (uc *bookingUseCase) DecideRunningLate(ctx context.Context, bookingID, shopID, decision string) (*domain.Booking, error) {
	b, err := uc.bookings.GetBookingByID(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.ShopID != shopID {
		return nil, ErrBookingForbidden
	}
	if b.Status != domain.BookingConfirmed || b.RunningLateMin == nil || b.LateDecision != nil || b.StartAt == nil {
		return nil, ErrInvalidTransition
	}
	switch decision {
	case "ALLOW":
		cfg, err := uc.bookingCfg(ctx, b)
		if err != nil {
			return nil, err
		}
		newStart := b.StartAt.Add(time.Duration(*b.RunningLateMin) * time.Minute)
		d := "ALLOW"
		if err := uc.moveBooking(ctx, b, cfg, newStart, domain.ActorSeller, "LATE_ALLOWED", func(m *domain.Booking) { m.LateDecision = &d }); err != nil {
			return nil, err
		}
		uc.notifyCustomer(b, "booking_late_allowed", "The shop can wait", "The shop agreed to your delay and moved your appointment later. Please check the new time in your booking.")
	case "RESCHEDULE":
		d := "RESCHEDULE"
		b.LateDecision = &d
		if err := uc.save(ctx, b, "LATE_RESCHEDULE_ASKED", domain.ActorSeller, map[string]any{}); err != nil {
			return nil, err
		}
		uc.notifyCustomer(b, "booking_late_reschedule", "Please pick another time", "The shop can't take you after the delay. Open your booking to choose a new time.")
	default:
		return nil, fmt.Errorf("%w: decision must be ALLOW or RESCHEDULE", ErrInvalidInput)
	}
	return b, nil
}

// ── The sweep ───────────────────────────────────────────────────────────────

// SweepArrivals runs the time-driven arrival rules for shops that turned
// automation on: the "mark as no-show?" prompt, the automatic no-show,
// "did this happen?", the automatic completion, and the overrun message to the
// next customer. Each booking's status is re-read before it is changed, so a
// late or repeated run changes nothing twice.
func (uc *bookingUseCase) SweepArrivals(ctx context.Context) (ucinterfaces.ArrivalSweepResult, error) {
	var res ucinterfaces.ArrivalSweepResult
	now := uc.clock.Now()
	open, err := uc.bookings.ListOpenPastStart(ctx, now, now.Add(-sweepLookback), sweepBatch)
	if err != nil {
		return res, err
	}
	cfgs := map[string]svcbooking.ResolvedConfig{}
	cfgFor := func(b *domain.Booking) (svcbooking.ResolvedConfig, error) {
		if c, ok := cfgs[b.ShopID]; ok {
			return c, nil
		}
		c, err := uc.bookingCfg(ctx, b)
		if err != nil {
			return nil, err
		}
		cfgs[b.ShopID] = c
		return c, nil
	}
	for i := range open {
		b := &open[i]
		cfg, err := cfgFor(b)
		if err != nil {
			res.Errors++
			continue
		}
		if !cfg.Bool("arrival.automationEnabled") {
			// Automation is off: no automatic changes. Still nudge the owner
			// once about a customer who hasn't come, so a no-show is marked
			// and the time goes back on sale instead of sitting held.
			if b.Status == domain.BookingConfirmed && cfg.Bool("arrival.promptEnabled") {
				switch perr := uc.promptNotArrived(ctx, cfg, b, now, &res); {
				case perr == nil:
				case errors.Is(perr, ErrInvalidTransition), errors.Is(perr, ErrStaleBooking):
					res.Skipped++
				default:
					res.Errors++
				}
				continue
			}
			res.Skipped++
			continue
		}
		var serr error
		switch b.Status {
		case domain.BookingConfirmed:
			serr = uc.sweepNotArrived(ctx, cfg, b, now, &res)
		case domain.BookingCheckedIn:
			serr = uc.sweepEndPrompt(ctx, b, now, &res)
		case domain.BookingInService:
			serr = uc.sweepInService(ctx, cfg, b, now, &res)
		}
		switch {
		case serr == nil:
		case errors.Is(serr, ErrInvalidTransition), errors.Is(serr, ErrStaleBooking):
			res.Skipped++ // changed since we looked: nothing to do
		default:
			res.Errors++
		}
	}
	return res, nil
}

func (uc *bookingUseCase) sweepNotArrived(ctx context.Context, cfg svcbooking.ResolvedConfig, b *domain.Booking, now time.Time, res *ucinterfaces.ArrivalSweepResult) error {
	if b.StartAt == nil || b.EndAt == nil {
		return nil
	}
	// The owner is deciding about a customer who said they are running late.
	if b.RunningLateMin != nil && b.LateDecision == nil {
		return nil
	}
	if h := cfg.Int("noshow.autoAfterHours"); h > 0 && now.After(b.EndAt.Add(time.Duration(h)*time.Hour)) {
		if _, err := uc.Transition(ctx, b.ID, "", domain.BookingNoShow, domain.ActorSystem, "auto no-show", ""); err != nil {
			return err
		}
		res.AutoNoShows++
		return nil
	}
	if done, err := uc.promptNotArrivedIfDue(ctx, cfg, b, now, res); done || err != nil {
		return err
	}
	return uc.sweepEndPrompt(ctx, b, now, res)
}

// promptNotArrived is the prompt-only part of the arrival sweep, for shops with
// automation off. It never changes a booking's status.
func (uc *bookingUseCase) promptNotArrived(ctx context.Context, cfg svcbooking.ResolvedConfig, b *domain.Booking, now time.Time, res *ucinterfaces.ArrivalSweepResult) error {
	if b.StartAt == nil || b.EndAt == nil {
		return nil
	}
	if b.RunningLateMin != nil && b.LateDecision == nil {
		return nil // the owner is already deciding about this customer
	}
	_, err := uc.promptNotArrivedIfDue(ctx, cfg, b, now, res)
	return err
}

// promptNotArrivedIfDue tells the owner once that a booked customer hasn't
// arrived, after late.limitMin. It reports whether it sent the prompt.
func (uc *bookingUseCase) promptNotArrivedIfDue(ctx context.Context, cfg svcbooking.ResolvedConfig, b *domain.Booking, now time.Time, res *ucinterfaces.ArrivalSweepResult) (bool, error) {
	if now.After(b.StartAt.Add(time.Duration(cfg.Int("late.limitMin"))*time.Minute)) &&
		b.ArrivalPromptAt == nil && (b.WaitUntil == nil || !now.Before(*b.WaitUntil)) {
		b.ArrivalPromptAt, b.WaitUntil = &now, nil
		if err := uc.save(ctx, b, "ARRIVAL_PROMPT", domain.ActorSystem, map[string]any{}); err != nil {
			return false, err
		}
		uc.notifySeller(b, "booking_not_arrived", "Customer hasn't arrived",
			"A customer hasn't arrived. Mark as no-show, or wait a few more minutes.", "booked")
		res.Prompts++
		return true, nil
	}
	return false, nil
}

// sweepEndPrompt asks "did this happen?" once the booking's end time passes
// without the service having started.
func (uc *bookingUseCase) sweepEndPrompt(ctx context.Context, b *domain.Booking, now time.Time, res *ucinterfaces.ArrivalSweepResult) error {
	if b.EndAt == nil || now.Before(*b.EndAt) || b.EndPromptAt != nil {
		return nil
	}
	b.EndPromptAt = &now
	if err := uc.save(ctx, b, "END_PROMPT", domain.ActorSystem, map[string]any{}); err != nil {
		return err
	}
	uc.notifySeller(b, "booking_did_it_happen", "Did this appointment happen?",
		"An appointment's time has passed. Mark it completed, a no-show or cancelled.", "booked")
	res.EndPrompts++
	return nil
}

func (uc *bookingUseCase) sweepInService(ctx context.Context, cfg svcbooking.ResolvedConfig, b *domain.Booking, now time.Time, res *ucinterfaces.ArrivalSweepResult) error {
	if b.EndAt == nil || !now.After(*b.EndAt) {
		return nil
	}
	if m := cfg.Int("service.autoCompleteAfterMin"); m > 0 && now.After(b.EndAt.Add(time.Duration(m)*time.Minute)) {
		if _, err := uc.Transition(ctx, b.ID, "", domain.BookingCompleted, domain.ActorSystem, "auto-complete", ""); err != nil {
			return err
		}
		res.AutoCompleted++
		return nil
	}
	return uc.noticeOverrun(ctx, cfg, b, now, res)
}

// noticeOverrun tells the provider's next customer when the service before
// them runs over by the configured amount (and again if it grows much worse).
func (uc *bookingUseCase) noticeOverrun(ctx context.Context, cfg svcbooking.ResolvedConfig, b *domain.Booking, now time.Time, res *ucinterfaces.ArrivalSweepResult) error {
	threshold := cfg.Int("overrun.notifyAfterMin")
	over := int(now.Sub(*b.EndAt) / time.Minute)
	if threshold <= 0 || over < threshold || b.ResourceID == nil {
		return nil
	}
	next, err := uc.bookings.ListActiveByResource(ctx, *b.ResourceID, *b.EndAt, b.EndAt.Add(24*time.Hour))
	if err != nil {
		return err
	}
	for i := range next {
		n := &next[i]
		if n.ID == b.ID || (n.Status != domain.BookingConfirmed && n.Status != domain.BookingCheckedIn) {
			continue
		}
		step := cfg.Int("eta.notifyOnChangeMin")
		if step < 1 {
			step = 1
		}
		if n.LastNotifiedDelayMin != nil && over-*n.LastNotifiedDelayMin < step {
			return nil
		}
		n.DelayMin, n.LastNotifiedDelayMin = &over, &over
		if err := uc.save(ctx, n, "OVERRUN_NOTICE", domain.ActorSystem, map[string]any{"minutes": over}); err != nil {
			return err
		}
		uc.notifyCustomer(n, "booking_running_behind", "Running a little behind",
			fmt.Sprintf("The shop is running about %d min late. Thanks for your patience.", over))
		res.OverrunNotices++
		return nil // only the very next customer
	}
	return nil
}
