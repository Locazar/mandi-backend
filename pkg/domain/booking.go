package domain

import (
	"encoding/json"
	"time"

	"github.com/lib/pq"
)

// Booking & appointment system domain models. Additive and isolated — see
// BOOKING_PLAN.md. All times are UTC; string PKs are "<prefix>_<cuid2>".

// ── Enums ───────────────────────────────────────────────────────────────────

// BookingMode is the capacity/scheduling style of a service.
type BookingMode string

const (
	BookingModeSlot       BookingMode = "SLOT"
	BookingModeToken      BookingMode = "TOKEN"
	BookingModeWindow     BookingMode = "WINDOW"
	BookingModeTurnaround BookingMode = "TURNAROUND"
	BookingModeRental     BookingMode = "RENTAL"
	BookingModePickup     BookingMode = "PICKUP"
)

func (m BookingMode) Valid() bool {
	switch m {
	case BookingModeSlot, BookingModeToken, BookingModeWindow,
		BookingModeTurnaround, BookingModeRental, BookingModePickup:
		return true
	}
	return false
}

// BookingStatus is the lifecycle state of a booking.
type BookingStatus string

const (
	BookingRequested           BookingStatus = "REQUESTED"
	BookingConfirmed           BookingStatus = "CONFIRMED"
	BookingCheckedIn           BookingStatus = "CHECKED_IN"
	BookingInService           BookingStatus = "IN_SERVICE"
	BookingCompleted           BookingStatus = "COMPLETED"
	BookingCancelledByCustomer BookingStatus = "CANCELLED_BY_CUSTOMER"
	BookingCancelledBySeller   BookingStatus = "CANCELLED_BY_SELLER"
	BookingNoShow              BookingStatus = "NO_SHOW"
	BookingAutoReleased        BookingStatus = "AUTO_RELEASED"
	BookingDeclined            BookingStatus = "DECLINED"
	// Statuses added for the booking-rules engine. Wire names of the older
	// statuses are unchanged: REQUESTED is the doc's PENDING and
	// CANCELLED_BY_SELLER is its CANCELLED_BY_BUSINESS.
	BookingExpired       BookingStatus = "EXPIRED"        // no owner reply within the reply window
	BookingWaiting       BookingStatus = "WAITING"        // walk-in in the queue
	BookingIncomplete    BookingStatus = "INCOMPLETE"     // service stopped midway
	BookingCancelledLate BookingStatus = "CANCELLED_LATE" // customer cancelled inside the free-cancellation window
)

// IsActive reports whether a status occupies the resource/time slot (i.e. counts
// toward the double-booking exclusion constraint).
func (s BookingStatus) IsActive() bool {
	switch s {
	case BookingRequested, BookingConfirmed, BookingCheckedIn, BookingInService:
		return true
	}
	return false
}

// IsTerminal reports whether a booking has reached a final state.
func (s BookingStatus) IsTerminal() bool {
	switch s {
	case BookingCompleted, BookingCancelledByCustomer, BookingCancelledBySeller,
		BookingNoShow, BookingAutoReleased, BookingDeclined:
		return true
	}
	return false
}

// BookingSource is where a booking originated.
type BookingSource string

const (
	BookingSourceApp    BookingSource = "APP"
	BookingSourceWeb    BookingSource = "WEB"
	BookingSourceWalkIn BookingSource = "WALK_IN"
	BookingSourcePhone  BookingSource = "PHONE"
	BookingSourceSeller BookingSource = "SELLER"
)

func (s BookingSource) Valid() bool {
	switch s {
	case BookingSourceApp, BookingSourceWeb, BookingSourceWalkIn,
		BookingSourcePhone, BookingSourceSeller:
		return true
	}
	return false
}

// ResourceType is the kind of bookable resource.
type ResourceType string

const (
	ResourceStaff      ResourceType = "STAFF"
	ResourceChair      ResourceType = "CHAIR"
	ResourceRoom       ResourceType = "ROOM"
	ResourceTechnician ResourceType = "TECHNICIAN"
	ResourceCourt      ResourceType = "COURT"
	ResourceHall       ResourceType = "HALL"
	ResourceVehicle    ResourceType = "VEHICLE"
)

// ServiceLocation is where a service is delivered.
type ServiceLocation string

const (
	LocationInShop ServiceLocation = "IN_SHOP"
	LocationAtHome ServiceLocation = "AT_HOME"
)

// ConfigLevel is a config-override scope level.
type ConfigLevel string

