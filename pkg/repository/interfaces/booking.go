package interfaces

import (
	"context"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
)

// ConfigOverrideRef identifies one override row by (level, refID).
type ConfigOverrideRef struct {
	Level domain.ConfigLevel
	RefID string // "" for PLATFORM
}

// BookingConfigRepository persists the per-level config overrides and mirrors
// the Go catalog into booking_config_keys for the admin portal.
type BookingConfigRepository interface {
	// GetOverrides fetches the override rows for the given (level, refID) refs
	// that exist. Missing refs are simply absent from the result.
	GetOverrides(ctx context.Context, refs []ConfigOverrideRef) ([]domain.BookingConfigOverride, error)
	// UpsertOverride writes (merges-replaces) the values JSON for one level/ref.
	UpsertOverride(ctx context.Context, ovr domain.BookingConfigOverride) error
	// UpsertConfigKeys mirrors catalog entries into booking_config_keys.
	UpsertConfigKeys(ctx context.Context, keys []domain.BookingConfigKey) error
}

// BookingServiceRepository manages bookable services, resources and availability.
type BookingServiceRepository interface {
	// Services
	CreateService(ctx context.Context, s *domain.BookingService) error
	UpdateService(ctx context.Context, s *domain.BookingService) error
	GetService(ctx context.Context, id string) (*domain.BookingService, error)
	ListServicesByShop(ctx context.Context, shopID string, activeOnly bool) ([]domain.BookingService, error)
	ListActiveServicesByShops(ctx context.Context, shopIDs []string) ([]domain.BookingService, error)
	GetServiceByShopSubCategory(ctx context.Context, shopID, subCategoryID string) (*domain.BookingService, error)

	// Resources
	CreateResource(ctx context.Context, r *domain.BookingResource) error
	GetResource(ctx context.Context, id string) (*domain.BookingResource, error)
	// GetShopHours returns the shop's open/close window from shop_times.
	GetShopHours(ctx context.Context, shopID string) (open, close string, found bool, err error)
	// GetShopName returns the shop's display name ("" if unknown) — used in
	// customer booking notifications.
	GetShopName(ctx context.Context, shopID string) (string, error)
	UpdateResource(ctx context.Context, r *domain.BookingResource) error
	ListResourcesByShop(ctx context.Context, shopID string, activeOnly bool) ([]domain.BookingResource, error)

	// Availability
	ListAvailabilityRules(ctx context.Context, scope, refID string) ([]domain.AvailabilityRule, error)
	ListAvailabilityExceptions(ctx context.Context, scope, refID string, date time.Time) ([]domain.AvailabilityException, error)
	UpsertAvailabilityRule(ctx context.Context, rule *domain.AvailabilityRule) error
	UpsertAvailabilityException(ctx context.Context, exc *domain.AvailabilityException) error

	// Duration stats
	GetDurationStat(ctx context.Context, resourceID, serviceID string) (*domain.DurationStat, error)
	UpsertDurationStat(ctx context.Context, stat *domain.DurationStat) error

	// GetShopIDByAdminID resolves the seller's (admin's) shop id. Returns
	// gorm.ErrRecordNotFound-wrapped empty string if the admin has no shop.
	GetShopIDByAdminID(ctx context.Context, adminID string) (string, error)

	// GetCategoryIDBySubCategory resolves a sub-category's parent category id,
	// used to apply the CATEGORY config-override layer. Returns "" if unknown.
	GetCategoryIDBySubCategory(ctx context.Context, subCategoryID string) (string, error)

	// ListShopSubCategories returns the distinct sub-categories a shop carries
	// (from shop_departments) — the candidate list for the per-sub-category
	// appointment toggle.
	ListShopSubCategories(ctx context.Context, shopID string) ([]domain.SubCategoryLite, error)
}

// ErrBookingOverlap is returned by CreateBooking when the double-booking
// exclusion constraint rejects an overlapping active booking on a resource.
type ErrBookingOverlap struct{ Err error }

func (e ErrBookingOverlap) Error() string { return "booking slot already taken" }
func (e ErrBookingOverlap) Unwrap() error { return e.Err }

// ErrBookingDuplicate is returned by CreateBooking when a unique constraint
// rejects the row — either the public code (uidx_bookings_code) or the queue
// token (uidx_bookings_queue). Callers retry with a fresh code / token number.
type ErrBookingDuplicate struct{ Err error }

func (e ErrBookingDuplicate) Error() string { return "duplicate booking key" }
func (e ErrBookingDuplicate) Unwrap() error { return e.Err }

// BookingRepository manages booking records, their audit events and queue state.
type BookingRepository interface {
	// CreateBooking inserts a booking. If the resource/time overlaps an existing
	// active booking it returns ErrBookingOverlap.
	CreateBooking(ctx context.Context, b *domain.Booking) error
	GetBookingByID(ctx context.Context, id string) (*domain.Booking, error)
	GetBookingByCode(ctx context.Context, code string) (*domain.Booking, error)
	ListBookingsByShopDate(ctx context.Context, shopID string, from, to time.Time) ([]domain.Booking, error)
	ListActiveByResource(ctx context.Context, resourceID string, from, to time.Time) ([]domain.Booking, error)
	// UpdateBookingStatus transitions status and sets the matching timestamp
	// column(s); it writes an audit event in the same transaction.
	UpdateBookingStatus(ctx context.Context, b *domain.Booking, event *domain.BookingEvent) error
	CountActiveForCustomer(ctx context.Context, shopID, customerID string) (int64, error)
	NextTokenNumber(ctx context.Context, shopID string, queueDate time.Time) (int, error)
	CodeExists(ctx context.Context, code string) (bool, error)

	// Events
	AppendEvent(ctx context.Context, e *domain.BookingEvent) error
	ListEvents(ctx context.Context, bookingID string) ([]domain.BookingEvent, error)

	// UpdateBookingResource reassigns the provider (resource) of a booking and
	// writes an audit event; returns ErrBookingOverlap on a time conflict.
	UpdateBookingResource(ctx context.Context, bookingID, resourceID string, event *domain.BookingEvent) error

	// Visit summary + customer feedback (one row each per booking). The Get
	// methods return (nil, nil) when no row exists.
	GetVisit(ctx context.Context, bookingID string) (*domain.BookingVisit, error)
	UpsertVisit(ctx context.Context, v *domain.BookingVisit) error
	GetFeedback(ctx context.Context, bookingID string) (*domain.BookingFeedback, error)
	// CreateFeedback returns ErrBookingDuplicate if feedback already exists.
	CreateFeedback(ctx context.Context, f *domain.BookingFeedback) error
}
