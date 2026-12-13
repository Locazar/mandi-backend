package interfaces

import (
	"context"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	svcbooking "github.com/rohit221990/mandi-backend/pkg/service/booking"
)

// ConfigScope identifies the levels to resolve config for. Empty fields are
// skipped (that level contributes no override).
type ConfigScope struct {
	CategoryID string
	ShopID     string
	ServiceID  string
	ResourceID string
}

// BookingConfigUseCase resolves effective config and persists overrides.
type BookingConfigUseCase interface {
	// Resolve returns the effective config for a scope (resource ?? service ??
	// shop ?? category ?? platform default), using a per-scope cache.
	Resolve(ctx context.Context, scope ConfigScope) (svcbooking.ResolvedConfig, error)
	// ResolveMany resolves several scopes with a single override fetch (no N+1),
	// keyed by scope. Honours and fills the same per-scope cache as Resolve.
	ResolveMany(ctx context.Context, scopes []ConfigScope) (map[ConfigScope]svcbooking.ResolvedConfig, error)
	// SetOverride validates and persists a set of overrides at one level,
	// invalidating the cache.
	SetOverride(ctx context.Context, level domain.ConfigLevel, refID string, values map[string]any, updatedBy string) error
	// SyncCatalog mirrors the Go catalog into booking_config_keys (admin portal).
	SyncCatalog(ctx context.Context) error
	// SellerEditableKeys returns the catalog entries a seller may edit.
	SellerEditableKeys() []svcbooking.ConfigKeyDef
}

// AvailabilitySlot is one offered slot (SLOT mode).
type AvailabilitySlot struct {
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	ResourceID string    `json:"resource_id"`
}

// CreateBookingInput is the data needed to create a booking.
type CreateBookingInput struct {
	ShopID        string
	ServiceIDs    []string
	ResourceID    string // empty = any
	Start         time.Time
	CustomerID    string
	CustomerName  string
	CustomerPhone string
	Source        domain.BookingSource
	Note          string
}

// BookingUseCase is the booking engine orchestration (Phase 1: SLOT + TOKEN).
type BookingUseCase interface {
	// AvailableSlots computes SLOT availability for a shop/service/date.
	AvailableSlots(ctx context.Context, shopID string, serviceIDs []string, resourceID string, date time.Time) ([]AvailabilitySlot, error)
	// CreateBooking creates a SLOT booking with double-booking protection.
	CreateBooking(ctx context.Context, in CreateBookingInput) (*domain.Booking, error)
	// CreateToken creates a TOKEN (queue) booking and returns number + ETA.
	CreateToken(ctx context.Context, shopID, serviceID, customerID, customerName, customerPhone string, source domain.BookingSource) (*domain.Booking, error)
	// GetByCode returns a booking for the public status page.
	GetByCode(ctx context.Context, code string) (*domain.Booking, error)
	// Transition applies a status change (start/done/no-show/cancel/checkin/...)
	// writing an audit event. Rejects invalid transitions. requireShopID, when
	// non-empty, enforces that the booking belongs to that shop (seller callers);
	// public by-code callers pass "".
	// Transition applies a status change. reason is a short audit-trail label
	// (e.g. the action name); note is an optional human-authored explanation —
	// used for cancellations, surfaced to the customer in-notification and on
	// the booking record (CancelReason), and to the seller as a self-ack.
	Transition(ctx context.Context, bookingID, requireShopID string, to domain.BookingStatus, actor domain.BookingEventActor, reason, note string) (*domain.Booking, error)
}

// EnableServiceInput toggles a sub-category into appointment scheduling.
type EnableServiceInput struct {
	ShopID          string
	SubCategoryID   string
	Name            string
	Mode            domain.BookingMode
	MenuDurationMin int
	PriceMinor      int64
	Location        domain.ServiceLocation
	Active          bool
}

// BookableSubCategory is one of a shop's sub-categories with its current
// appointment-scheduling state (the per-sub-category toggle row).
type BookableSubCategory struct {
	SubCategoryID  string                 `json:"sub_category_id"`
	Name           string                 `json:"name"`
	ImageURL       string                 `json:"image_url"`
	CategoryID     string                 `json:"category_id"`
	CategoryName   string                 `json:"category_name"`
	DepartmentID   string                 `json:"department_id"`
	DepartmentName string                 `json:"department_name"`
	Enabled        bool                   `json:"enabled"`
	Service        *domain.BookingService `json:"service,omitempty"`
}

// BookingAdminUseCase is the seller-side management surface.
type BookingAdminUseCase interface {
	ShopIDForAdmin(ctx context.Context, adminID string) (string, error)

	// ListBookableSubCategories returns the shop's sub-categories, each marked
	// with whether it is enabled for appointment scheduling.
	ListBookableSubCategories(ctx context.Context, shopID string) ([]BookableSubCategory, error)

	ListServices(ctx context.Context, shopID string, activeOnly bool) ([]domain.BookingService, error)
	// ListActiveServicesByShops returns active services across several shops
	// (used to mark bookable services on a customer home feed).
	ListActiveServicesByShops(ctx context.Context, shopIDs []string) ([]domain.BookingService, error)
	// EnableService creates or updates the booking_service row for a shop's
	// sub-category (the per-sub-category toggle).
	EnableService(ctx context.Context, in EnableServiceInput) (*domain.BookingService, error)

	ListResources(ctx context.Context, shopID string, activeOnly bool) ([]domain.BookingResource, error)
	UpsertResource(ctx context.Context, r *domain.BookingResource) error

	// UpsertAvailabilityRule validates, for a RESOURCE-scoped rule, that the
	// referenced resource belongs to shopID before writing (no cross-tenant).
	UpsertAvailabilityRule(ctx context.Context, shopID string, rule *domain.AvailabilityRule) error
	UpsertAvailabilityException(ctx context.Context, shopID string, exc *domain.AvailabilityException) error

	ListShopBookings(ctx context.Context, shopID string, from, to time.Time) ([]domain.Booking, error)
}
