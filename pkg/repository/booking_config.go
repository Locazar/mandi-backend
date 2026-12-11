package repository

import (
	"context"
	"errors"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"gorm.io/gorm"
)

type bookingConfigRepository struct {
	db *gorm.DB
}

func NewBookingConfigRepository(db *gorm.DB) repointerfaces.BookingConfigRepository {
	return &bookingConfigRepository{db: db}
}

func (r *bookingConfigRepository) GetOverrides(ctx context.Context, refs []repointerfaces.ConfigOverrideRef) ([]domain.BookingConfigOverride, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	var rows []domain.BookingConfigOverride
	tx := r.db.WithContext(ctx).Model(&domain.BookingConfigOverride{})
	for i, ref := range refs {
		if i == 0 {
			tx = tx.Where("level = ? AND COALESCE(ref_id,'') = ?", ref.Level, ref.RefID)
		} else {
			tx = tx.Or("level = ? AND COALESCE(ref_id,'') = ?", ref.Level, ref.RefID)
		}
	}
	if err := tx.Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *bookingConfigRepository) UpsertOverride(ctx context.Context, ovr domain.BookingConfigOverride) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing domain.BookingConfigOverride
		q := tx.Where("level = ? AND COALESCE(ref_id,'') = ?", ovr.Level, derefOr(ovr.RefID, ""))
		err := q.First(&existing).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if ovr.ID == "" {
				ovr.ID = domain.NewID(domain.PrefixBookingConfigOvr)
			}
			return tx.Create(&ovr).Error
		}
		return tx.Model(&domain.BookingConfigOverride{}).
			Where("id = ?", existing.ID).
			Updates(map[string]any{
				"values":     ovr.Values,
				"updated_by": ovr.UpdatedBy,
			}).Error
	})
}

func (r *bookingConfigRepository) UpsertConfigKeys(ctx context.Context, keys []domain.BookingConfigKey) error {
	if len(keys) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for i := range keys {
			k := keys[i]
			var count int64
			if err := tx.Model(&domain.BookingConfigKey{}).Where("key = ?", k.Key).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				if err := tx.Create(&k).Error; err != nil {
					return err
				}
				continue
			}
			if err := tx.Model(&domain.BookingConfigKey{}).Where("key = ?", k.Key).Updates(map[string]any{
				"type":            k.Type,
				"default_value":   k.DefaultValue,
				"min_value":       k.MinValue,
				"max_value":       k.MaxValue,
				"enum_values":     k.EnumValues,
				"levels_allowed":  k.LevelsAllowed,
				"seller_editable": k.SellerEditable,
				"description":     k.Description,
			}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func derefOr(p *string, fallback string) string {
	if p == nil {
		return fallback
	}
	return *p
}