const (
	ConfigLevelPlatform ConfigLevel = "PLATFORM"
	ConfigLevelCategory ConfigLevel = "CATEGORY"
	ConfigLevelShop     ConfigLevel = "SHOP"
	ConfigLevelService  ConfigLevel = "SERVICE"
	ConfigLevelResource ConfigLevel = "RESOURCE"
)

// BookingEventActor identifies who caused an audit event.
type BookingEventActor string

const (
	ActorCustomer BookingEventActor = "CUSTOMER"
	ActorSeller   BookingEventActor = "SELLER"
	ActorSystem   BookingEventActor = "SYSTEM"
)

// ── Config ──────────────────────────────────────────────────────────────────

// BookingConfigKey mirrors one entry of the Go config catalog into the DB for
// the admin portal (Phase 6). The catalog in pkg/service/booking is the source
// of truth; this table is a mirror.
type BookingConfigKey struct {
	Key            string          `json:"key" gorm:"primaryKey;column:key"`
	Type           string          `json:"type" gorm:"column:type"`
	DefaultValue   json.RawMessage `json:"default_value" gorm:"column:default_value;type:jsonb"`
	MinValue       *float64        `json:"min_value" gorm:"column:min_value"`
	MaxValue       *float64        `json:"max_value" gorm:"column:max_value"`
	EnumValues     json.RawMessage `json:"enum_values" gorm:"column:enum_values;type:jsonb"`
	LevelsAllowed  pq.StringArray  `json:"levels_allowed" gorm:"column:levels_allowed;type:text[]"`
	SellerEditable bool            `json:"seller_editable" gorm:"column:seller_editable"`
	Description    string          `json:"description" gorm:"column:description"`
	CreatedAt      time.Time       `json:"created_at" gorm:"column:created_at;autoCreateTime"`
	UpdatedAt      time.Time       `json:"updated_at" gorm:"column:updated_at;autoUpdateTime"`
}

func (BookingConfigKey) TableName() string { return "booking_config_keys" }

// BookingConfigOverride is a sparse set of key→value overrides at one level.
type BookingConfigOverride struct {
	ID        string          `json:"id" gorm:"primaryKey;type:varchar(32)"`
	Level     ConfigLevel     `json:"level" gorm:"column:level"`
	RefID     *string         `json:"ref_id" gorm:"column:ref_id;type:varchar(32)"`
	Values    json.RawMessage `json:"values" gorm:"column:values;type:jsonb;default:'{}'"`
	UpdatedBy string          `json:"updated_by" gorm:"column:updated_by;type:varchar(32)"`
	CreatedAt time.Time       `json:"created_at" gorm:"column:created_at;autoCreateTime"`
	UpdatedAt time.Time       `json:"updated_at" gorm:"column:updated_at;autoUpdateTime"`
}

func (BookingConfigOverride) TableName() string { return "booking_config_overrides" }

// ── Services & resources ────────────────────────────────────────────────────

// BookingService binds a shop's sub-category to appointment scheduling.
type BookingService struct {
	ID                      string          `json:"id" gorm:"primaryKey;type:varchar(32)"`
	ShopID                  string          `json:"shop_id" gorm:"column:shop_id;type:varchar(32);index"`
	SubCategoryID           string          `json:"sub_category_id" gorm:"column:sub_category_id;type:varchar(32)"`
	Name                    string          `json:"name" gorm:"column:name"`
	Mode                    BookingMode     `json:"mode" gorm:"column:mode"`
	MenuDurationMin         int             `json:"menu_duration_min" gorm:"column:menu_duration_min"`
	PriceDisplayAmountMinor int64           `json:"price_display_amount_minor" gorm:"column:price_display_amount_minor"`
	PriceDisplayCurrency    string          `json:"price_display_currency" gorm:"column:price_display_currency"`
	RequiredResourceType    string          `json:"required_resource_type" gorm:"column:required_resource_type"`
	Location                ServiceLocation `json:"location" gorm:"column:location"`
	Active                  bool            `json:"active" gorm:"column:active"`
	SortOrder               int             `json:"sort_order" gorm:"column:sort_order"`
	// SlotStepMin is the gap between this service's bookable start times, set
	// by the seller when adding the service. 0 means "not set": the default
	// slot.stepMin applies.
	SlotStepMin int `json:"slot_step_min" gorm:"column:slot_step_min"`
	// AppointmentType is the kind of appointment (Salon, Restaurant, …) this
	// service belongs to, one of the shop's types. Empty = not assigned.
	AppointmentType string    `json:"appointment_type" gorm:"column:appointment_type"`
	CreatedAt       time.Time `json:"created_at" gorm:"column:created_at;autoCreateTime"`
	UpdatedAt       time.Time `json:"updated_at" gorm:"column:updated_at;autoUpdateTime"`
}

