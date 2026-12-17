// Package tablebooking is restaurant table booking: guests (covers) reserve a
// fixed time slot. It is separate from the appointment engine — a table slot
// has a seat capacity, an appointment has one staff member's time.
//
// The one rule everything here protects: capacity is never oversold. Covers
// are taken with a single conditional UPDATE inside the same transaction that
// writes the booking, never read-then-write.
package tablebooking

import (
	"fmt"
	"time"
)

// Booking statuses. HELD is reserved for prepaid deals (V2) and unused.
const (
	StatusHeld              = "HELD"
	StatusPendingSeller     = "PENDING_SELLER"
	StatusConfirmed         = "CONFIRMED"
	StatusArrived           = "ARRIVED"
	StatusSeated            = "SEATED"
	StatusCompleted         = "COMPLETED"
	StatusCancelledCustomer = "CANCELLED_BY_CUSTOMER"
	StatusCancelledSeller   = "CANCELLED_BY_SELLER"
	StatusDeclined          = "DECLINED"
	StatusExpired           = "EXPIRED"
	StatusNoShow            = "NO_SHOW"
)

// Actor types for booking events.
const (
	ActorCustomer = "customer"
	ActorSeller   = "seller"
	ActorSystem   = "system"
	ActorAdmin    = "admin"
)

// Booking sources.
const (
	SourceApp    = "app"
	SourceWalkIn = "walk_in"
	SourceAdmin  = "admin"
)

// Business rules.
const (
	MinParty            = 1
	MaxParty            = 20
	MinNoticeMinutes    = 30
	MaxAdvanceDays      = 30
	FreeCancelMinutes   = 60
	ManualExpiryMinutes = 10
	MaxWalkInReservePct = 50
	MaxBillMinor        = 100_000_000 // ₹10,00,000
	MinGraceMinutes     = 5           // shortest time a table is held for a late guest
	MaxGraceMinutes     = 20          // longest: nobody waits longer than this for a no-show's table
	InventoryDays       = 30
	NoShowFlagCount     = 3
	NoShowFlagDays      = 90
	SellerCancelLimit   = 2
	SellerCancelDays    = 30
)

// Error codes returned to clients.
const (
	CodeSlotFull           = "SLOT_FULL"
	CodeInvalidTransition  = "INVALID_TRANSITION"
	CodeNotFound           = "NOT_FOUND"
	CodeInvalidInput       = "INVALID_INPUT"
	CodeForbidden          = "FORBIDDEN"
	CodeFeatureDisabled    = "FEATURE_DISABLED"
	CodeNotAvailable       = "NOT_AVAILABLE"
	CodeCapacityBelowBooks = "CAPACITY_BELOW_BOOKED"
	CodeConflict           = "CONFLICT"
	CodeAlreadyBooked      = "ALREADY_BOOKED_TODAY"
)

// Error is a coded, client-safe error.
type Error struct {
	Code    string
	Message string
	Details any
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func newErr(code, msg string) *Error { return &Error{Code: code, Message: msg} }
func errf(code, format string, a ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, a...)}
}

// Slot is one bookable time with its remaining seats.
type Slot struct {
	ID        int64  `json:"id"`
	Date      string `json:"date"` // YYYY-MM-DD, restaurant-local
	Time      string `json:"time"` // HH:MM, restaurant-local
	Capacity  int    `json:"capacity"`
	Booked    int    `json:"booked"`
	Held      int    `json:"held"`
	Status    string `json:"status"`
	Available int    `json:"available"`
	// Meal is breakfast, lunch or dinner, from the restaurant's own windows.
	Meal string `json:"meal"`
	// Bookable and Reason are set on the customer's full day view: every time
	// the restaurant offers is listed, and the ones that cannot be booked now
	// say why (closed, passed, soon, full, far).
	Bookable *bool  `json:"bookable,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// Settings are a restaurant's booking preferences.
type Settings struct {
	ShopID       string `json:"shop_id"`
	BookingMode  string `json:"booking_mode"` // instant | manual
	GraceMinutes int    `json:"grace_minutes"`
	Timezone     string `json:"timezone"`
	// WalkInReservePct keeps this share (0–50) of every slot back from online
	// booking so walk-ins can always be seated. 0 = off.
	WalkInReservePct int `json:"walk_in_reserve_pct"`
	// AcceptingBookings pauses online booking for the whole restaurant when
	// false. Nil in a request means "leave it as it is", so an older app that
	// does not send it can never switch a restaurant off.
	AcceptingBookings *bool `json:"accepting_bookings,omitempty"`
}

// IsAuto is the "auto" mode: every online booking is confirmed at once, with no
// seat limit and nothing for the restaurant to accept or decline.
func (s Settings) IsAuto() bool { return s.BookingMode == "auto" }

// Accepting reports whether new online bookings are being taken.
func (s Settings) Accepting() bool { return s.AcceptingBookings == nil || *s.AcceptingBookings }

// Template is a recurring slot pattern.
type Template struct {
	ID            int64  `json:"id,omitempty"`
	MealPeriod    string `json:"meal_period"`
	DaysOfWeek    []int  `json:"days_of_week"`
	StartTime     string `json:"start_time"` // HH:MM
	EndTime       string `json:"end_time"`   // HH:MM (last slot starts before this)
	SlotMinutes   int    `json:"slot_minutes"`
	CoversPerSlot int    `json:"covers_per_slot"`
	BufferMinutes int    `json:"buffer_minutes"`
}

// Booking is a reservation with its slot, for API responses.
type Booking struct {
	ID             int64     `json:"id"`
	Code           string    `json:"code"`
	ShopID         string    `json:"shop_id"`
	SlotID         int64     `json:"slot_id"`
	Date           string    `json:"date"`
	Time           string    `json:"time"`
	StartsAt       time.Time `json:"starts_at"`
	CustomerName   string    `json:"customer_name"`
	CustomerPhone  string    `json:"customer_phone"`
	PartySize      int       `json:"party_size"`
	Status         string    `json:"status"`
	SpecialRequest string    `json:"special_request"`
	Occasion       string    `json:"occasion"`
	Source         string    `json:"source"`
	LateCancel     bool      `json:"late_cancel"`
	CreatedAt      time.Time `json:"created_at"`
	// BillAmountMinor is what the restaurant billed, in paise (seller view).
	BillAmountMinor *int64 `json:"bill_amount_minor,omitempty"`
	// Meal is the meal of the booked slot (breakfast, lunch or dinner).
	Meal string `json:"meal"`
	// CanReview is set on a customer's own list: a finished visit they can
	// still review, at a restaurant that takes reviews.
	CanReview bool `json:"can_review"`
	// Reviewed is set on a customer's own list: they already reviewed this visit.
	Reviewed bool `json:"reviewed,omitempty"`
	// Seller-view extras.
	NoShowFlag bool `json:"no_show_flag,omitempty"`
}

// CreateInput is a new reservation.
type CreateInput struct {
	ShopID         string
	CustomerID     string
	CustomerName   string
	CustomerPhone  string
	SlotID         int64
	PartySize      int
	SpecialRequest string
	Occasion       string
	Source         string
	IdempotencyKey string
	ActorID        string
}

// SlotFullDetails accompanies a SLOT_FULL error: the nearest open slots.
type SlotFullDetails struct {
	Alternatives []Slot `json:"alternatives"`
}
