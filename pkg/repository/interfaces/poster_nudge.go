package interfaces

import (
	"context"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
)

type PosterNudgeRecentSent struct {
	ShopID   string    `json:"shop_id"`
	ShopName string    `json:"shop_name"`
	SentAt   time.Time `json:"sent_at"`
}

type PosterNudgeStats struct {
	TotalSent  int                     `json:"total_sent"`
	SentToday  int                     `json:"sent_today"`
	RecentSent []PosterNudgeRecentSent `json:"recent_sent"`
}

type PosterNudgeRepository interface {
	// EligibleShops returns shops that became active between 24 h and 48 h ago
	// and have not yet been recorded in the sent ledger.
	EligibleShops(ctx context.Context) ([]domain.PosterNudgeCandidate, error)
	// MarkSent records that the poster was sent for shopID (idempotent).
	MarkSent(ctx context.Context, shopID string) error
	// Stats returns aggregate counts and the 10 most-recently-sent shops.
	Stats(ctx context.Context) (PosterNudgeStats, error)
}