func (BookingService) TableName() string { return "booking_services" }

// BookingResource is a bookable unit (staff, chair, room, …).
type BookingResource struct {
	ID         string         `json:"id" gorm:"primaryKey;type:varchar(32)"`
	ShopID     string         `json:"shop_id" gorm:"column:shop_id;type:varchar(32);index"`
	Type       ResourceType   `json:"type" gorm:"column:type"`
	Name       string         `json:"name" gorm:"column:name"`
	ServiceIDs pq.StringArray `json:"service_ids" gorm:"column:service_ids;type:varchar(32)[]"`
	Capacity   int            `json:"capacity" gorm:"column:capacity"`
	Active     bool           `json:"active" gorm:"column:active"`
	CreatedAt  time.Time      `json:"created_at" gorm:"column:created_at;autoCreateTime"`
	UpdatedAt  time.Time      `json:"updated_at" gorm:"column:updated_at;autoUpdateTime"`
}

func (BookingResource) TableName() string { return "booking_resources" }

// AvailabilityRule is a weekly working-hours rule for a shop or resource.
type AvailabilityRule struct {
	ID        string          `json:"id" gorm:"primaryKey;type:varchar(32)"`
	Scope     string          `json:"scope" gorm:"column:scope"` // SHOP | RESOURCE
	RefID     string          `json:"ref_id" gorm:"column:ref_id;type:varchar(32)"`
	Weekday   int             `json:"weekday" gorm:"column:weekday"`
	OpenTime  string          `json:"open_time" gorm:"column:open_time"`
	CloseTime string          `json:"close_time" gorm:"column:close_time"`
	Breaks    json.RawMessage `json:"breaks" gorm:"column:breaks;type:jsonb;default:'[]'"`
	CreatedAt time.Time       `json:"created_at" gorm:"column:created_at;autoCreateTime"`
	UpdatedAt time.Time       `json:"updated_at" gorm:"column:updated_at;autoUpdateTime"`
}

func (AvailabilityRule) TableName() string { return "booking_availability_rules" }

// AvailabilityException is a holiday or custom-hours override for one date.
type AvailabilityException struct {
	ID        string    `json:"id" gorm:"primaryKey;type:varchar(32)"`
	Scope     string    `json:"scope" gorm:"column:scope"`
	RefID     string    `json:"ref_id" gorm:"column:ref_id;type:varchar(32)"`
	Date      time.Time `json:"date" gorm:"column:date;type:date"`
	Type      string    `json:"type" gorm:"column:type"` // CLOSED | CUSTOM_HOURS
	OpenTime  string    `json:"open_time" gorm:"column:open_time"`
	CloseTime string    `json:"close_time" gorm:"column:close_time"`
	Reason    string    `json:"reason" gorm:"column:reason"`
	CreatedAt time.Time `json:"created_at" gorm:"column:created_at;autoCreateTime"`
	UpdatedAt time.Time `json:"updated_at" gorm:"column:updated_at;autoUpdateTime"`
}

func (AvailabilityException) TableName() string { return "booking_availability_exceptions" }

// DurationStat holds learned service time for a (resource, service) pair.
type DurationStat struct {
	ResourceID string        `json:"resource_id" gorm:"primaryKey;column:resource_id;type:varchar(32)"`
	ServiceID  string        `json:"service_id" gorm:"primaryKey;column:service_id;type:varchar(32)"`
	Samples    pq.Int64Array `json:"samples" gorm:"column:samples;type:int[]"`
	P50        int           `json:"p50" gorm:"column:p50"`
	P80        int           `json:"p80" gorm:"column:p80"`
	UpdatedAt  time.Time     `json:"updated_at" gorm:"column:updated_at;autoUpdateTime"`
}

func (DurationStat) TableName() string { return "booking_duration_stats" }

// ── Booking record ──────────────────────────────────────────────────────────

