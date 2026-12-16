package usecase

import (
	"context"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	"gorm.io/gorm"
)

// Default (empty) answers for the booking-rules repository calls, so the
// older fakes keep working. Tests that care override them on a wrapper type.

func (f *visitFakeBookings) GetBookingByIdempotencyKey(context.Context, string, string) (*domain.Booking, error) {
	return nil, gorm.ErrRecordNotFound
}
func (f *visitFakeBookings) IsCustomerBlocked(context.Context, string, string, string) (bool, error) {
	return false, nil
}
func (f *visitFakeBookings) CountCustomerNoShows(context.Context, string, string, time.Time) (int64, error) {
	return 0, nil
}
func (f *visitFakeBookings) CountCustomerActiveInRange(context.Context, string, string, string, time.Time, time.Time) (int64, error) {
	return 0, nil
}
func (f *visitFakeBookings) ListCustomerOverlapping(context.Context, string, string, time.Time, time.Time) ([]domain.Booking, error) {
	return nil, nil
}
func (f *visitFakeBookings) ListActiveByEquipment(context.Context, string, time.Time, time.Time) ([]domain.Booking, error) {
	return nil, nil
}
func (f *visitFakeBookings) CountActiveByResourceInRange(context.Context, []string, time.Time, time.Time) (map[string]int, error) {
	return map[string]int{}, nil
}

func (s visitFakeServices) GetProviderPrice(context.Context, string, string) (*domain.ProviderPrice, error) {
	return nil, nil
}
func (s visitFakeServices) ListServicesByShop(context.Context, string, bool) ([]domain.BookingService, error) {
	return nil, nil
}
