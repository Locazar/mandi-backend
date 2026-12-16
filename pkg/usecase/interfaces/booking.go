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
	// LowPriority marks a start that would leave an unbookable gap; such
	// slots are only returned when few normal slots remain.
	LowPriority bool `json:"low_priority,omitempty"`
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
	// IdempotencyKey makes a retried request return the original booking.
	IdempotencyKey string
	// ConfirmOverlap is the customer's yes to booking a time that overlaps
	// another booking of theirs.
	ConfirmOverlap bool
}

// BookingSweepResult is what one expiry sweep did.
type BookingSweepResult struct {
	Expired         int `json:"expired"`
	ProposalsLapsed int `json:"proposals_lapsed"`
	Skipped         int `json:"skipped"`
	Errors          int `json:"errors"`
}

// ArrivalSweepResult is what one arrival sweep did.
type ArrivalSweepResult struct {
	Prompts        int `json:"no_show_prompts"`
	AutoNoShows    int `json:"auto_no_shows"`
	EndPrompts     int `json:"end_prompts"`
	AutoCompleted  int `json:"auto_completed"`
	OverrunNotices int `json:"overrun_notices"`
	Skipped        int `json:"skipped"`
	Errors         int `json:"errors"`
}

// LateOptions describes the choices for a customer who arrived late.
type LateOptions struct {
	LateMinutes      int        `json:"late_minutes"`
	GraceMin         int        `json:"grace_min"`
	NeedsDecision    bool       `json:"needs_decision"`
	Default          string     `json:"default"`           // the shop's setting: ASK, SHORTEN or FULL
	ShortenedMinutes int        `json:"shortened_minutes"` // minutes left if shortened to fit the slot
	NextSlotFree     bool       `json:"next_slot_free"`    // serving in full would not clash with the next booking
	ServeInFullEnd   *time.Time `json:"serve_in_full_end"`
	NextFreeStart    *time.Time `json:"next_free_start"` // earliest time today the booking could move to
}

// ResponseScore is how reliably a shop answers booking requests.
type ResponseScore struct {
	Answered int64 `json:"answered"`
	Expired  int64 `json:"expired"`
	Score    int   `json:"score"`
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

	// RescheduleByCode moves the customer's own booking to a new time (limited
	// count, only outside the free-change window).
	RescheduleByCode(ctx context.Context, code string, newStart time.Time) (*domain.Booking, error)
	// ProposeTime lets the owner offer another time; the customer answers with
	// AcceptProposal / DeclineProposal.
	ProposeTime(ctx context.Context, bookingID, shopID string, newStart time.Time) (*domain.Booking, error)
	AcceptProposal(ctx context.Context, code string) (*domain.Booking, error)
	DeclineProposal(ctx context.Context, code string) (*domain.Booking, error)
	// ExpireRequests is the periodic job: lapse unanswered requests and
	// unanswered proposals. Idempotent.
	ExpireRequests(ctx context.Context) (BookingSweepResult, error)
	ResponseScore(ctx context.Context, shopID string) (*ResponseScore, error)

	// Arrival handling.
	LateOptions(ctx context.Context, bookingID, shopID string) (*LateOptions, error)
	ApplyLateAction(ctx context.Context, bookingID, shopID, action string) (*domain.Booking, error)
	UndoNoShow(ctx context.Context, bookingID, shopID string) (*domain.Booking, error)
	WaitMore(ctx context.Context, bookingID, shopID string) (*domain.Booking, error)
	ReportRunningLate(ctx context.Context, code string, minutes int) (*domain.Booking, error)
	DecideRunningLate(ctx context.Context, bookingID, shopID, decision string) (*domain.Booking, error)
	// SweepArrivals is the periodic arrival job (see the booking ticker).
	SweepArrivals(ctx context.Context) (ArrivalSweepResult, error)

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

	// CreateBlock takes [Start, End) off the calendar so nothing can be booked
	// in it. It is refused (ErrBlockHasBookings) while live bookings overlap.
	CreateBlock(ctx context.Context, shopID string, in CreateBlockInput) (*domain.BookingBlock, error)
	// DeleteBlock removes a block of this shop (gorm.ErrRecordNotFound if none).
	DeleteBlock(ctx context.Context, shopID, blockID string) error
	// ListBlocks returns the shop's blocks overlapping [from, to).
	ListBlocks(ctx context.Context, shopID string, from, to time.Time) ([]domain.BookingBlock, error)

	// CustomerHistory returns how often this booking's customer has visited the
	// shop, since when, and their latest completed visits.
	CustomerHistory(ctx context.Context, shopID, bookingID string) (*CustomerHistory, error)

	// GetFeedbackPage returns what the public feedback page needs, by code.
	GetFeedbackPage(ctx context.Context, code string) (*FeedbackPage, error)
	// SubmitFeedback stores the customer's rating for a completed booking.
	SubmitFeedback(ctx context.Context, code string, in SubmitFeedbackInput) (*domain.BookingFeedback, error)
}

// CreateBlockInput is a range of time to block off.
type CreateBlockInput struct {
	Start      time.Time
	End        time.Time
	Reason     string // optional, up to 200 characters
	ResourceID string // optional; empty blocks the whole shop
}

// StartWalkInInput is a walk-in whose service starts immediately.
type StartWalkInInput struct {
	ShopID     string
	ServiceIDs []string // optional
	ResourceID string   // optional; defaults to the only active provider
	Name       string   // optional; defaults to "Walk-in"
	Phone      string   // optional
	// Queue adds the walk-in to today's waiting list (checked in, not started)
	// instead of starting their service right away.
	Queue bool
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

// CustomerHistory is the seller's view of a customer's past with the shop.
type CustomerHistory struct {
	// VisitNumber is this booking's place among the customer's completed
	// visits: 1 for a first visit, 4 for "4th visit".
	VisitNumber   int         `json:"visit_number"`
	CustomerSince *time.Time  `json:"customer_since"`
	PastVisits    []PastVisit `json:"past_visits"`
}

// PastVisit is one earlier completed visit.
type PastVisit struct {
	BookingID   string    `json:"booking_id"`
	ServiceName string    `json:"service_name"`
	At          time.Time `json:"at"`
	PriceMinor  int64     `json:"price_minor"`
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
	// SlotStepMin is the gap between start times customers can pick. Nil
	// leaves an existing service's value untouched (older seller apps don't
	// send it); 0 clears it back to the default.
	SlotStepMin *int
	// AppointmentType assigns the service to one of the shop's appointment
	// types. Nil leaves an existing service's type untouched.
	AppointmentType *string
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