// Booking is a single appointment/queue entry.
type Booking struct {
	ID                      string         `json:"id" gorm:"primaryKey;type:varchar(32)"`
	Code                    string         `json:"code" gorm:"column:code;uniqueIndex"`
	ShopID                  string         `json:"shop_id" gorm:"column:shop_id;type:varchar(32);index"`
	ServiceIDs              pq.StringArray `json:"service_ids" gorm:"column:service_ids;type:varchar(32)[]"`
	ResourceID              *string        `json:"resource_id" gorm:"column:resource_id;type:varchar(32)"`
	AnyResource             bool           `json:"any_resource" gorm:"column:any_resource"`
	Mode                    BookingMode    `json:"mode" gorm:"column:mode"`
	CustomerID              *string        `json:"customer_id" gorm:"column:customer_id;type:varchar(32)"`
	CustomerName            string         `json:"customer_name" gorm:"column:customer_name"`
	CustomerPhone           string         `json:"customer_phone" gorm:"column:customer_phone"`
	Source                  BookingSource  `json:"source" gorm:"column:source"`
	Status                  BookingStatus  `json:"status" gorm:"column:status"`
	StartAt                 *time.Time     `json:"start_at" gorm:"column:start_at"`
	EndAt                   *time.Time     `json:"end_at" gorm:"column:end_at"`
	ReadyBy                 *time.Time     `json:"ready_by" gorm:"column:ready_by"`
	TokenNumber             *int           `json:"token_number" gorm:"column:token_number"`
	QueueDate               *time.Time     `json:"queue_date" gorm:"column:queue_date;type:date"`
	Address                 string         `json:"address" gorm:"column:address"`
	GeoLat                  *float64       `json:"geo_lat" gorm:"column:geo_lat"`
	GeoLng                  *float64       `json:"geo_lng" gorm:"column:geo_lng"`
	PlannedDurationMin      int            `json:"planned_duration_min" gorm:"column:planned_duration_min"`
	PredictedStart          *time.Time     `json:"predicted_start" gorm:"column:predicted_start"`
	DelayMin                *int           `json:"delay_min" gorm:"column:delay_min"`
	LastNotifiedDelayMin    *int           `json:"last_notified_delay_min" gorm:"column:last_notified_delay_min"`
	ConfirmedAt             *time.Time     `json:"confirmed_at" gorm:"column:confirmed_at"`
	CheckInAt               *time.Time     `json:"check_in_at" gorm:"column:check_in_at"`
	ActualStart             *time.Time     `json:"actual_start" gorm:"column:actual_start"`
	ActualEnd               *time.Time     `json:"actual_end" gorm:"column:actual_end"`
	AutoReleasedAt          *time.Time     `json:"auto_released_at" gorm:"column:auto_released_at"`
	PriceDisplayAmountMinor int64          `json:"price_display_amount_minor" gorm:"column:price_display_amount_minor"`
	PriceDisplayCurrency    string         `json:"price_display_currency" gorm:"column:price_display_currency"`
	Note                    string         `json:"note" gorm:"column:note"`
	// CancelReason is set only on a cancel/decline transition — the seller's
	// (or customer's) stated reason. Kept separate from Note (the customer's
	// own note at booking time) so neither overwrites the other.
	CancelReason *string `json:"cancel_reason" gorm:"column:cancel_reason"`
	// Version is bumped on every status write. Updates carry the version they
	// read, so a stale writer is rejected instead of overwriting a newer change.
	Version int `json:"version" gorm:"column:version"`
	// IdempotencyKey de-duplicates retried create requests (unique per shop).
	IdempotencyKey *string `json:"-" gorm:"column:idempotency_key"`
	// EquipmentID is the shared chair/machine reserved alongside the provider.
	EquipmentID *string `json:"equipment_id" gorm:"column:equipment_id;type:varchar(32)"`
	// ExpiresAt is when an unanswered request lapses (request mode).
	ExpiresAt           *time.Time `json:"expires_at" gorm:"column:expires_at"`
	ConfirmedByCustomer bool       `json:"confirmed_by_customer" gorm:"column:confirmed_by_customer"`
	AtRisk              bool       `json:"at_risk" gorm:"column:at_risk"`
	LateMinutes         int        `json:"late_minutes" gorm:"column:late_minutes"`
	RescheduleCount     int        `json:"reschedule_count" gorm:"column:reschedule_count"`
	// Arrival handling (see migration 000070).
	RunningLateMin  *int       `json:"running_late_min" gorm:"column:running_late_min"`
	RunningLateAt   *time.Time `json:"running_late_at" gorm:"column:running_late_at"`
	LateDecision    *string    `json:"late_decision" gorm:"column:late_decision"`
	NoShowAt        *time.Time `json:"no_show_at" gorm:"column:no_show_at"`
	ArrivalPromptAt *time.Time `json:"-" gorm:"column:arrival_prompt_at"`
	WaitUntil       *time.Time `json:"-" gorm:"column:wait_until"`
	EndPromptAt     *time.Time `json:"-" gorm:"column:end_prompt_at"`
	// An owner-proposed new time waits here until the customer answers.
	ProposedStartAt   *time.Time `json:"proposed_start_at" gorm:"column:proposed_start_at"`
	ProposedEndAt     *time.Time `json:"proposed_end_at" gorm:"column:proposed_end_at"`
	ProposalExpiresAt *time.Time `json:"proposal_expires_at" gorm:"column:proposal_expires_at"`
	CreatedAt         time.Time  `json:"created_at" gorm:"column:created_at;autoCreateTime"`
	UpdatedAt         time.Time  `json:"updated_at" gorm:"column:updated_at;autoUpdateTime"`
}

