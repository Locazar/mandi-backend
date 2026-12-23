package usecase

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	svcbooking "github.com/rohit221990/mandi-backend/pkg/service/booking"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"gorm.io/gorm"
)

// Sentinel errors surfaced to handlers for appropriate HTTP status mapping.
var (
	ErrBookingDisabled = errors.New("booking is not enabled for this shop")
	ErrBookingPaused   = errors.New("booking is paused for today")
	ErrOutsideWindow   = errors.New("requested time is outside the bookable window")
	ErrTooManyActive   = errors.New("customer has too many active bookings at this shop")
	ErrNoResource      = errors.New("no eligible resource is available for this time")
	// ErrStaffBusy: starting a service for someone who is still serving another.
	ErrStaffBusy         = errors.New("that staff member is still serving someone; finish that service first")
	ErrSlotTaken         = errors.New("that slot has just been taken")
	ErrQueueFull         = errors.New("the queue is full")
	ErrInvalidTransition = errors.New("invalid status transition")
	ErrBookingForbidden  = errors.New("booking does not belong to this shop")
	ErrTimeBlocked       = errors.New("that time is blocked off")
	ErrBlockHasBookings  = errors.New("there are bookings in that time; move or cancel them first")
)

type bookingUseCase struct {
	bookings repointerfaces.BookingRepository
	services repointerfaces.BookingServiceRepository
	config   ucinterfaces.BookingConfigUseCase
	notifier ucinterfaces.NotificationUseCase
	clock    svcbooking.Clock
	// avail lets a crowd asking for the same day share one computation. Nil
	// (as in tests that build the use case directly) means no caching.
	avail *availabilityCache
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
		avail:    newAvailabilityCache(),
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

// AvailableSlots is what customers see. It may serve a few-seconds-old answer
// shared with other visitors asking the same thing (see availabilityCache);
// booking itself never relies on it.
func (uc *bookingUseCase) AvailableSlots(ctx context.Context, shopID string, serviceIDs []string, resourceID string, date time.Time) ([]ucinterfaces.AvailabilitySlot, error) {
	return uc.avail.get(ctx, shopID, availKey(shopID, serviceIDs, resourceID, date),
		func(c context.Context) ([]ucinterfaces.AvailabilitySlot, error) {
			return uc.availableSlots(c, shopID, serviceIDs, resourceID, date)
		})
}

// availableSlots computes a day's slots from the current state of the shop.
func (uc *bookingUseCase) availableSlots(ctx context.Context, shopID string, serviceIDs []string, resourceID string, date time.Time) ([]ucinterfaces.AvailabilitySlot, error) {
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
	providers, equipment, err := uc.splitEquipment(ctx, shopID, equipmentType(svcs), resources)
	if err != nil {
		return nil, err
	}

	dayEnd := dayStart.AddDate(0, 0, 1)
	shortest, err := uc.shortestServiceDuration(ctx, cfg, shopID)
	if err != nil {
		return nil, err
	}
	eqBusy, err := uc.equipmentBusy(ctx, shopID, equipment, dayStart.UTC(), dayEnd.UTC())
	if err != nil {
		return nil, err
	}
	ordered, err := uc.byFewestBookings(ctx, providers, dayStart.UTC(), dayEnd.UTC())
	if err != nil {
		return nil, err
	}

	stepMin := cfg.Int("slot.stepMin")
	if own := serviceSlotStep(svcs); own > 0 {
		stepMin = own // the seller chose this service's gap when adding it
	}
	type merged struct{ slot ucinterfaces.AvailabilitySlot }
	byStart := map[int64]*merged{}
	var order []int64
	var perProvider []ucinterfaces.AvailabilitySlot
	for _, res := range ordered {
		svcsForRes, err := uc.servicesFor(ctx, res.ID, svcs)
		if err != nil {
			return nil, err
		}
		plannedDur := uc.plannedDuration(ctx, cfg, res.ID, svcsForRes)
		free, err := uc.freeIntervals(ctx, cfg, shopID, res.ID, date, location)
		if err != nil {
			return nil, err
		}
		// Gaps are judged against free time without the slack blocks: those
		// are held back on purpose, so they must not cut the day into pieces
		// that each look like an unbookable hole.
		ref, err := uc.freeIntervals(ctx, cfgNoSlack(cfg), shopID, res.ID, date, location)
		if err != nil {
			return nil, err
		}
		for _, c := range svcbooking.GenerateClassifiedSlotsRef(free, ref, plannedDur, stepMin, earliest, shortest) {
			end := c.Start.Add(plannedDur)
			if len(equipment) > 0 && len(freeEquipment(equipment, eqBusy, c.Start, end)) == 0 {
				continue // every shared chair/machine is taken
			}
			slot := ucinterfaces.AvailabilitySlot{Start: c.Start.UTC(), End: end.UTC(), ResourceID: res.ID, LowPriority: c.Low}
			if resourceID != "" {
				perProvider = append(perProvider, slot)
				continue
			}
			// "Any available": a time shows once if any provider is free. The
			// provider with the fewest bookings is listed first, so it wins.
			key := slot.Start.Unix()
			m, seen := byStart[key]
			if !seen {
				byStart[key] = &merged{slot: slot}
				order = append(order, key)
				continue
			}
			if m.slot.LowPriority && !slot.LowPriority {
				m.slot = slot // a normal slot with another provider beats a low one
			}
		}
	}
	all := perProvider
	for _, k := range order {
		all = append(all, byStart[k].slot)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Start.Before(all[j].Start) })
	return applyLowPriority(all, cfg.Int("slot.lowPriorityShowBelow")), nil
}

