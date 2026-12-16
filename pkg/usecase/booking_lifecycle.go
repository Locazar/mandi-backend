package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	svcbooking "github.com/rohit221990/mandi-backend/pkg/service/booking"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

var (
	ErrRescheduleLimit   = errors.New("this booking can't be rescheduled again")
	ErrRescheduleTooLate = errors.New("it is too close to the appointment to reschedule; please cancel or contact the shop")
	ErrNoProposal        = errors.New("there is no new time waiting for an answer")
	ErrSameTime          = errors.New("that is the time already booked")
)

const sweepBatch = 200

// bookingCfg resolves the config that applies to one booking.
func (uc *bookingUseCase) bookingCfg(ctx context.Context, b *domain.Booking) (svcbooking.ResolvedConfig, error) {
	svc := ""
	if len(b.ServiceIDs) == 1 {
		svc = b.ServiceIDs[0]
	}
	res := ""
	if b.ResourceID != nil {
		res = *b.ResourceID
	}
	return uc.config.Resolve(ctx, ucinterfaces.ConfigScope{CategoryID: uc.categoryForService(ctx, svc), ShopID: b.ShopID, ServiceID: svc, ResourceID: res})
}

// save writes a booking (version-checked) with its audit event.
func (uc *bookingUseCase) save(ctx context.Context, b *domain.Booking, eventType string, actor domain.BookingEventActor, payload map[string]any) error {
	raw, _ := json.Marshal(payload)
	err := uc.bookings.UpdateBookingStatus(ctx, b, &domain.BookingEvent{BookingID: b.ID, Type: eventType, Actor: actor, Payload: raw})
	var stale repointerfaces.ErrBookingStale
	if errors.As(err, &stale) {
		return ErrStaleBooking
	}
	if err == nil {
		uc.avail.invalidate(b.ShopID)
	}
	return err
}

// ── Reply window ────────────────────────────────────────────────────────────

// shopWorkingWindows is the shop-level open time(s) on a date: custom hours
// beat the weekly rule, a closed day has none, and a shop with no rule follows
// its own opening hours.
func (uc *bookingUseCase) shopWorkingWindows(ctx context.Context, cfg svcbooking.ResolvedConfig, shopID string, date time.Time, location *time.Location) ([]svcbooking.Interval, error) {
	excs, err := uc.services.ListAvailabilityExceptions(ctx, "SHOP", shopID, date)
	if err != nil {
		return nil, err
	}
	var custom []svcbooking.Interval
	for _, e := range excs {
		switch e.Type {
		case "CLOSED":
			return nil, nil
		case "CUSTOM_HOURS":
			if iv, ok := svcbooking.WorkingInterval(date, e.OpenTime, e.CloseTime, location); ok {
				custom = append(custom, iv)
			}
		}
	}
	if len(custom) > 0 {
		return custom, nil
	}
	rules, err := uc.services.ListAvailabilityRules(ctx, "SHOP", shopID)
	if err != nil {
		return nil, err
	}
	var out []svcbooking.Interval
	if len(rules) == 0 {
		open, close := cfg.String("availability.defaultOpen"), cfg.String("availability.defaultClose")
		if o, c, found, herr := uc.services.GetShopHours(ctx, shopID); herr == nil && found {
			if no, ok1 := normalizeClockTime(o); ok1 {
				if nc, ok2 := normalizeClockTime(c); ok2 {
					open, close = no, nc
				}
			}
		}
		if iv, ok := svcbooking.WorkingInterval(date, open, close, location); ok {
			out = append(out, iv)
		}
		return out, nil
	}
	weekday := int(date.In(location).Weekday())
	for _, r := range rules {
		if r.Weekday != weekday {
			continue
		}
		if iv, ok := svcbooking.WorkingInterval(date, r.OpenTime, r.CloseTime, location); ok {
			out = append(out, iv)
		}
	}
	return out, nil
}

