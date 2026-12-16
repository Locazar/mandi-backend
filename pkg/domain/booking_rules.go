package domain

import "time"

// BlockedCustomer is a person a shop refuses bookings from. Matched by phone
// (so it covers guests) or by account id.
type BlockedCustomer struct {
	ID         string    `json:"id" gorm:"primaryKey;type:varchar(32)"`
	ShopID     string    `json:"shop_id" gorm:"column:shop_id;type:varchar(32)"`
	CustomerID *string   `json:"customer_id" gorm:"column:customer_id;type:varchar(32)"`
	Phone      *string   `json:"phone" gorm:"column:phone;type:varchar(20)"`
	Reason     string    `json:"reason" gorm:"column:reason"`
	CreatedAt  time.Time `json:"created_at" gorm:"column:created_at;autoCreateTime"`
}

func (BlockedCustomer) TableName() string { return "booking_blocked_customers" }

// ProviderPrice is one provider's own price (and optionally duration) for a
// service, e.g. senior 600, junior 400.
type ProviderPrice struct {
	ResourceID       string    `json:"resource_id" gorm:"primaryKey;column:resource_id;type:varchar(32)"`
	ServiceID        string    `json:"service_id" gorm:"primaryKey;column:service_id;type:varchar(32)"`
	PriceAmountMinor int64     `json:"price_amount_minor" gorm:"column:price_amount_minor"`
	DurationMin      *int      `json:"duration_min" gorm:"column:duration_min"`
	CreatedAt        time.Time `json:"created_at" gorm:"column:created_at;autoCreateTime"`
	UpdatedAt        time.Time `json:"updated_at" gorm:"column:updated_at;autoUpdateTime"`
}

func (ProviderPrice) TableName() string { return "booking_provider_prices" }