func (Booking) TableName() string { return "bookings" }

// BookingEvent is an append-only audit record for a booking.
type BookingEvent struct {
	ID        string            `json:"id" gorm:"primaryKey;type:varchar(32)"`
	BookingID string            `json:"booking_id" gorm:"column:booking_id;type:varchar(32);index"`
	Type      string            `json:"type" gorm:"column:type"`
	Actor     BookingEventActor `json:"actor" gorm:"column:actor"`
	Payload   json.RawMessage   `json:"payload" gorm:"column:payload;type:jsonb;default:'{}'"`
	At        time.Time         `json:"at" gorm:"column:at;autoCreateTime"`
}

func (BookingEvent) TableName() string { return "booking_events" }

// Waitlist is a waitlist entry for a shop/service/date.
type Waitlist struct {
	ID               string     `json:"id" gorm:"primaryKey;type:varchar(32)"`
	ShopID           string     `json:"shop_id" gorm:"column:shop_id;type:varchar(32)"`
	ServiceID        string     `json:"service_id" gorm:"column:service_id;type:varchar(32)"`
	ResourceID       *string    `json:"resource_id" gorm:"column:resource_id;type:varchar(32)"`
	Date             time.Time  `json:"date" gorm:"column:date;type:date"`
	CustomerID       *string    `json:"customer_id" gorm:"column:customer_id;type:varchar(32)"`
	CustomerPhone    string     `json:"customer_phone" gorm:"column:customer_phone"`
	OfferedBookingID *string    `json:"offered_booking_id" gorm:"column:offered_booking_id;type:varchar(32)"`
	OfferExpiresAt   *time.Time `json:"offer_expires_at" gorm:"column:offer_expires_at"`
	Status           string     `json:"status" gorm:"column:status"`
	CreatedAt        time.Time  `json:"created_at" gorm:"column:created_at;autoCreateTime"`
	UpdatedAt        time.Time  `json:"updated_at" gorm:"column:updated_at;autoUpdateTime"`
}

func (Waitlist) TableName() string { return "booking_waitlist" }

// CustomerBookingProfile tracks reliability / no-show history per customer.
type CustomerBookingProfile struct {
	CustomerID       string         `json:"customer_id" gorm:"primaryKey;column:customer_id;type:varchar(32)"`
	Phone            string         `json:"phone" gorm:"column:phone"`
	PhoneVerified    bool           `json:"phone_verified" gorm:"column:phone_verified"`
	CompletedCount   int            `json:"completed_count" gorm:"column:completed_count"`
	NoShowCount      int            `json:"no_show_count" gorm:"column:no_show_count"`
	NoShowDates      pq.StringArray `json:"no_show_dates" gorm:"column:no_show_dates;type:date[]"`
	ReliabilityScore int            `json:"reliability_score" gorm:"column:reliability_score"`
	RestrictedUntil  *time.Time     `json:"restricted_until" gorm:"column:restricted_until"`
	CreatedAt        time.Time      `json:"created_at" gorm:"column:created_at;autoCreateTime"`
	UpdatedAt        time.Time      `json:"updated_at" gorm:"column:updated_at;autoUpdateTime"`
}

func (CustomerBookingProfile) TableName() string { return "customer_booking_profiles" }

// SubCategoryLite is a minimal sub-category row used to list a shop's bookable
// candidates (the per-sub-category toggle source). Carries its department and
// category names so the seller UI can group services as
// department → category → sub-category. Not a persisted model.
type SubCategoryLite struct {
	ID             string `json:"id" gorm:"column:id"`
	Name           string `json:"name" gorm:"column:name"`
	ImageURL       string `json:"image_url" gorm:"column:image_url"`
	CategoryID     string `json:"category_id" gorm:"column:category_id"`
	CategoryName   string `json:"category_name" gorm:"column:category_name"`
	DepartmentID   string `json:"department_id" gorm:"column:department_id"`
	DepartmentName string `json:"department_name" gorm:"column:department_name"`
}
