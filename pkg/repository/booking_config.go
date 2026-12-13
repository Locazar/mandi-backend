package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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

// UpsertOverride MERGES ovr.Values into the existing override row for
// (level, ref_id): keys in ovr.Values are set, keys absent are kept, and a key
// whose value is JSON null is removed (falls back to the next level/default).
//
// It used to replace the whole row, so saving one setting silently wiped the
// others — e.g. toggling "Accepting bookings" erased booking.approvalMode and
// Auto-confirm flipped back on. The row is locked for the read-merge-write so
// two quick saves can't overwrite each other.
func (r *bookingConfigRepository) UpsertOverride(ctx context.Context, ovr domain.BookingConfigOverride) error {
	var incoming map[string]json.RawMessage
	if len(ovr.Values) > 0 {
		if err := json.Unmarshal(ovr.Values, &incoming); err != nil {
			return fmt.Errorf("decode override values: %w", err)
		}
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing domain.BookingConfigOverride
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("level = ? AND COALESCE(ref_id,'') = ?", ovr.Level, derefOr(ovr.RefID, "")).
			First(&existing).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		merged := map[string]json.RawMessage{}
		found := err == nil
		if found && len(existing.Values) > 0 {
			if err := json.Unmarshal(existing.Values, &merged); err != nil {
				return fmt.Errorf("decode existing override %s: %w", existing.ID, err)
			}
		}
		for k, v := range incoming {
			if isJSONNull(v) {
				delete(merged, k)
				continue
			}
			merged[k] = v
		}
		raw, err := json.Marshal(merged)
		if err != nil {
			return err
		}

		if !found {
			if ovr.ID == "" {
				ovr.ID = domain.NewID(domain.PrefixBookingConfigOvr)
			}
			ovr.Values = raw
			return tx.Create(&ovr).Error
		}
		return tx.Model(&domain.BookingConfigOverride{}).
			Where("id = ?", existing.ID).
			Updates(map[string]any{
				"values":     json.RawMessage(raw),
				"updated_by": ovr.UpdatedBy,
			}).Error
	})
}

func isJSONNull(v json.RawMessage) bool {
	return len(bytes.TrimSpace(v)) == 0 || bytes.Equal(bytes.TrimSpace(v), []byte("null"))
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