// replyDeadline is when the owner must answer a request made at `now`: the
// reply window after now, or after the shop next opens if it is closed.
func (uc *bookingUseCase) replyDeadline(ctx context.Context, cfg svcbooking.ResolvedConfig, shopID string, now time.Time) (time.Time, error) {
	window := time.Duration(cfg.Int("request.replyWindowMin")) * time.Minute
	location := loc(cfg)
	for d := 0; d < 8; d++ {
		day := now.In(location).AddDate(0, 0, d)
		date := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
		windows, err := uc.shopWorkingWindows(ctx, cfg, shopID, date, location)
		if err != nil {
			return time.Time{}, err
		}
		for _, w := range windows {
			if !now.Before(w.Start) && now.Before(w.End) {
				return now.Add(window), nil // open right now
			}
			if w.Start.After(now) {
				return w.Start.Add(window), nil // opens later: the clock starts then
			}
		}
	}
	return now.Add(window), nil
}

// ExpireRequests releases requests nobody answered in time and drops
// owner-proposed times the customer never answered. It is safe to run twice
// or late: each booking's status is re-checked before it is changed.
func (uc *bookingUseCase) ExpireRequests(ctx context.Context) (ucinterfaces.BookingSweepResult, error) {
	var res ucinterfaces.BookingSweepResult
	now := uc.clock.Now()
	enabled := map[string]bool{}
	expiryOn := func(b *domain.Booking) (bool, error) {
		if v, ok := enabled[b.ShopID]; ok {
			return v, nil
		}
		cfg, err := uc.bookingCfg(ctx, b)
		if err != nil {
			return false, err
		}
		enabled[b.ShopID] = cfg.Bool("request.expiryEnabled")
		return enabled[b.ShopID], nil
	}

	expired, err := uc.bookings.ListExpiredRequests(ctx, now, sweepBatch)
	if err != nil {
		return res, err
	}
	for i := range expired {
		b := &expired[i]
		on, err := expiryOn(b)
		if err != nil {
			res.Errors++
			continue
		}
		if !on {
			res.Skipped++
			continue
		}
		_, err = uc.Transition(ctx, b.ID, "", domain.BookingExpired, domain.ActorSystem, "reply window passed", "")
		switch {
		case err == nil:
			res.Expired++
		case errors.Is(err, ErrInvalidTransition), errors.Is(err, ErrStaleBooking):
			res.Skipped++ // answered or changed meanwhile: nothing to do
		default:
			res.Errors++
		}
	}

	lapsed, err := uc.bookings.ListLapsedProposals(ctx, now, sweepBatch)
	if err != nil {
		return res, err
	}
	for i := range lapsed {
		b := &lapsed[i]
		clearProposal(b)
		switch err := uc.save(ctx, b, "PROPOSAL_LAPSED", domain.ActorSystem, map[string]any{}); {
		case err == nil:
			res.ProposalsLapsed++
			uc.notifySeller(b, "booking_proposal_lapsed", "No answer to the new time", "The customer didn't answer the time you proposed, so the original time stands.", "booked")
		case errors.Is(err, ErrStaleBooking):
			res.Skipped++
		default:
			res.Errors++
		}
	}
	return res, nil
}

func clearProposal(b *domain.Booking) {
	b.ProposedStartAt, b.ProposedEndAt, b.ProposalExpiresAt = nil, nil, nil
}

// ResponseScore is the share of requests the shop answered in time over the
// last 30 days. Repeated expiries lower it. Score is 100 when no request has
// closed yet.
func (uc *bookingUseCase) ResponseScore(ctx context.Context, shopID string) (*ucinterfaces.ResponseScore, error) {
	out, err := uc.bookings.ShopRequestOutcomes(ctx, shopID, uc.clock.Now().AddDate(0, 0, -30))
	if err != nil {
		return nil, err
	}
	score := 100
	if closed := out.Answered + out.Expired; closed > 0 {
		score = int(out.Answered * 100 / closed)
	}
	return &ucinterfaces.ResponseScore{Answered: out.Answered, Expired: out.Expired, Score: score}, nil
}

// ── Moving a booking (customer reschedule, accepted proposal) ───────────────

type moveTarget struct {
	ResourceID  string
	EquipmentID *string
}

