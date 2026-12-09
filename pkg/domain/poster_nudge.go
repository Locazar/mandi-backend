package domain

import "time"

// ShopPosterNudgeSent is the dedup ledger — one row per shop means the
// WhatsApp poster has been sent; the job skips shops already in this table.
type ShopPosterNudgeSent struct {
	ShopID string    `gorm:"primaryKey;type:varchar(32)"`
	SentAt time.Time `gorm:"not null;autoCreateTime"`
}

func (ShopPosterNudgeSent) TableName() string { return "shop_poster_nudge_sents" }

// PosterNudgeCandidate carries just what the job needs per shop.
type PosterNudgeCandidate struct {
	ShopID         string
	ShopName       string
	City           string
	Phone          string
	ShopImageURL   string
	DepartmentName string
}
