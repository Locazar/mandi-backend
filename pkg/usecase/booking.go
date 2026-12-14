package usecase

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	svcbooking "github.com/rohit221990/mandi-backend/pkg/service/booking"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// Sentinel errors surfaced to handlers for appropriate HTTP status mapping.
var (
	ErrBookingDisabled   = errors.New("booking is not enabled for this shop")
	ErrBookingPaused     = errors.New("booking is paused for today")
	ErrOutsideWindow     = errors.New("requested time is outside the bookable window")
	ErrTooManyActive     = errors.New("customer has too many active bookings at this shop")
	ErrNoResource        = errors.New("no eligible resource is available for this time")
	ErrSlotTaken         = errors.New("that slot has just been taken")
	ErrQueueFull         = errors.New("the queue is full")
	ErrInvalidTransition = errors.New("invalid status transition")
	ErrBookingForbidden  = errors.New("booking does not belong to this shop")
)

type bookingUseCase struct {
	bookings repointerfaces.BookingRepository
	services repointerfaces.BookingServiceRepository
	config   ucinterfaces.BookingConfigUseCase
	notifier ucinterfaces.NotificationUseCase
	clock    svcbooking.Clock
}

func NewBookingUseCase(
	bookings repointerfaces.BookingRepository,
	services repointerfaces.BookingServiceRepository,
	config ucinterfaces.BookingConfigUseCase,
	notifier ucinterfaces.NotificationUseCase,
) ucinterfaces.BookingUseCase {
	return &bookingUseCase{
		bookings: bookings,
		services: services,
		config:   config,
		notifier: notifier,
		clock:    svcbooking.RealClock{},
	}
}

// loc resolves the configured timezone, defaulting to UTC on parse failure.
func loc(cfg svcbooking.ResolvedConfig) *time.Location {
	if l, err := time.LoadLocation(cfg.String("booking.timezone")); err == nil {
		return l
	}
	return time.UTC
}

// plannedDuration sums the P80 service time across services (+ buffer), using
// learned duration stats when available and the config fallback otherwise.
func (uc *bookingUseCase) plannedDuration(ctx context.Context, cfg svcbooking.ResolvedConfig, resourceID string, svcs []domain.BookingService) time.Duration {
	minSamples := cfg.Int("duration.minSamples")
	fallbackMult := cfg.Float("duration.fallbackMultiplier")
	predictionPct := cfg.Int("duration.predictionPercentile")
	planningPct := cfg.Int("slot.planningPercentile")

	total := 0
	for _, s := range svcs {
		var samples []int
		if resourceID != "" {
			if stat, err := uc.services.GetDurationStat(ctx, resourceID, s.ID); err == nil && stat != nil {
				samples = int64sToInts(stat.Samples)
			}
		}
		est := svcbooking.EstimateDuration(samples, s.MenuDurationMin, minSamples, fallbackMult, predictionPct, planningPct)
		total += est.P80
	}
	total += cfg.Int("slot.bufferMin")
	return time.Duration(total) * time.Minute
}

func (uc *bookingUseCase) AvailableSlots(ctx context.Context, shopID string, serviceIDs []string, resourceID string, date time.Time) ([]ucinterfaces.AvailabilitySlot, error) {
	svcScope := ""
	if len(serviceIDs) == 1 {
		svcScope = serviceIDs[0]
	}
	cfg, err := uc.config.Resolve(ctx, ucinterfaces.ConfigScope{CategoryID: uc.categoryForService(ctx, svcScope), ShopID: shopID, ServiceID: svcScope, ResourceID: resourceID})
	if err != nil {
		return nil, err
	}
	if !cfg.Bool("booking.enabled") {
		return nil, ErrBookingDisabled
	}

	svcs, err := uc.loadServices(ctx, shopID, serviceIDs)
	if err != nil {
		return nil, err
	}

	location := loc(cfg)
	now := uc.clock.Now()
	earliest := now.Add(time.Duration(cfg.Int("booking.minLeadMin")) * time.Minute)

	// Enforce max advance window.
	maxAdvance := now.AddDate(0, 0, cfg.Int("booking.maxAdvanceDays"))
	dayStart := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, location)
	if dayStart.After(maxAdvance) {
		return nil, nil
	}

	resources, err := uc.eligibleResources(ctx, shopID, resourceID, serviceIDs)
	if err != nil {
		return nil, err
	}

	stepMin := cfg.Int("slot.stepMin")
	var slots []ucinterfaces.AvailabilitySlot
	for _, res := range resources {
		plannedDur := uc.plannedDuration(ctx, cfg, res.ID, svcs)
		free, err := uc.freeIntervals(ctx, cfg, shopID, res.ID, date, location)
		if err != nil {
			return nil, err
		}
		for _, t := range svcbooking.GenerateSlots(free, plannedDur, stepMin, earliest) {
			slots = append(slots, ucinterfaces.AvailabilitySlot{
				Start:      t.UTC(),
				End:        t.Add(plannedDur).UTC(),
				ResourceID: res.ID,
			})
		}
	}
	return slots, nil
}

