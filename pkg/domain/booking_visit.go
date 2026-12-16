package domain

import (
	"encoding/json"
	"time"

	"github.com/lib/pq"
)

// BookingVisit is the seller's optional record of a finished service: what
// was billed, how it was paid, a private note and a rebook reminder. Payment
// is display/bookkeeping only — Locazar does not take payments.
type BookingVisit struct {
	BookingID       string          `json:"booking_id" gorm:"primaryKey;column:booking_id;type:varchar(32)"`
	ShopID          string          `json:"shop_id" gorm:"column:shop_id;type:varchar(32)"`
	Lines           json.RawMessage `json:"lines" gorm:"column:lines;type:jsonb"`
	DiscountMinor   int64           `json:"discount_minor" gorm:"column:discount_minor"`
	TotalMinor      int64           `json:"total_minor" gorm:"column:total_minor"`
	PaymentMethod   *string         `json:"payment_method" gorm:"column:payment_method"`
	PrivateNote     string          `json:"private_note" gorm:"column:private_note"`
	RebookAfterDays *int            `json:"rebook_after_days" gorm:"column:rebook_after_days"`
	CreatedAt       time.Time       `json:"created_at" gorm:"column:created_at;autoCreateTime"`
	UpdatedAt       time.Time       `json:"updated_at" gorm:"column:updated_at;autoUpdateTime"`
}

func (BookingVisit) TableName() string { return "booking_visits" }

// VisitLine is one billed item on a visit.
type VisitLine struct {
	Name        string `json:"name"`
	AmountMinor int64  `json:"amount_minor"`
}

// BookingFeedback is a customer's rating of a completed booking (one per booking).
type BookingFeedback struct {
	BookingID  string         `json:"booking_id" gorm:"primaryKey;column:booking_id;type:varchar(32)"`
	ShopID     string         `json:"shop_id" gorm:"column:shop_id;type:varchar(32)"`
	ResourceID *string        `json:"resource_id" gorm:"column:resource_id;type:varchar(32)"`
	Rating     int            `json:"rating" gorm:"column:rating"`
	Tags       pq.StringArray `json:"tags" gorm:"column:tags;type:varchar(40)[]"`
	Comment    string         `json:"comment" gorm:"column:comment"`
	CreatedAt  time.Time      `json:"created_at" gorm:"column:created_at;autoCreateTime"`
}

func (BookingFeedback) TableName() string { return "booking_feedback" }

// BookingBlock is time the seller has taken off the calendar: nothing can be
// booked inside it. ResourceID nil blocks the whole shop.
type BookingBlock struct {
	ID         string    `json:"id" gorm:"primaryKey;type:varchar(32)"`
	ShopID     string    `json:"shop_id" gorm:"column:shop_id;type:varchar(32);index"`
	ResourceID *string   `json:"resource_id" gorm:"column:resource_id;type:varchar(32)"`
	StartAt    time.Time `json:"start_at" gorm:"column:start_at"`
	EndAt      time.Time `json:"end_at" gorm:"column:end_at"`
	Reason     string    `json:"reason" gorm:"column:reason"`
	CreatedAt  time.Time `json:"created_at" gorm:"column:created_at;autoCreateTime"`
}

func (BookingBlock) TableName() string { return "booking_blocks" }