// moveCandidates lists the (provider, chair) pairs the booking could move to
// at newStart, best first: its own provider, then — for "Any available" —
// the others with the fewest bookings that day. Nothing is written.
func (uc *bookingUseCase) moveCandidates(ctx context.Context, b *domain.Booking, cfg svcbooking.ResolvedConfig, newStart time.Time) ([]moveTarget, error) {
	if b.StartAt == nil || b.EndAt == nil || b.ResourceID == nil {
		return nil, ErrInvalidInput
	}
	dur := b.EndAt.Sub(*b.StartAt)
	newEnd := newStart.Add(dur)
	location := loc(cfg)
	local := newStart.In(location)
	date := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	dayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)

	providers := []domain.BookingResource{{ID: *b.ResourceID}}
	var equipment []domain.BookingResource
	svcs, err := uc.loadServicesLoose(ctx, b)
	if err != nil {
		return nil, err
	}
	if b.AnyResource {
		all, err := uc.eligibleResources(ctx, b.ShopID, "", b.ServiceIDs)
		if err != nil {
			return nil, err
		}
		ps, _, err := uc.splitEquipment(ctx, b.ShopID, equipmentType(svcs), all)
		if err != nil {
			return nil, err
		}
		others, err := uc.byFewestBookings(ctx, ps, dayStart.UTC(), dayStart.AddDate(0, 0, 1).UTC())
		if err != nil {
			return nil, err
		}
		providers = append(providers[:0:0], domain.BookingResource{ID: *b.ResourceID})
		for _, o := range others {
			if o.ID != *b.ResourceID {
				providers = append(providers, o)
			}
		}
	}
	if b.EquipmentID != nil {
		all, err := uc.services.ListResourcesByShop(ctx, b.ShopID, true)
		if err != nil {
			return nil, err
		}
		for _, r := range all {
			if r.ID == *b.EquipmentID {
				// the booking's own chair type
				for _, e := range all {
					if e.Type == r.Type {
						equipment = append(equipment, e)
					}
				}
				break
			}
		}
	}

	var out []moveTarget
	for _, p := range providers {
		free, err := uc.freeIntervalsIgnoring(ctx, cfg, b.ShopID, p.ID, date, location, b.ID)
		if err != nil {
			return nil, err
		}
		fits := false
		for _, iv := range free {
			if !newStart.Before(iv.Start) && !newEnd.After(iv.End) {
				fits = true
				break
			}
		}
		if !fits {
			continue
		}
		if len(equipment) == 0 {
			out = append(out, moveTarget{ResourceID: p.ID})
			continue
		}
		busy, err := uc.equipmentBusyIgnoring(ctx, b.ShopID, equipment, newStart, newEnd, b.ID)
		if err != nil {
			return nil, err
		}
		for _, e := range freeEquipment(equipment, busy, newStart, newEnd) {
			id := e.ID
			out = append(out, moveTarget{ResourceID: p.ID, EquipmentID: &id})
		}
	}
	return out, nil
}