// freeIntervals builds the free time for a resource on a date: working hours
// minus breaks, exceptions, active bookings and absorber blocks.
func (uc *bookingUseCase) freeIntervals(ctx context.Context, cfg svcbooking.ResolvedConfig, shopID, resourceID string, date time.Time, location *time.Location) ([]svcbooking.Interval, error) {
	weekday := int(date.In(location).Weekday())

	// Prefer resource-scoped rules, fall back to shop-scoped.
	rules, err := uc.services.ListAvailabilityRules(ctx, "RESOURCE", resourceID)
	if err != nil {
		return nil, err
	}
	scope, refID := "RESOURCE", resourceID
	if len(rules) == 0 {
		rules, err = uc.services.ListAvailabilityRules(ctx, "SHOP", shopID)
		if err != nil {
			return nil, err
		}
		scope, refID = "SHOP", shopID
	}

	// Exceptions for this date (CLOSED short-circuits).
	excs, err := uc.services.ListAvailabilityExceptions(ctx, scope, refID, date)
	if err != nil {
		return nil, err
	}
	var customHours []svcbooking.Interval
	for _, e := range excs {
		switch e.Type {
		case "CLOSED":
			return nil, nil
		case "CUSTOM_HOURS":
			if iv, ok := svcbooking.WorkingInterval(date, e.OpenTime, e.CloseTime, location); ok {
				customHours = append(customHours, iv)
			}
		}
	}

	var working []svcbooking.Interval
	var busy []svcbooking.Interval
	switch {
	case len(customHours) > 0:
		working = customHours
	case len(rules) == 0:
		// No booking-specific working-hours rule — follow the SHOP's own timing
		// (its open/close hours) so booking slots match when the shop is open.
		// Falls back to the configured default window only when the shop has no
		// usable timing. A seller who adds explicit rules overrides this.
		open, close := cfg.String("availability.defaultOpen"), cfg.String("availability.defaultClose")
		if o, c, found, herr := uc.services.GetShopHours(ctx, shopID); herr == nil && found {
			if no, ok1 := normalizeClockTime(o); ok1 {
				if nc, ok2 := normalizeClockTime(c); ok2 {
					open, close = no, nc
				}
			}
		}
		if iv, ok := svcbooking.WorkingInterval(date, open, close, location); ok {
			working = append(working, iv)
		}
	default:
		for _, r := range rules {
			if r.Weekday != weekday {
				continue
			}
			if iv, ok := svcbooking.WorkingInterval(date, r.OpenTime, r.CloseTime, location); ok {
				working = append(working, iv)
			}
			busy = append(busy, decodeBreaks(date, r.Breaks, location)...)
		}
	}
	if len(working) == 0 {
		return nil, nil
	}

	// Active bookings on this resource for the day block their time.
	dayStart := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, location)
	dayEnd := dayStart.AddDate(0, 0, 1)
	active, err := uc.bookings.ListActiveByResource(ctx, resourceID, dayStart.UTC(), dayEnd.UTC())
	if err != nil {
		return nil, err
	}
	for _, b := range active {
		if b.StartAt != nil && b.EndAt != nil {
			busy = append(busy, svcbooking.Interval{Start: b.StartAt.In(location), End: b.EndAt.In(location)})
		}
	}

	// Absorber blocks (slack.mode = ABSORBER_BLOCKS).
	if cfg.String("slack.mode") == "ABSORBER_BLOCKS" {
		for _, w := range working {
			busy = append(busy, svcbooking.AbsorberBlocks(w.Start, w.End,
				cfg.Int("slack.absorberBlockMin"), cfg.Int("slack.absorberEveryMin"))...)
		}
	}

	return svcbooking.SubtractIntervals(working, busy), nil
}

