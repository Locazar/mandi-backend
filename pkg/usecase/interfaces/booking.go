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

	// StartWalkIn records a walk-in customer whose service starts now. It holds
	// no slot (start_at/end_at stay empty), so it never moves or blocks booked
	// appointments; it shows in today's list via queue_date.
	StartWalkIn(ctx context.Context, in StartWalkInInput) (*domain.Booking, error)
	// AssignResource changes who is providing the service for an active
	// booking. Returns ErrSlotTaken if the new provider is booked at that time.
	AssignResource(ctx context.Context, shopID, bookingID, resourceID string) (*domain.Booking, error)

	// GetVisit returns the seller's visit record and the customer's feedback
	// (either may be nil) for a booking at shopID.
	GetVisit(ctx context.Context, shopID, bookingID string) (*VisitDetail, error)
	// SaveVisit stores the optional bill/payment/note for a completed booking.
	SaveVisit(ctx context.Context, shopID, bookingID string, in SaveVisitInput) (*domain.BookingVisit, error)

	// GetFeedbackPage returns what the public feedback page needs, by code.
	GetFeedbackPage(ctx context.Context, code string) (*FeedbackPage, error)
	// SubmitFeedback stores the customer's rating for a completed booking.
	SubmitFeedback(ctx context.Context, code string, in SubmitFeedbackInput) (*domain.BookingFeedback, error)
}

// StartWalkInInput is a walk-in whose service starts immediately.
type StartWalkInInput struct {
	ShopID     string
	ServiceIDs []string // optional
	ResourceID string   // optional; defaults to the only active provider
	Name       string   // optional; defaults to "Walk-in"
	Phone      string   // optional
}

// SaveVisitInput is the optional bill + notes recorded after a service.
type SaveVisitInput struct {
	Lines           []domain.VisitLine
	DiscountMinor   int64
	PaymentMethod   string // "", CASH, UPI, CARD
	PrivateNote     string
	RebookAfterDays int // 0 = no reminder
}

// VisitDetail is the seller's view of a finished booking.
type VisitDetail struct {
	Visit    *domain.BookingVisit    `json:"visit"`
	Feedback *domain.BookingFeedback `json:"feedback"`
}

// SubmitFeedbackInput is a customer's rating.
type SubmitFeedbackInput struct {
	Rating  int
	Tags    []string
	Comment string
}

// FeedbackPage is the customer-safe data for the public feedback page. It
// carries no phone numbers or private seller notes.
type FeedbackPage struct {
	Code         string     `json:"code"`
	Status       string     `json:"status"`
	Eligible     bool       `json:"eligible"`
	Submitted    bool       `json:"submitted"`
	ShopName     string     `json:"shop_name"`
	Services     string     `json:"services"`
	ProviderName string     `json:"provider_name"`
	CustomerName string     `json:"customer_name"`
	CompletedAt  *time.Time `json:"completed_at"`
	Rating       int        `json:"rating,omitempty"`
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
