package usecase

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	svcbooking "github.com/rohit221990/mandi-backend/pkg/service/booking"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

var (
	// ErrCustomerBlocked is deliberately neutral: it never says the shop
	// blocked the customer or that strikes were the reason.
	ErrCustomerBlocked = errors.New("this booking can't be made right now")
	// ErrCustomerOverlap means the customer already holds a booking at this
	// time; they may continue by confirming.
	ErrCustomerOverlap = errors.New("you already have a booking at this time")
	// ErrStaleBooking means the booking changed after the caller read it.
	ErrStaleBooking = errors.New("this booking was just changed; reload and try again")
)

// SlotTakenError is ErrSlotTaken plus the next free times to offer instead.
type SlotTakenError struct {
	Alternatives []ucinterfaces.AvailabilitySlot
}

func (e *SlotTakenError) Error() string { return ErrSlotTaken.Error() }
func (e *SlotTakenError) Unwrap() error { return ErrSlotTaken }

// CustomerOverlapError is ErrCustomerOverlap plus the bookings in the way.
type CustomerOverlapError struct{ Existing []domain.Booking }

func (e *CustomerOverlapError) Error() string { return ErrCustomerOverlap.Error() }
func (e *CustomerOverlapError) Unwrap() error { return ErrCustomerOverlap }

type expectedVersionKey struct{}

// WithExpectedVersion makes Transition reject the change unless the booking is
// still at the version the caller read.
func WithExpectedVersion(ctx context.Context, v int) context.Context {
	return context.WithValue(ctx, expectedVersionKey{}, v)
}

func expectedVersion(ctx context.Context) (int, bool) {
	v, ok := ctx.Value(expectedVersionKey{}).(int)
	return v, ok
}

// equipmentType returns the shared-equipment type the services need ("" when
// none). One piece of equipment is reserved per booking.
func equipmentType(svcs []domain.BookingService) string {
	for _, s := range svcs {
		if t := strings.TrimSpace(s.RequiredResourceType); t != "" {
			return t
		}
	}
	return ""
}

// splitEquipment separates the providers from the shared equipment the
// services need. The equipment is looked up shop-wide, so choosing a named
// provider still reserves a chair. With no equipment type needed (or none of
// that type set up) every resource stays a provider and no chair is reserved.
func (uc *bookingUseCase) splitEquipment(ctx context.Context, shopID, eqType string, resources []domain.BookingResource) (providers, equipment []domain.BookingResource, err error) {
	if eqType == "" {
		return resources, nil, nil
	}
	all, err := uc.services.ListResourcesByShop(ctx, shopID, true)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range all {
		if string(r.Type) == eqType {
			equipment = append(equipment, r)
		}
	}
	if len(equipment) == 0 {
		return resources, nil, nil
	}
	for _, r := range resources {
		if string(r.Type) != eqType {
			providers = append(providers, r)
		}
	}
	return providers, equipment, nil
}

// shortestServiceDuration is the shortest bookable service at the shop plus
// the buffer: the smallest hole anyone could still book into.
func (uc *bookingUseCase) shortestServiceDuration(ctx context.Context, cfg svcbooking.ResolvedConfig, shopID string) (time.Duration, error) {
	if !cfg.Bool("slot.lowPriorityEnabled") {
		return 0, nil
	}
	all, err := uc.services.ListServicesByShop(ctx, shopID, true)
	if err != nil {
		return 0, err
	}
	shortest := 0
	for _, s := range all {
		if s.MenuDurationMin > 0 && (shortest == 0 || s.MenuDurationMin < shortest) {
			shortest = s.MenuDurationMin
		}
	}
	if shortest == 0 {
		return 0, nil
	}
	return time.Duration(shortest+cfg.Int("slot.bufferMin")) * time.Minute, nil
}

// equipmentBusy returns, per equipment, the intervals it is taken in [from, to).
func (uc *bookingUseCase) equipmentBusy(ctx context.Context, shopID string, equipment []domain.BookingResource, from, to time.Time) (map[string][]svcbooking.Interval, error) {
	out := make(map[string][]svcbooking.Interval, len(equipment))
	for _, e := range equipment {
		active, err := uc.bookings.ListActiveByEquipment(ctx, e.ID, from, to)
		if err != nil {
			return nil, err
		}
		for _, b := range active {
			if b.StartAt != nil && b.EndAt != nil {
				out[e.ID] = append(out[e.ID], svcbooking.Interval{Start: *b.StartAt, End: *b.EndAt})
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

func overlaps(ivs []svcbooking.Interval, start, end time.Time) bool {
	for _, iv := range ivs {
		if iv.Start.Before(end) && iv.End.After(start) {
			return true
		}
	}
	return false
}

// freeEquipment lists the equipment free for [start, end), in a stable order.
func freeEquipment(equipment []domain.BookingResource, busy map[string][]svcbooking.Interval, start, end time.Time) []domain.BookingResource {
	var out []domain.BookingResource
	for _, e := range equipment {
		if !overlaps(busy[e.ID], start, end) {
			out = append(out, e)
		}
	}
	return out
}

// byFewestBookings orders providers so the one with the fewest bookings that
// day comes first; ties keep the input order, so the choice is stable.
func (uc *bookingUseCase) byFewestBookings(ctx context.Context, providers []domain.BookingResource, from, to time.Time) ([]domain.BookingResource, error) {
	if len(providers) < 2 {
		return providers, nil
	}
	ids := make([]string, len(providers))
	for i, p := range providers {
		ids[i] = p.ID
	}
	load, err := uc.bookings.CountActiveByResourceInRange(ctx, ids, from, to)
	if err != nil {
		return nil, err
	}
	out := append([]domain.BookingResource(nil), providers...)
	sort.SliceStable(out, func(i, j int) bool { return load[out[i].ID] < load[out[j].ID] })
	return out, nil
}

// servicesFor applies a provider's own price and duration for each service.
func (uc *bookingUseCase) servicesFor(ctx context.Context, resourceID string, svcs []domain.BookingService) ([]domain.BookingService, error) {
	out := make([]domain.BookingService, len(svcs))
	copy(out, svcs)
	for i := range out {
		p, err := uc.services.GetProviderPrice(ctx, resourceID, out[i].ID)
		if err != nil {
			return nil, err
		}
		if p == nil {
			continue
		}
		out[i].PriceDisplayAmountMinor = p.PriceAmountMinor
		if p.DurationMin != nil && *p.DurationMin > 0 {
			out[i].MenuDurationMin = *p.DurationMin
		}
	}
	return out, nil
}

// alternativesAfter returns up to n free times on the same day, one per start
// time, at or after the requested start (falling back to the earliest ones).
func (uc *bookingUseCase) alternativesAfter(ctx context.Context, shopID string, serviceIDs []string, resourceID string, start time.Time, n int) []ucinterfaces.AvailabilitySlot {
	if n <= 0 {
		return nil
	}
	// Always fresh: this runs right after a conflict, when the cached list is
	// exactly what is out of date.
	slots, err := uc.availableSlots(ctx, shopID, serviceIDs, resourceID, start)
	if err != nil || len(slots) == 0 {
		return nil
	}
	var out, earlier []ucinterfaces.AvailabilitySlot
	seen := map[int64]bool{}
	for _, s := range slots {
		if seen[s.Start.Unix()] {
			continue
		}
		seen[s.Start.Unix()] = true
		if s.Start.After(start) {
			out = append(out, s)
		} else if !s.Start.Equal(start) {
			earlier = append(earlier, s)
		}
	}
	out = append(out, earlier...)
	if len(out) > n {
		out = out[:n]
	}
	return out
}