func filterResource(rs []domain.BookingResource, id string) []domain.BookingResource {
	var out []domain.BookingResource
	for _, r := range rs {
		if r.ID == id {
			out = append(out, r)
		}
	}
	return out
}

// applyLowPriority keeps normal slots, and adds the low-priority ones only
// when fewer than showBelow normal slots remain.
func applyLowPriority(all []ucinterfaces.AvailabilitySlot, showBelow int) []ucinterfaces.AvailabilitySlot {
	normal := 0
	for _, s := range all {
		if !s.LowPriority {
			normal++
		}
	}
	if normal >= showBelow {
		out := make([]ucinterfaces.AvailabilitySlot, 0, normal)
		for _, s := range all {
			if !s.LowPriority {
				out = append(out, s)
			}
		}
		return out
	}
	return all
}

// freeIntervals builds the free time for a resource on a date: working hours
// minus breaks, exceptions, active bookings and absorber blocks.
func (uc *bookingUseCase) freeIntervals(ctx context.Context, cfg svcbooking.ResolvedConfig, shopID, resourceID string, date time.Time, location *time.Location) ([]svcbooking.Interval, error) {
	return uc.freeIntervalsIgnoring(ctx, cfg, shopID, resourceID, date, location, "")
}

// freeIntervalsIgnoring is freeIntervals as if booking ignoreID did not exist,
// so a booking can be moved into time that overlaps its own current slot.
func (uc *bookingUseCase) freeIntervalsIgnoring(ctx context.Context, cfg svcbooking.ResolvedConfig, shopID, resourceID string, date time.Time, location *time.Location, ignoreID string) ([]svcbooking.Interval, error) {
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
		if b.ID == ignoreID {
			continue
		}
		if b.StartAt != nil && b.EndAt != nil {
			busy = append(busy, svcbooking.Interval{Start: b.StartAt.In(location), End: b.EndAt.In(location)})
		}
	}

	// Time the seller blocked off (shop-wide or for this provider).
	blocks, err := uc.bookings.ListBlocks(ctx, shopID, resourceID, dayStart.UTC(), dayEnd.UTC())
	if err != nil {
		return nil, err
	}
	for _, bl := range blocks {
		busy = append(busy, svcbooking.Interval{Start: bl.StartAt.In(location), End: bl.EndAt.In(location)})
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

	// A retried request (double tap, network retry) returns the booking the
	// first request made instead of creating a second one.
	key := strings.TrimSpace(in.IdempotencyKey)
	if len(key) > 80 {
		return nil, fmt.Errorf("%w: idempotency key is too long", ErrInvalidInput)
	}
	if key != "" {
		existing, gerr := uc.bookings.GetBookingByIdempotencyKey(ctx, in.ShopID, key)
		if gerr == nil {
			return existing, nil
		}
		if !errors.Is(gerr, gorm.ErrRecordNotFound) {
			return nil, gerr
		}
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

	// Customer rules for self-service bookings: the shop's blocked list, the
	// per-day limit, overlapping bookings and the no-show history.
	needsApproval, approvalNote, err := uc.checkCustomer(ctx, cfg, in, svcs, now)
	if err != nil {
		// A double tap or retry races its twin: the twin's booking now makes
		// this one look like an overlap or a second booking. That customer
		// asked once, so they get the booking that was made, not an error.
		if key != "" {
			if existing, gerr := uc.bookings.GetBookingByIdempotencyKey(ctx, in.ShopID, key); gerr == nil {
				return existing, nil
			}
		}
		return nil, err
	}

	// Candidate providers: the chosen one, or every eligible one for "any".
	resources, err := uc.eligibleResources(ctx, in.ShopID, in.ResourceID, in.ServiceIDs)
	if err != nil {
		return nil, err
	}
	if len(resources) == 0 {
		return nil, ErrNoResource
	}
	providers, equipment, err := uc.splitEquipment(ctx, in.ShopID, equipmentType(svcs), resources)
	if err != nil {
		return nil, err
	}
	if len(providers) == 0 {
		return nil, ErrNoResource
	}
	// "Any available" goes to the qualified provider with the fewest bookings
	// that day, so work is shared evenly.
	location := loc(cfg)
	dayStart := time.Date(in.Start.In(location).Year(), in.Start.In(location).Month(), in.Start.In(location).Day(), 0, 0, 0, 0, location)
	if in.ResourceID == "" {
		providers, err = uc.byFewestBookings(ctx, providers, dayStart.UTC(), dayStart.AddDate(0, 0, 1).UTC())
		if err != nil {
			return nil, err
		}
	}

	status := domain.BookingConfirmed
	if cfg.String("booking.approvalMode") == "REQUEST" || needsApproval {
		status = domain.BookingRequested
	}

	code, err := uc.uniqueCode(ctx)
	if err != nil {
		return nil, err
	}

	anyResource := in.ResourceID == ""
	var lastErr error
	for _, res := range providers {
		svcsForRes, err := uc.servicesFor(ctx, res.ID, svcs)
		if err != nil {
			return nil, err
		}
		plannedDur := uc.plannedDuration(ctx, cfg, res.ID, svcsForRes)
		end := in.Start.Add(plannedDur)
		resID := res.ID
		// Nothing can be booked into time the seller blocked off.
		if blocked, berr := uc.bookings.ListBlocks(ctx, in.ShopID, res.ID, in.Start, end); berr != nil {
			return nil, berr
		} else if len(blocked) > 0 {
			lastErr = ErrTimeBlocked
			continue
		}
		// A booking also needs a free shared chair/machine when the service
		// uses one: every free candidate is tried, since a concurrent booking
		// may take one before this insert lands.
		candidates := []*domain.BookingResource{nil}
		if len(equipment) > 0 {
			busy, eerr := uc.equipmentBusy(ctx, in.ShopID, equipment, in.Start, end)
			if eerr != nil {
				return nil, eerr
			}
			free := freeEquipment(equipment, busy, in.Start, end)
			if len(free) == 0 {
				lastErr = ErrSlotTaken
				continue
			}
			candidates = candidates[:0]
			for i := range free {
				candidates = append(candidates, &free[i])
			}
		}
		for _, eq := range candidates {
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
			if eq != nil {
				eqID := eq.ID
				b.EquipmentID = &eqID
			}
			if key != "" {
				k := key
				b.IdempotencyKey = &k
			}
			// An unanswered request lapses after the reply window (when the
			// shop turned that on): the clock starts at opening time if the
			// request arrives while the shop is closed.
			if status == domain.BookingRequested && !sellerInitiated(in.Source) && cfg.Bool("request.expiryEnabled") {
				deadline, derr := uc.replyDeadline(ctx, cfg, in.ShopID, now)
				if derr != nil {
					return nil, derr
				}
				b.ExpiresAt = &deadline
			}
			if in.CustomerID != "" {
				b.CustomerID = &in.CustomerID
			}
			if in.Note != "" {
				b.Note = in.Note
			}
			for _, s := range svcsForRes {
				b.PriceDisplayAmountMinor += s.PriceDisplayAmountMinor
			}

			err := uc.createBookingFreshCode(ctx, b)
			if err == nil {
				_ = uc.appendCreatedEvent(ctx, b, in.Source)
				if approvalNote != "" {
					_ = uc.appendApprovalEvent(ctx, b, approvalNote)
				}
				if !sellerInitiated(in.Source) {
					uc.notifyNewBooking(b)
				}
				return b, nil
			}
			var overlap repointerfaces.ErrBookingOverlap
			if errors.As(err, &overlap) {
				lastErr = ErrSlotTaken
				continue // another chair, then the next provider
			}
			if key != "" {
				// Two identical requests raced: the other one won, so return it.
				if existing, gerr := uc.bookings.GetBookingByIdempotencyKey(ctx, in.ShopID, key); gerr == nil {
					return existing, nil
				}
			}
			return nil, err
		}
	}
	if errors.Is(lastErr, ErrSlotTaken) {
		return nil, &SlotTakenError{Alternatives: uc.alternativesAfter(ctx, in.ShopID, in.ServiceIDs, in.ResourceID, in.Start, cfg.Int("slot.alternatives"))}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, ErrNoResource
}

// checkCustomer applies the customer-side booking rules to self-service
// bookings. needsApproval is true when the owner must approve whatever the
// shop's normal setting is; note explains why, for the audit trail.
func (uc *bookingUseCase) checkCustomer(ctx context.Context, cfg svcbooking.ResolvedConfig, in ucinterfaces.CreateBookingInput, svcs []domain.BookingService, now time.Time) (needsApproval bool, note string, err error) {
	if sellerInitiated(in.Source) {
		return false, "", nil
	}
	phone := strings.TrimSpace(in.CustomerPhone)
	if in.CustomerID == "" && phone == "" {
		return false, "", nil // cannot identify the customer: nothing to check
	}

	blocked, err := uc.bookings.IsCustomerBlocked(ctx, in.ShopID, in.CustomerID, phone)
	if err != nil {
		return false, "", err
	}
	if blocked {
		return false, "", ErrCustomerBlocked
	}

	location := loc(cfg)
	local := in.Start.In(location)
	dayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
	activeToday, err := uc.bookings.CountCustomerActiveInRange(ctx, in.ShopID, in.CustomerID, phone, dayStart.UTC(), dayStart.AddDate(0, 0, 1).UTC())
	if err != nil {
		return false, "", err
	}
	if activeToday >= int64(cfg.Int("customer.maxActivePerShopPerDay")) {
		return false, "", ErrTooManyActive
	}

	menu := 0
	for _, s := range svcs {
		menu += s.MenuDurationMin
	}
	if menu < 1 {
		menu = 1
	}
	overlapping, err := uc.bookings.ListCustomerOverlapping(ctx, in.CustomerID, phone, in.Start, in.Start.Add(time.Duration(menu)*time.Minute))
	if err != nil {
		return false, "", err
	}
	if len(overlapping) > 0 && !in.ConfirmOverlap {
		return false, "", &CustomerOverlapError{Existing: overlapping}
	}

	noShows, err := uc.strikeCount(ctx, cfg, in.CustomerID, phone, now)
	if err != nil {
		return false, "", err
	}
	if noShows >= int64(cfg.Int("customer.noShowsNeedApprovalAt")) && cfg.String("customer.noShowPolicy") == "BLOCK" {
		return false, "", ErrCustomerBlocked
	}
	// With payments off, 3 or more no-shows need the owner's approval; 2 means
	// no auto-accept and a reminder confirmation. Both land in PENDING.
	if noShows >= int64(cfg.Int("customer.noShowsNeedConfirmAt")) {
		return true, fmt.Sprintf("owner approval needed: %d recent no-shows", noShows), nil
	}
	return false, "", nil
}

func (uc *bookingUseCase) appendApprovalEvent(ctx context.Context, b *domain.Booking, note string) error {
	payload, _ := json.Marshal(map[string]any{"reason": note})
	return uc.bookings.AppendEvent(ctx, &domain.BookingEvent{
		BookingID: b.ID,
		Type:      "APPROVAL_REQUIRED",
		Actor:     domain.ActorSystem,
		Payload:   payload,
	})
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
			uc.avail.invalidate(b.ShopID)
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
	if v, ok := expectedVersion(ctx); ok && v != b.Version {
		return nil, ErrStaleBooking
	}
	now := uc.clock.Now()
	lc := uc.lazy(ctx, b)
	// A customer cancelling a confirmed booking inside the free-cancellation
	// window is a late cancellation. Cancelling an unanswered request, or
	// cancelling early, is not.
	if to == domain.BookingCancelledByCustomer && actor == domain.ActorCustomer && b.Status == domain.BookingConfirmed {
		cfg, cerr := lc.get()
		if cerr != nil {
			return nil, cerr
		}
		if uc.lateCancelWindow(cfg, b, now) {
			to = domain.BookingCancelledLate
		}
	}
	if !transitionAllowed(b.Status, to) {
		return nil, ErrInvalidTransition
	}
	// Leaving NO_SHOW (undo, or change to completed) is limited in time and
	// reserved for the owner.
	strikeRemoved := false
	if b.Status == domain.BookingNoShow {
		cfg, cerr := lc.get()
		if cerr != nil {
			return nil, cerr
		}
		if werr := noShowChangeAllowed(cfg, b, to, actor, now); werr != nil {
			return nil, werr
		}
		strikeRemoved = true
		b.NoShowAt = nil
	}
	// A stopped service needs a reason, so the owner can explain it later.
	if to == domain.BookingIncomplete && strings.TrimSpace(note) == "" {
		return nil, fmt.Errorf("%w: a reason is required when a service is stopped midway", ErrInvalidInput)
	}
	if svcbooking.IsTerminal(to) {
		clearProposal(b) // an open offer of a new time ends with the booking
	}

	var autoLate string
	switch to {
	case domain.BookingConfirmed:
		if b.ConfirmedAt == nil || strikeRemoved {
			b.ConfirmedAt = &now
		}
	case domain.BookingCheckedIn:
		b.CheckInAt = &now
		var lerr error
		if autoLate, lerr = uc.onCheckIn(ctx, lc, b, now); lerr != nil {
			return nil, lerr
		}
	case domain.BookingInService:
		if err := uc.ensureStaffFree(ctx, b); err != nil {
			return nil, err
		}
		uc.startEarly(ctx, b, now)
		b.ActualStart = &now
	case domain.BookingCompleted:
		b.ActualEnd = &now
		// Only the owner's own "Done" teaches the duration stats; an automatic
		// completion would record the time the owner forgot, not the service.
		if actor != domain.ActorSystem && b.ActualStart != nil {
			uc.learnDuration(ctx, b)
		}
	case domain.BookingIncomplete:
		b.ActualEnd = &now
	case domain.BookingNoShow:
		b.NoShowAt = &now
	case domain.BookingAutoReleased:
		b.AutoReleasedAt = &now
	}
	from := b.Status
	b.Status = to

	note = strings.TrimSpace(note)
	isCancelLike := to == domain.BookingCancelledBySeller || to == domain.BookingCancelledByCustomer || to == domain.BookingCancelledLate || to == domain.BookingDeclined || to == domain.BookingIncomplete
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
		var stale repointerfaces.ErrBookingStale
		var overlap repointerfaces.ErrBookingOverlap
		switch {
		case errors.As(err, &stale):
			return nil, ErrStaleBooking
		case errors.As(err, &overlap):
			// Undoing a no-show re-takes the slot, which may have been given away.
			return nil, ErrSlotTaken
		}
		return nil, err
	}
	uc.avail.invalidate(b.ShopID) // a status change can free or take a slot
	if strikeRemoved {
		raw, _ := json.Marshal(map[string]any{"kind": "no_show", "now": to})
		_ = uc.bookings.AppendEvent(ctx, &domain.BookingEvent{BookingID: b.ID, Type: "STRIKE_REMOVED", Actor: actor, Payload: raw})
	}
	// "Shorten" or "serve in full" chosen in the shop's settings applies as
	// soon as the customer is checked in; failing to apply never undoes the
	// check-in (the owner can still pick by hand).
	switch autoLate {
	case LateShorten:
		if serr := shortenToFit(b, now); serr == nil {
			if serr = uc.save(ctx, b, "LATE_SHORTENED", domain.ActorSystem, map[string]any{"minutes": b.PlannedDurationMin}); serr != nil {
				log.Printf("WARN booking %s: auto-shorten failed: %v", b.ID, serr)
			}
		}
	case LateFull:
		if serr := uc.serveInFull(ctx, b, now); serr != nil && !errors.Is(serr, ErrNextSlotBusy) && !errors.Is(serr, ErrTimeBlocked) {
			log.Printf("WARN booking %s: auto serve-in-full failed: %v", b.ID, serr)
		}
	}

	// Best-effort notifications (spec §8): scheduled is handled at create; here
	// we cover confirmed and cancelled. A cancellation's notification includes
	// the seller's note when one was given, so the customer sees why.
	switch to {
	case domain.BookingNoShow:
		uc.recordStrike(ctx, b, "no_show")
	case domain.BookingCancelledLate:
		if cfg, cerr := lc.get(); cerr == nil && cfg.Bool("customer.lateCancelCountsAsStrike") {
			uc.recordStrike(ctx, b, "late_cancel")
		}
	}
	switch to {
	case domain.BookingConfirmed:
		uc.notifyCustomerOutcome(b, "booking_confirmed", "")
	case domain.BookingExpired:
		uc.notifyCustomerOutcome(b, "booking_expired", "")
		uc.notifySeller(b, "booking_expired", "Request expired", "A booking request wasn't answered in time and was released.", "requests")
	case domain.BookingCancelledByCustomer:
		uc.notifySeller(b, "booking_cancelled", "Booking cancelled", "A customer cancelled their appointment.", "booked")
	case domain.BookingCancelledLate:
		uc.notifySeller(b, "booking_cancelled", "Late cancellation", "A customer cancelled their appointment close to the start time.", "booked")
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
			uc.avail.invalidate(b.ShopID)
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
		delivered, err := uc.notifier.SendPushNotification(ctx, request.SendPushRequest{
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
		// Never fails the booking, but a lost push must be visible in the logs.
		if err != nil {
			log.Printf("[booking] notify seller shop=%s booking=%s event=%s: %v", shopID, code, eventType, err)
		} else if !delivered {
			log.Printf("[booking] seller not notified (no active device) shop=%s booking=%s event=%s", shopID, code, eventType)
		}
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
		case bb.Status == domain.BookingExpired:
			title = "Request not answered"
			body = fmt.Sprintf("The shop didn't reply in time, so your request for %s%s%s was released.", what, where, when)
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
		// When the slot is gone for a reason that is not the customer's, offer
		// the next free times so they can rebook straight away.
		if bb.StartAt != nil && (bb.Status == domain.BookingExpired || bb.Status == domain.BookingDeclined || bb.Status == domain.BookingCancelledBySeller) {
			body += uc.alternativesNote(ctx, &bb)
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
		delivered, err := uc.notifier.SendPushNotification(context.Background(), request.SendPushRequest{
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
		// Never fails the booking, but a lost push must be visible in the logs.
		if err != nil {
			log.Printf("[booking] notify customer booking=%s event=%s: %v", code, eventType, err)
		} else if !delivered {
			log.Printf("[booking] customer not notified (no active device) booking=%s event=%s", code, eventType)
		}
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
	return svcbooking.CanTransition(from, to)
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

// serviceSlotStep is the slot gap the seller set on the service(s) being
// booked, or 0 when none is set. For several services the largest wins, so no
// service gets a finer grid than its seller wanted.
func serviceSlotStep(svcs []domain.BookingService) int {
	step := 0
	for _, s := range svcs {
		if s.SlotStepMin > step {
			step = s.SlotStepMin
		}
	}
	return step
}

// cfgNoSlack is cfg with slack-absorber blocks switched off, for judging real
// gaps between bookings.
func cfgNoSlack(cfg svcbooking.ResolvedConfig) svcbooking.ResolvedConfig {
	out := make(svcbooking.ResolvedConfig, len(cfg))
	for k, v := range cfg {
		out[k] = v
	}
	out["slack.mode"] = "NONE"
	return out
}

// ensureStaffFree refuses to start a service for a staff member (or chair) who
// is already serving as many people as they can: one person at a time unless
// the resource's capacity says otherwise. A booking with no staff member
// assigned is not checked.
func (uc *bookingUseCase) ensureStaffFree(ctx context.Context, b *domain.Booking) error {
	if b.ResourceID == nil {
		return nil
	}
	capacity := int64(1)
	if r, err := uc.services.GetResource(ctx, *b.ResourceID); err == nil && r != nil && r.Capacity > 1 {
		capacity = int64(r.Capacity)
	}
	n, err := uc.bookings.CountInServiceByResource(ctx, *b.ResourceID, b.ID)
	if err != nil {
		return err
	}
	if n >= capacity {
		return ErrStaffBusy
	}
	return nil
}
