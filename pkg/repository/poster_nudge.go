package repository

import (
	"context"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type posterNudgeRepository struct{ db *gorm.DB }

func NewPosterNudgeRepository(db *gorm.DB) interfaces.PosterNudgeRepository {
	return &posterNudgeRepository{db: db}
}

func (r *posterNudgeRepository) ensureTable(ctx context.Context) error {
	if !r.db.Migrator().HasTable(&domain.ShopPosterNudgeSent{}) {
		return r.db.AutoMigrate(&domain.ShopPosterNudgeSent{})
	}
	return nil
}

// EligibleShops returns shops that became active 24–48 h ago and haven't had a
// poster sent yet. The 48 h upper bound gives a generous catch-up window for
// shops that were created during a job outage.
func (r *posterNudgeRepository) EligibleShops(ctx context.Context) ([]domain.PosterNudgeCandidate, error) {
	if err := r.ensureTable(ctx); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	from := now.Add(-48 * time.Hour)
	to := now.Add(-24 * time.Hour)

	var rows []domain.PosterNudgeCandidate
	err := r.db.WithContext(ctx).
		Table("shop_details sd").
		Select(`
			sd.id          AS shop_id,
			sd.shop_name   AS shop_name,
			sd.city        AS city,
			sd.phone       AS phone,
			COALESCE(sd.shop_image_url, '') AS shop_image_url,
			COALESCE(d.name, '')            AS department_name
		`).
		Joins(`LEFT JOIN shop_departments shd ON shd.shop_id = sd.id`).
		Joins(`LEFT JOIN departments d ON d.id = shd.department_id`).
		Where("sd.shop_status = ? AND sd.updated_at >= ? AND sd.updated_at <= ?", "active", from, to).
		Where("sd.id NOT IN (SELECT shop_id FROM shop_poster_nudge_sents)").
		Group("sd.id, sd.shop_name, sd.city, sd.phone, sd.shop_image_url, d.name").
		Scan(&rows).Error
	return rows, err
}

func (r *posterNudgeRepository) MarkSent(ctx context.Context, shopID string) error {
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(&domain.ShopPosterNudgeSent{ShopID: shopID}).Error
}

func (r *posterNudgeRepository) Stats(ctx context.Context) (interfaces.PosterNudgeStats, error) {
	if err := r.ensureTable(ctx); err != nil {
		return interfaces.PosterNudgeStats{}, err
	}

	var total int64
	if err := r.db.WithContext(ctx).Model(&domain.ShopPosterNudgeSent{}).Count(&total).Error; err != nil {
		return interfaces.PosterNudgeStats{}, err
	}

	var todayCount int64
	today := time.Now().UTC().Truncate(24 * time.Hour)
	if err := r.db.WithContext(ctx).Model(&domain.ShopPosterNudgeSent{}).
		Where("sent_at >= ?", today).Count(&todayCount).Error; err != nil {
		return interfaces.PosterNudgeStats{}, err
	}

	var recent []interfaces.PosterNudgeRecentSent
	r.db.WithContext(ctx).
		Table("shop_poster_nudge_sents spns").
		Select("spns.shop_id, COALESCE(sd.shop_name, spns.shop_id) AS shop_name, spns.sent_at").
		Joins("LEFT JOIN shop_details sd ON sd.id = spns.shop_id").
		Order("spns.sent_at DESC").
		Limit(10).
		Scan(&recent)

	return interfaces.PosterNudgeStats{
		TotalSent:  int(total),
		SentToday:  int(todayCount),
		RecentSent: recent,
	}, nil
}