func (uc *bookingUseCase) CreateBooking(ctx context.Context, in ucinterfaces.CreateBookingInput) (*domain.Booking, error) {
	svcScope := ""
	if len(in.ServiceIDs) == 1 {
		svcScope = in.ServiceIDs[0]
	}
	cfg, err := uc.config.Resolve(ctx, ucinterfaces.ConfigScope{CategoryID: uc.categoryForService(ctx, svcScope), ShopID: in.ShopID, ServiceID: svcScope, ResourceID: in.ResourceID})
	if err != nil {
		return nil, err
	}
	if !cfg.Bool("booking.enabled") {
		return nil, ErrBookingDisabled
	}

	now := uc.clock.Now()
	// The min-lead / max-advance / paused guards are customer-facing self-service
	// rules. A seller adding a walk-in / phone booking is physically in control,
	// so those guards don't apply to seller-initiated sources.
	if !sellerInitiated(in.Source) {
		if pausedUntilActive(cfg, now) {
			return nil, ErrBookingPaused
		}
		if in.Start.Before(now.Add(time.Duration(cfg.Int("booking.minLeadMin")) * time.Minute)) {
			return nil, ErrOutsideWindow
		}
		if in.Start.After(now.AddDate(0, 0, cfg.Int("booking.maxAdvanceDays"))) {
			return nil, ErrOutsideWindow
		}
	}

	if in.CustomerID != "" {
		count, err := uc.bookings.CountActiveForCustomer(ctx, in.ShopID, in.CustomerID)
		if err != nil {
			return nil, err
		}
		if count >= int64(cfg.Int("customer.maxActivePerShop")) {
			return nil, ErrTooManyActive
		}
	}

	svcs, err := uc.loadServices(ctx, in.ShopID, in.ServiceIDs)
	if err != nil {
		return nil, err
	}

	// Candidate resources: the chosen one, or every eligible one for "any".
	resources, err := uc.eligibleResources(ctx, in.ShopID, in.ResourceID, in.ServiceIDs)
	if err != nil {
		return nil, err
	}
	if len(resources) == 0 {
		return nil, ErrNoResource
	}

	status := domain.BookingConfirmed
	if cfg.String("booking.approvalMode") == "REQUEST" {
		status = domain.BookingRequested
	}

	code, err := uc.uniqueCode(ctx)
	if err != nil {
		return nil, err
	}

	anyResource := in.ResourceID == ""
	var lastErr error
	for _, res := range resources {
		plannedDur := uc.plannedDuration(ctx, cfg, res.ID, svcs)
		end := in.Start.Add(plannedDur)
		resID := res.ID
		b := &domain.Booking{
			Code:                 code,
			ShopID:               in.ShopID,
			ServiceIDs:           in.ServiceIDs,
			ResourceID:           &resID,
			AnyResource:          anyResource,
			Mode:                 domain.BookingModeSlot,
			CustomerName:         in.CustomerName,
			CustomerPhone:        in.CustomerPhone,
			Source:               in.Source,
			Status:               status,
			StartAt:              &in.Start,
			EndAt:                &end,
			PlannedDurationMin:   int(plannedDur / time.Minute),
			PriceDisplayCurrency: "INR",
		}
		if in.CustomerID != "" {
			b.CustomerID = &in.CustomerID
		}
		if in.Note != "" {
			b.Note = in.Note
		}
		for _, s := range svcs {
			b.PriceDisplayAmountMinor += s.PriceDisplayAmountMinor
		}

		err := uc.createBookingFreshCode(ctx, b)
		if err == nil {
			_ = uc.appendCreatedEvent(ctx, b, in.Source)
			if !sellerInitiated(in.Source) {
				uc.notifyNewBooking(b)
			}
			return b, nil
		}
		var overlap repointerfaces.ErrBookingOverlap
		if errors.As(err, &overlap) {
			lastErr = ErrSlotTaken
			continue // try next eligible resource (for "any")
		}
		return nil, err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, ErrNoResource
}

func (uc *bookingUseCase) CreateToken(ctx context.Context, shopID, serviceID, customerID, customerName, customerPhone string, source domain.BookingSource) (*domain.Booking, error) {
	cfg, err := uc.config.Resolve(ctx, ucinterfaces.ConfigScope{CategoryID: uc.categoryForService(ctx, serviceID), ShopID: shopID, ServiceID: serviceID})
	if err != nil {
		return nil, err
	}
	if !cfg.Bool("booking.enabled") {
		return nil, ErrBookingDisabled
	}
	if pausedUntilActive(cfg, uc.clock.Now()) {
		return nil, ErrBookingPaused
	}

	location := loc(cfg)
	now := uc.clock.Now()
	queueDate := time.Date(now.In(location).Year(), now.In(location).Month(), now.In(location).Day(), 0, 0, 0, 0, location)

	svc, err := uc.services.GetService(ctx, serviceID)
	if err != nil {
		return nil, err
	}
	serviceMin := cfg.Int("token.fixedServiceMin")
	if cfg.String("token.serviceTimeSource") == "HISTORY" {
		serviceMin = int(uc.plannedDuration(ctx, cfg, "", []domain.BookingService{*svc}) / time.Minute)
	}
	maxQueue := cfg.Int("token.maxQueueLength")

	// Retry on a duplicate (shop, day, token_number) under concurrency: the
	// uidx_bookings_queue unique index rejects a colliding token, so we recompute
	// the next number and try again.
	for attempt := 0; attempt < 6; attempt++ {
		next, err := uc.bookings.NextTokenNumber(ctx, shopID, queueDate)
		if err != nil {
			return nil, err
		}
		if next > maxQueue {
			return nil, ErrQueueFull
		}
		code, err := uc.uniqueCode(ctx)
		if err != nil {
			return nil, err
		}
		predicted := now.Add(time.Duration((next-1)*serviceMin) * time.Minute) // rough ETA from queue head
		qd := queueDate
		tokenNum := next

		b := &domain.Booking{
			Code:                    code,
			ShopID:                  shopID,
			ServiceIDs:              []string{serviceID},
			Mode:                    domain.BookingModeToken,
			CustomerName:            customerName,
			CustomerPhone:           customerPhone,
			Source:                  source,
			Status:                  domain.BookingConfirmed,
			TokenNumber:             &tokenNum,
			QueueDate:               &qd,
			PlannedDurationMin:      serviceMin,
			PredictedStart:          &predicted,
			PriceDisplayAmountMinor: svc.PriceDisplayAmountMinor,
			PriceDisplayCurrency:    "INR",
		}
		if customerID != "" {
			b.CustomerID = &customerID
		}
		err = uc.bookings.CreateBooking(ctx, b)
		if err == nil {
			_ = uc.appendCreatedEvent(ctx, b, source)
			if !sellerInitiated(source) {
				uc.notifyNewBooking(b)
			}
			return b, nil
		}
		var dup repointerfaces.ErrBookingDuplicate
		if errors.As(err, &dup) {
			continue // token or code collided — recompute and retry
		}
		return nil, err
	}
	return nil, ErrSlotTaken
}

func (uc *bookingUseCase) GetByCode(ctx context.Context, code string) (*domain.Booking, error) {
	return uc.bookings.GetBookingByCode(ctx, code)
}

// allowedTransitions is the Phase-1 status state machine.
var allowedTransitions = map[domain.BookingStatus][]domain.BookingStatus{
	domain.BookingRequested: {domain.BookingConfirmed, domain.BookingDeclined, domain.BookingCancelledByCustomer, domain.BookingCancelledBySeller},
	domain.BookingConfirmed: {domain.BookingCheckedIn, domain.BookingInService, domain.BookingNoShow, domain.BookingAutoReleased, domain.BookingCancelledByCustomer, domain.BookingCancelledBySeller},
	domain.BookingCheckedIn: {domain.BookingInService, domain.BookingNoShow, domain.BookingCancelledBySeller},
	domain.BookingInService: {domain.BookingCompleted, domain.BookingCancelledBySeller},
}

func (uc *bookingUseCase) Transition(ctx context.Context, bookingID, requireShopID string, to domain.BookingStatus, actor domain.BookingEventActor, reason, note string) (*domain.Booking, error) {
	b, err := uc.bookings.GetBookingByID(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	// Ownership guard: a seller may only transition bookings at their own shop.
	// requireShopID is "" for public (by-code) callers, where the unguessable
	// code is itself the authorization.
	if requireShopID != "" && b.ShopID != requireShopID {
		return nil, ErrBookingForbidden
	}
	if !transitionAllowed(b.Status, to) {
		return nil, ErrInvalidTransition
	}

	now := uc.clock.Now()
	switch to {
	case domain.BookingConfirmed:
		b.ConfirmedAt = &now
	case domain.BookingCheckedIn:
		b.CheckInAt = &now
	case domain.BookingInService:
		b.ActualStart = &now
	case domain.BookingCompleted:
		b.ActualEnd = &now
		uc.learnDuration(ctx, b)
	case domain.BookingAutoReleased:
		b.AutoReleasedAt = &now
	}
	from := b.Status
	b.Status = to

	note = strings.TrimSpace(note)
	isCancelLike := to == domain.BookingCancelledBySeller || to == domain.BookingCancelledByCustomer || to == domain.BookingDeclined
	if isCancelLike && note != "" {
		n := note
		b.CancelReason = &n
	}

	payload, _ := json.Marshal(map[string]any{"from": from, "to": to, "reason": reason, "note": note})
	event := &domain.BookingEvent{
		BookingID: b.ID,
		Type:      "STATUS_" + string(to),
		Actor:     actor,
		Payload:   payload,
	}
	if err := uc.bookings.UpdateBookingStatus(ctx, b, event); err != nil {
		return nil, err
	}

	// Best-effort notifications (spec §8): scheduled is handled at create; here
	// we cover confirmed and cancelled. A cancellation's notification includes
	// the seller's note when one was given, so the customer sees why.
	switch to {
	case domain.BookingConfirmed:
		uc.notifyCustomerOutcome(b, "booking_confirmed", "")
	case domain.BookingCancelledByCustomer:
		uc.notifySeller(b, "booking_cancelled", "Booking cancelled", "A customer cancelled their appointment.", "booked")
	case domain.BookingCancelledBySeller, domain.BookingDeclined:
		uc.notifyCustomerOutcome(b, "booking_cancelled", note)
		// Self-ack: confirms the cancel went through, visible on any of the
		// seller's signed-in devices.
		if actor == domain.ActorSeller {
			uc.notifySeller(b, "booking_cancelled_ack", "Booking cancelled", "You cancelled this booking.", "booked")
		}
	}
	return b, nil
}

// learnDuration updates the (resource, service) duration stats on completion
// (spec §5.1). Best-effort: a failure here must not fail the completion.
func (uc *bookingUseCase) learnDuration(ctx context.Context, b *domain.Booking) {
	if b.ResourceID == nil || b.ActualStart == nil || b.ActualEnd == nil || len(b.ServiceIDs) == 0 {
		return
	}
	actualMin := int(b.ActualEnd.Sub(*b.ActualStart) / time.Minute)
	if actualMin <= 0 {
		return
	}
	cfg, err := uc.config.Resolve(ctx, ucinterfaces.ConfigScope{ShopID: b.ShopID})
	if err != nil {
		return
	}
	history := cfg.Int("duration.historySamples")
	minSamples := cfg.Int("duration.minSamples")
	fallbackMult := cfg.Float("duration.fallbackMultiplier")
	predictionPct := cfg.Int("duration.predictionPercentile")
	planningPct := cfg.Int("slot.planningPercentile")

	for _, sid := range b.ServiceIDs {
		var samples []int
		if stat, err := uc.services.GetDurationStat(ctx, *b.ResourceID, sid); err == nil && stat != nil {
			samples = int64sToInts(stat.Samples)
		}
		samples = svcbooking.AppendSample(samples, actualMin, history)
		menuDur := 0
		if svc, err := uc.services.GetService(ctx, sid); err == nil && svc != nil {
			menuDur = svc.MenuDurationMin
		}
		est := svcbooking.EstimateDuration(samples, menuDur, minSamples, fallbackMult, predictionPct, planningPct)
		_ = uc.services.UpsertDurationStat(ctx, &domain.DurationStat{
			ResourceID: *b.ResourceID,
			ServiceID:  sid,
			Samples:    intsToInt64s(samples),
			P50:        est.P50,
			P80:        est.P80,
		})
	}
}

// ── helpers ─────────────────────────────────────────────────────────────────

// categoryForService resolves the CATEGORY config-override scope for a service
// via its sub-category. Best-effort: returns "" (no category layer) on any miss.
func (uc *bookingUseCase) categoryForService(ctx context.Context, serviceID string) string {
	if serviceID == "" {
		return ""
	}
	s, err := uc.services.GetService(ctx, serviceID)
	if err != nil || s == nil {
		return ""
	}
	cat, err := uc.services.GetCategoryIDBySubCategory(ctx, s.SubCategoryID)
	if err != nil {
		return ""
	}
	return cat
}

// sellerInitiated reports whether a booking source is created by the seller
// (walk-in / phone / seller), which bypasses customer self-service time guards.
func sellerInitiated(src domain.BookingSource) bool {
	return src == domain.BookingSourceWalkIn || src == domain.BookingSourcePhone || src == domain.BookingSourceSeller
}

// createBookingFreshCode inserts b, regenerating the public code on a duplicate-
// code collision (astronomically rare). Overlap errors propagate unchanged so
// the caller can try the next resource.
func (uc *bookingUseCase) createBookingFreshCode(ctx context.Context, b *domain.Booking) error {
	for attempt := 0; attempt < 3; attempt++ {
		err := uc.bookings.CreateBooking(ctx, b)
		if err == nil {
			return nil
		}
		var dup repointerfaces.ErrBookingDuplicate
		if errors.As(err, &dup) {
			code, cerr := uc.uniqueCode(ctx)
			if cerr != nil {
				return cerr
			}
			b.ID = ""
			b.Code = code
			continue
		}
		return err
	}
	return ErrSlotTaken
}

func (uc *bookingUseCase) loadServices(ctx context.Context, shopID string, serviceIDs []string) ([]domain.BookingService, error) {
	if len(serviceIDs) == 0 {
		return nil, fmt.Errorf("at least one service is required")
	}
	out := make([]domain.BookingService, 0, len(serviceIDs))
	for _, id := range serviceIDs {
		s, err := uc.services.GetService(ctx, id)
		if err != nil {
			return nil, err
		}
		if s.ShopID != shopID || !s.Active {
			return nil, fmt.Errorf("service %s is not bookable at this shop", id)
		}
		out = append(out, *s)
	}
	return out, nil
}

// eligibleResources returns the chosen resource (if any) or all active resources
// that can serve every requested service.
func (uc *bookingUseCase) eligibleResources(ctx context.Context, shopID, resourceID string, serviceIDs []string) ([]domain.BookingResource, error) {
	all, err := uc.services.ListResourcesByShop(ctx, shopID, true)
	if err != nil {
		return nil, err
	}
	var out []domain.BookingResource
	for _, r := range all {
		if resourceID != "" && r.ID != resourceID {
			continue
		}
		if resourceCanServe(r, serviceIDs) {
			out = append(out, r)
		}
	}
	// A shop that enabled a service but never added staff/chairs still needs
	// somewhere to put the booking. Provision one default resource (idempotent,
	// deterministic per-shop id) so the service is bookable out of the box.
	if len(out) == 0 && resourceID == "" {
		def, err := uc.ensureDefaultResource(ctx, shopID)
		if err != nil {
			return nil, err
		}
		if def != nil {
			out = append(out, *def)
		}
	}
	return out, nil
}

// normalizeClockTime parses a shop time in any common format (24h, with
// seconds, or 12h AM/PM) and returns it as "HH:MM" for the slot engine. Returns
// ok=false when it can't be parsed, so callers can fall back to a default.
func normalizeClockTime(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	for _, layout := range []string{"15:04", "15:04:05", "15:04:05.000", "3:04 PM", "03:04 PM", "3:04PM", "03:04PM", "3 PM", "3PM"} {
		if t, err := time.Parse(layout, strings.ToUpper(s)); err == nil {
			return t.Format("15:04"), true
		}
	}
	return "", false
}

// defaultResourceID is a stable, per-shop id for the auto-provisioned resource,
// kept within varchar(32) (cuid2 is 24 chars, so "bres_"+suffix ≤ 29).
func defaultResourceID(shopID string) string {
	suffix := shopID
	if i := strings.Index(shopID, "_"); i >= 0 {
		suffix = shopID[i+1:]
	}
	id := "bres_" + suffix
	if len(id) > 32 {
		id = id[:32]
	}
	return id
}

// ensureDefaultResource returns the shop's auto-provisioned default resource,
// creating it on first use. Idempotent: the deterministic id means a concurrent
// create just conflicts and we re-read it.
func (uc *bookingUseCase) ensureDefaultResource(ctx context.Context, shopID string) (*domain.BookingResource, error) {
	id := defaultResourceID(shopID)
	res := &domain.BookingResource{
		ID:     id,
		ShopID: shopID,
		Type:   domain.ResourceStaff,
		Name:   "Default",
		// A nil pq.StringArray serialises as SQL NULL, not the column's DB
		// DEFAULT '{}' — GORM sends every non-omitted field explicitly, bypassing
		// the default. The column is NOT NULL, so this must be a real (empty,
		// non-nil) array: "serves every service" (resourceCanServe treats an
		// empty list as unrestricted).
		ServiceIDs: pq.StringArray{},
		Capacity:   1,
		Active:     true,
	}
	if err := uc.services.CreateResource(ctx, res); err != nil {
		// Most likely a concurrent create on the same deterministic id — re-read.
		if existing, gerr := uc.services.GetResource(ctx, id); gerr == nil && existing != nil && existing.ID != "" {
			return existing, nil
		}
		return nil, err
	}
	return res, nil
}

func resourceCanServe(r domain.BookingResource, serviceIDs []string) bool {
	if len(r.ServiceIDs) == 0 {
		return true // serves everything
	}
	set := make(map[string]struct{}, len(r.ServiceIDs))
	for _, s := range r.ServiceIDs {
		set[s] = struct{}{}
	}
	for _, want := range serviceIDs {
		if _, ok := set[want]; !ok {
			return false
		}
	}
	return true
}

const base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// uniqueCode generates a 7-char base62 public code not already in use.
func (uc *bookingUseCase) uniqueCode(ctx context.Context) (string, error) {
	for attempt := 0; attempt < 8; attempt++ {
		code, err := randBase62(7)
		if err != nil {
			return "", err
		}
		exists, err := uc.bookings.CodeExists(ctx, code)
		if err != nil {
			return "", err
		}
		if !exists {
			return code, nil
		}
	}
	return "", fmt.Errorf("could not generate a unique booking code")
}

func randBase62(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	out := make([]byte, n)
	for i, b := range buf {
		out[i] = base62[int(b)%len(base62)]
	}
	return string(out), nil
}

// sellerBookingChannelID is the seller app's booking alert channel.
const sellerBookingChannelID = "booking_channel_v2"

// notifySeller sends a best-effort FCM push to the shop's seller (fire-and-
// forget). `tab` tells the seller app which Appointments tab to open
// ("requests" or "booked"); booking_code lets it highlight the booking.
func (uc *bookingUseCase) notifySeller(b *domain.Booking, eventType, title, body, tab string) {
	if uc.notifier == nil {
		return
	}
	shopID, code, id := b.ShopID, b.Code, b.ID
	go func() {
		ctx := context.Background()
		sound := "booking_alert"
		if cfg, err := uc.config.Resolve(ctx, ucinterfaces.ConfigScope{ShopID: shopID}); err == nil {
			if s := cfg.String("seller.alertSound"); s != "" {
				sound = s
			}
		}
		_, _ = uc.notifier.SendPushNotification(ctx, request.SendPushRequest{
			OwnerID:   shopID,
			OwnerType: "seller",
			Title:     title,
			Body:      body,
			EventType: eventType,
			Data: map[string]string{
				"event_type": eventType,
				"route":      "/appointments",
				"tab":        tab,
				"sound":      sound,
				// Seller app channel (versioned: Android fixes a channel's sound
				// at creation). Keep in sync with kBookingChannelId in seller-app.
				"android_channel_id": sellerBookingChannelID,
				"booking_code":       code,
				"booking_id":         id,
				"document_id":        id,
			},
		})
	}()
}

// notifyNewBooking tells the seller about a booking a customer just made:
// "New booking request" when it waits for the seller (approval mode REQUEST),
// "New booking confirmed" when it was auto-confirmed — and, for an
// auto-confirmed booking, also tells the customer it's confirmed.
func (uc *bookingUseCase) notifyNewBooking(b *domain.Booking) {
	if uc.notifier == nil {
		return
	}
	bb := *b
	go func() {
		ctx := context.Background()
		d := uc.describeBooking(ctx, &bb)
		who := bb.CustomerName
		if who == "" {
			who = "A customer"
		}
		parts := []string{who}
		if d.services != "" {
			parts = append(parts, d.services)
		}
		if d.when != "" {
			parts = append(parts, d.when)
		}
		summary := strings.Join(parts, " · ")

		if bb.Status == domain.BookingRequested {
			uc.notifySeller(&bb, "booking_created", "New booking request",
				summary+". Tap to confirm or decline.", "requests")
			return
		}
		title := "New booking confirmed"
		if bb.Mode == domain.BookingModeToken && bb.TokenNumber != nil {
			title = fmt.Sprintf("New token #%d", *bb.TokenNumber)
		}
		uc.notifySeller(&bb, "booking_created", title, summary+".", "booked")
		// Auto-confirmed: the customer gets their confirmation right away.
		uc.notifyCustomerOutcome(&bb, "booking_confirmed", "")
	}()
}

// notifyCustomerOutcome tells the customer their booking was confirmed or
// declined/cancelled, naming the shop, service and time, with a link to the
// booking's status page (opened by the website's push click handler).
func (uc *bookingUseCase) notifyCustomerOutcome(b *domain.Booking, eventType, reason string) {
	if uc.notifier == nil || b.CustomerID == nil || *b.CustomerID == "" {
		return
	}
	bb := *b
	go func() {
		ctx := context.Background()
		d := uc.describeBooking(ctx, &bb)
		what := d.services
		if what == "" {
			what = "appointment"
		}
		where := ""
		if d.shopName != "" {
			where = " at " + d.shopName
		}
		when := ""
		if d.when != "" {
			when = " on " + d.when
		}

		var title, body string
		switch {
		case eventType == "booking_confirmed":
			title = "Booking confirmed"
			body = fmt.Sprintf("Your %s%s%s is confirmed.", what, where, when)
		case bb.Status == domain.BookingDeclined:
			title = "Booking declined"
			body = fmt.Sprintf("Your %s%s%s was declined by the shop.", what, where, when)
		default:
			title = "Booking cancelled"
			body = fmt.Sprintf("Your %s%s%s was cancelled by the shop.", what, where, when)
		}
		if reason != "" && eventType != "booking_confirmed" {
			body += " Reason: " + reason
		}
		uc.notifyCustomer(&bb, eventType, title, body)
	}()
}

// notifyCustomer sends a best-effort FCM push to the booking's customer, when
// one is linked — to their app and to any browser they enabled website
// notifications on. `link` opens the booking's status page on tap.
func (uc *bookingUseCase) notifyCustomer(b *domain.Booking, eventType, title, body string) {
	if uc.notifier == nil || b.CustomerID == nil || *b.CustomerID == "" {
		return
	}
	customerID, code, id, status := *b.CustomerID, b.Code, b.ID, string(b.Status)
	go func() {
		_, _ = uc.notifier.SendPushNotification(context.Background(), request.SendPushRequest{
			OwnerID:   customerID,
			OwnerType: "user",
			Title:     title,
			Body:      body,
			EventType: eventType,
			Data: map[string]string{
				"event_type":     eventType,
				"booking_code":   code,
				"booking_status": status,
				"document_id":    id,
				"link":           "/b/" + code,
			},
		})
	}()
}

type bookingDescription struct {
	services string // "Threading" / "Threading, Facial"
	when     string // "Tue, 16 Dec, 10:00 AM" (shop-local) / "Token #4, Tue, 16 Dec"
	shopName string
}

// describeBooking resolves the human-readable bits of a notification. Every
// lookup is best-effort: a failure just leaves that part out.
func (uc *bookingUseCase) describeBooking(ctx context.Context, b *domain.Booking) bookingDescription {
	var d bookingDescription
	if svcs, err := uc.loadServices(ctx, b.ShopID, b.ServiceIDs); err == nil {
		names := make([]string, 0, len(svcs))
		for _, s := range svcs {
			if s.Name != "" {
				names = append(names, s.Name)
			}
		}
		d.services = strings.Join(names, ", ")
	}
	location := time.UTC
	if cfg, err := uc.config.Resolve(ctx, ucinterfaces.ConfigScope{ShopID: b.ShopID}); err == nil {
		location = loc(cfg)
	}
	switch {
	case b.StartAt != nil:
		d.when = b.StartAt.In(location).Format("Mon, 2 Jan, 3:04 PM")
	case b.QueueDate != nil:
		d.when = b.QueueDate.Format("Mon, 2 Jan")
		if b.TokenNumber != nil {
			d.when = fmt.Sprintf("Token #%d, %s", *b.TokenNumber, d.when)
		}
	}
	if name, err := uc.services.GetShopName(ctx, b.ShopID); err == nil {
		d.shopName = name
	}
	return d
}

func (uc *bookingUseCase) appendCreatedEvent(ctx context.Context, b *domain.Booking, source domain.BookingSource) error {
	actor := domain.ActorCustomer
	if source == domain.BookingSourceSeller || source == domain.BookingSourceWalkIn || source == domain.BookingSourcePhone {
		actor = domain.ActorSeller
	}
	payload, _ := json.Marshal(map[string]any{"status": b.Status, "source": source})
	return uc.bookings.AppendEvent(ctx, &domain.BookingEvent{
		BookingID: b.ID,
		Type:      "CREATED",
		Actor:     actor,
		Payload:   payload,
	})
}

func transitionAllowed(from, to domain.BookingStatus) bool {
	for _, allowed := range allowedTransitions[from] {
		if allowed == to {
			return true
		}
	}
	return false
}

// pausedUntilActive reports whether booking.pausedUntil is set to a future time.
func pausedUntilActive(cfg svcbooking.ResolvedConfig, now time.Time) bool {
	s := cfg.String("booking.pausedUntil")
	if s == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return false
	}
	return t.After(now)
}

func decodeBreaks(date time.Time, raw json.RawMessage, location *time.Location) []svcbooking.Interval {
	if len(raw) == 0 {
		return nil
	}
	var breaks []struct {
		Start string `json:"start"`
		End   string `json:"end"`
	}
	if err := json.Unmarshal(raw, &breaks); err != nil {
		return nil
	}
	var out []svcbooking.Interval
	for _, b := range breaks {
		if iv, ok := svcbooking.WorkingInterval(date, b.Start, b.End, location); ok {
			out = append(out, iv)
		}
	}
	return out
}

func int64sToInts(in []int64) []int {
	out := make([]int, len(in))
	for i, v := range in {
		out[i] = int(v)
	}
	return out
}

func intsToInt64s(in []int) []int64 {
	out := make([]int64, len(in))
	for i, v := range in {
		out[i] = int64(v)
	}
	return out
}