// loadServicesLoose loads a booking's services without requiring them to still
// be active: an existing booking must stay movable after a service is turned off.
func (uc *bookingUseCase) loadServicesLoose(ctx context.Context, b *domain.Booking) ([]domain.BookingService, error) {
	out := make([]domain.BookingService, 0, len(b.ServiceIDs))
	for _, id := range b.ServiceIDs {
		s, err := uc.services.GetService(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, nil
}

func (uc *bookingUseCase) equipmentBusyIgnoring(ctx context.Context, shopID string, equipment []domain.BookingResource, from, to time.Time, ignoreID string) (map[string][]svcbooking.Interval, error) {
	out := make(map[string][]svcbooking.Interval, len(equipment))
	for _, e := range equipment {
		active, err := uc.bookings.ListActiveByEquipment(ctx, e.ID, from, to)
		if err != nil {
			return nil, err
		}
		for _, a := range active {
			if a.ID != ignoreID && a.StartAt != nil && a.EndAt != nil {
				out[e.ID] = append(out[e.ID], svcbooking.Interval{Start: *a.StartAt, End: *a.EndAt})
			}
		}
		blocks, err := uc.bookings.ListBlocks(ctx, shopID, e.ID, from, to)
		if err != nil {
			return nil, err
		}
		for _, bl := range blocks {
			out[e.ID] = append(out[e.ID], svcbooking.Interval{Start: bl.StartAt, End: bl.EndAt})
		}
	}
	return out, nil
}

// moveBooking moves b to newStart. The database constraints decide races: a
// target taken a moment earlier is skipped and the next one tried.
func (uc *bookingUseCase) moveBooking(ctx context.Context, b *domain.Booking, cfg svcbooking.ResolvedConfig, newStart time.Time, actor domain.BookingEventActor, eventType string, mutate func(*domain.Booking)) error {
	targets, err := uc.moveCandidates(ctx, b, cfg, newStart)
	if err != nil {
		return err
	}
	orig := *b
	dur := b.EndAt.Sub(*b.StartAt)
	for _, t := range targets {
		*b = orig
		start, end, res := newStart, newStart.Add(dur), t.ResourceID
		b.StartAt, b.EndAt, b.ResourceID, b.EquipmentID = &start, &end, &res, t.EquipmentID
		clearProposal(b)
		if mutate != nil {
			mutate(b)
		}
		err := uc.save(ctx, b, eventType, actor, map[string]any{
			"from": orig.StartAt, "to": start, "provider": res,
		})
		var overlap repointerfaces.ErrBookingOverlap
		if errors.As(err, &overlap) {
			continue
		}
		if err != nil {
			*b = orig
			return err
		}
		return nil
	}
	*b = orig
	return &SlotTakenError{Alternatives: uc.alternativesAfter(ctx, b.ShopID, b.ServiceIDs, "", newStart, cfg.Int("slot.alternatives"))}
}

// RescheduleByCode lets the customer move their own booking to a new time.
func (uc *bookingUseCase) RescheduleByCode(ctx context.Context, code string, newStart time.Time) (*domain.Booking, error) {
	b, err := uc.bookings.GetBookingByCode(ctx, code)
	if err != nil {
		return nil, err
	}
	if b.Status != domain.BookingRequested && b.Status != domain.BookingConfirmed {
		return nil, ErrInvalidTransition
	}
	if b.StartAt == nil || b.EndAt == nil {
		return nil, ErrInvalidInput
	}
	cfg, err := uc.bookingCfg(ctx, b)
	if err != nil {
		return nil, err
	}
	now := uc.clock.Now()
	// When the owner asked the customer to pick another time, the move is the
	// owner's doing: it neither counts against the limit nor the change window.
	ownerAsked := b.LateDecision != nil && *b.LateDecision == "RESCHEDULE"
	if !ownerAsked && b.RescheduleCount >= cfg.Int("booking.maxReschedules") {
		return nil, ErrRescheduleLimit
	}
	if newStart.Equal(*b.StartAt) {
		return nil, ErrSameTime
	}
	// A confirmed booking inside the free-change window can only be cancelled
	// (late), not moved. An unanswered request is no commitment yet.
	if !ownerAsked && b.Status == domain.BookingConfirmed && now.After(b.StartAt.Add(-time.Duration(cfg.Int("cancel.lateCancelMin"))*time.Minute)) {
		return nil, ErrRescheduleTooLate
	}
	if newStart.Before(now.Add(time.Duration(cfg.Int("booking.minLeadMin"))*time.Minute)) ||
		newStart.After(now.AddDate(0, 0, cfg.Int("booking.maxAdvanceDays"))) {
		return nil, ErrOutsideWindow
	}
	if err := uc.moveBooking(ctx, b, cfg, newStart.UTC(), domain.ActorCustomer, "RESCHEDULED", func(m *domain.Booking) {
		if !ownerAsked {
			m.RescheduleCount++
		}
		m.LateDecision, m.RunningLateMin = nil, nil
	}); err != nil {
		return nil, err
	}
	uc.notifySeller(b, "booking_rescheduled", "Booking rescheduled", "A customer moved their appointment to a new time.", "booked")
	return b, nil
}

// ── Owner proposes another time ─────────────────────────────────────────────

// ProposeTime offers the customer a different time. The booking stays as it is
// (pending or confirmed) until they answer or the offer lapses.
func (uc *bookingUseCase) ProposeTime(ctx context.Context, bookingID, shopID string, newStart time.Time) (*domain.Booking, error) {
	b, err := uc.bookings.GetBookingByID(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.ShopID != shopID {
		return nil, ErrBookingForbidden
	}
	if b.Status != domain.BookingRequested && b.Status != domain.BookingConfirmed {
		return nil, ErrInvalidTransition
	}
	if b.StartAt == nil || b.EndAt == nil {
		return nil, ErrInvalidInput
	}
	cfg, err := uc.bookingCfg(ctx, b)
	if err != nil {
		return nil, err
	}
	now := uc.clock.Now()
	if !newStart.After(now) {
		return nil, ErrOutsideWindow
	}
	if newStart.Equal(*b.StartAt) {
		return nil, ErrSameTime
	}
	targets, err := uc.moveCandidates(ctx, b, cfg, newStart.UTC())
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, &SlotTakenError{Alternatives: uc.alternativesAfter(ctx, b.ShopID, b.ServiceIDs, "", newStart, cfg.Int("slot.alternatives"))}
	}
	start := newStart.UTC()
	end := start.Add(b.EndAt.Sub(*b.StartAt))
	expires := now.Add(time.Duration(cfg.Int("reschedule.proposalWindowMin")) * time.Minute)
	b.ProposedStartAt, b.ProposedEndAt, b.ProposalExpiresAt = &start, &end, &expires
	if err := uc.save(ctx, b, "TIME_PROPOSED", domain.ActorSeller, map[string]any{"proposed": start}); err != nil {
		return nil, err
	}
	uc.notifyProposal(b)
	return b, nil
}

func (uc *bookingUseCase) pendingProposal(b *domain.Booking, now time.Time) (time.Time, error) {
	if b.ProposedStartAt == nil || b.ProposalExpiresAt == nil || !b.ProposalExpiresAt.After(now) ||
		(b.Status != domain.BookingRequested && b.Status != domain.BookingConfirmed) {
		return time.Time{}, ErrNoProposal
	}
	return *b.ProposedStartAt, nil
}

// AcceptProposal moves the booking to the owner's proposed time and confirms it.
func (uc *bookingUseCase) AcceptProposal(ctx context.Context, code string) (*domain.Booking, error) {
	b, err := uc.bookings.GetBookingByCode(ctx, code)
	if err != nil {
		return nil, err
	}
	now := uc.clock.Now()
	start, err := uc.pendingProposal(b, now)
	if err != nil {
		return nil, err
	}
	cfg, err := uc.bookingCfg(ctx, b)
	if err != nil {
		return nil, err
	}
	// Someone may have taken the time since it was offered: moveBooking then
	// reports it with other free times, and the proposal stays open.
	if err := uc.moveBooking(ctx, b, cfg, start, domain.ActorCustomer, "PROPOSAL_ACCEPTED", func(m *domain.Booking) {
		m.Status = domain.BookingConfirmed
		if m.ConfirmedAt == nil {
			m.ConfirmedAt = &now
		}
	}); err != nil {
		return nil, err
	}
	uc.notifySeller(b, "booking_proposal_accepted", "New time accepted", "The customer accepted the new time you proposed.", "booked")
	return b, nil
}

// DeclineProposal answers "no" to the owner's proposed time. A confirmed
// booking is then cancelled by the business (never held against the customer);
// an unanswered request stays pending for the owner to accept or decline.
func (uc *bookingUseCase) DeclineProposal(ctx context.Context, code string) (*domain.Booking, error) {
	b, err := uc.bookings.GetBookingByCode(ctx, code)
	if err != nil {
		return nil, err
	}
	if _, err := uc.pendingProposal(b, uc.clock.Now()); err != nil {
		return nil, err
	}
	if b.Status == domain.BookingConfirmed {
		clearProposal(b)
		if err := uc.save(ctx, b, "PROPOSAL_DECLINED", domain.ActorCustomer, map[string]any{}); err != nil {
			return nil, err
		}
		out, err := uc.Transition(ctx, b.ID, "", domain.BookingCancelledBySeller, domain.ActorCustomer, "customer declined the new time", "The customer declined the new time.")
		if err != nil {
			return nil, err
		}
		uc.notifySeller(out, "booking_proposal_declined", "New time declined", "The customer declined the new time, so the booking was cancelled.", "booked")
		return out, nil
	}
	clearProposal(b)
	if err := uc.save(ctx, b, "PROPOSAL_DECLINED", domain.ActorCustomer, map[string]any{}); err != nil {
		return nil, err
	}
	uc.notifySeller(b, "booking_proposal_declined", "New time declined", "The customer declined the new time. Their original request is still waiting for your reply.", "requests")
	return b, nil
}

func (uc *bookingUseCase) notifyProposal(b *domain.Booking) {
	uc.notifyCustomer(b, "booking_time_proposed", "The shop suggested a new time",
		"The shop can't do your original time. Open your booking to accept or decline the new time.")
}

// ── Strikes ─────────────────────────────────────────────────────────────────

// recordStrike writes the audit event for a strike. The count itself comes from
// the booking statuses, so undoing a no-show removes the strike automatically.
func (uc *bookingUseCase) recordStrike(ctx context.Context, b *domain.Booking, kind string) {
	raw, _ := json.Marshal(map[string]any{"kind": kind})
	_ = uc.bookings.AppendEvent(ctx, &domain.BookingEvent{BookingID: b.ID, Type: "STRIKE_RECORDED", Actor: domain.ActorSystem, Payload: raw})
}

// strikeCount is the customer's strikes in the window: no-shows, plus late
// cancellations when the shop counts them.
func (uc *bookingUseCase) strikeCount(ctx context.Context, cfg svcbooking.ResolvedConfig, customerID, phone string, now time.Time) (int64, error) {
	since := now.AddDate(0, 0, -cfg.Int("customer.noShowWindowDays"))
	n, err := uc.bookings.CountCustomerNoShows(ctx, customerID, phone, since)
	if err != nil {
		return 0, err
	}
	if cfg.Bool("customer.lateCancelCountsAsStrike") {
		late, err := uc.bookings.CountCustomerLateCancels(ctx, customerID, phone, since)
		if err != nil {
			return 0, err
		}
		n += late
	}
	return n, nil
}

// lateCancelWindow reports whether a customer cancelling now is inside the
// free-cancellation window of a confirmed booking.
func (uc *bookingUseCase) lateCancelWindow(cfg svcbooking.ResolvedConfig, b *domain.Booking, now time.Time) bool {
	return b.StartAt != nil && now.After(b.StartAt.Add(-time.Duration(cfg.Int("cancel.lateCancelMin"))*time.Minute))
}

// alternativesNote is the "Other free times" sentence for a notification, or
// "" when none can be worked out. Best-effort and panic-safe: it runs in a
// background goroutine, where a failure must never take the server down.
func (uc *bookingUseCase) alternativesNote(ctx context.Context, b *domain.Booking) (note string) {
	defer func() {
		if r := recover(); r != nil {
			note = ""
		}
	}()
	cfg, err := uc.bookingCfg(ctx, b)
	if err != nil {
		return ""
	}
	return alternativesText(uc.alternativesAfter(ctx, b.ShopID, b.ServiceIDs, "", *b.StartAt, cfg.Int("slot.alternatives")), loc(cfg))
}

// alternativesText formats other free times for a notification.
func alternativesText(slots []ucinterfaces.AvailabilitySlot, location *time.Location) string {
	if len(slots) == 0 {
		return ""
	}
	parts := make([]string, 0, len(slots))
	for _, s := range slots {
		parts = append(parts, s.Start.In(location).Format("Mon, 2 Jan, 3:04 PM"))
	}
	return " Other free times: " + strings.Join(parts, "; ") + "."
}

var _ = fmt.Sprintf
