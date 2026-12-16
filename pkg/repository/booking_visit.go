package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// UpdateBookingResource reassigns a booking's provider, touching only the
// resource columns. An overlap with another active booking on the new
// resource is reported as ErrBookingOverlap.
func (r *bookingRepository) UpdateBookingResource(ctx context.Context, bookingID, resourceID string, event *domain.BookingEvent) error {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&domain.Booking{}).Where("id = ?", bookingID).
			Updates(map[string]any{"resource_id": resourceID, "any_resource": false}).Error; err != nil {
			return err
		}
		if event != nil {
			if event.ID == "" {
				event.ID = domain.NewID(domain.PrefixBookingEvent)
			}
			if err := tx.Create(event).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if pgCode(err) == "23P01" {
		return repointerfaces.ErrBookingOverlap{Err: err}
	}
	return err
}

// GetVisit returns the visit record for a booking, or nil when none exists.
func (r *bookingRepository) GetVisit(ctx context.Context, bookingID string) (*domain.BookingVisit, error) {
	var v domain.BookingVisit
	err := r.db.WithContext(ctx).Where("booking_id = ?", bookingID).First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// UpsertVisit creates or replaces the visit record for a booking.
func (r *bookingRepository) UpsertVisit(ctx context.Context, v *domain.BookingVisit) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "booking_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"lines", "discount_minor", "total_minor", "payment_method",
			"private_note", "rebook_after_days", "updated_at",
		}),
	}).Create(v).Error
}

// GetFeedback returns the customer's feedback for a booking, or nil when none.
func (r *bookingRepository) GetFeedback(ctx context.Context, bookingID string) (*domain.BookingFeedback, error) {
	var f domain.BookingFeedback
	err := r.db.WithContext(ctx).Where("booking_id = ?", bookingID).First(&f).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// CreateFeedback inserts feedback; a second submission for the same booking
// is reported as ErrBookingDuplicate.
func (r *bookingRepository) CreateFeedback(ctx context.Context, f *domain.BookingFeedback) error {
	err := r.db.WithContext(ctx).Create(f).Error
	if pgCode(err) == "23505" {
		return repointerfaces.ErrBookingDuplicate{Err: err}
	}
	return err
}

// CustomerVisitHistory summarises the customer's other bookings at a shop.
// The customer is matched by id or by phone; with neither, the summary is empty.
func (r *bookingRepository) CustomerVisitHistory(ctx context.Context, shopID string, customerID *string, phone, excludeBookingID string, limit int) (*repointerfaces.CustomerVisitStats, error) {
	var conds []string
	var args []any
	if customerID != nil && *customerID != "" {
		conds = append(conds, "b.customer_id = ?")
		args = append(args, *customerID)
	}
	if phone != "" {
		conds = append(conds, "b.customer_phone = ?")
		args = append(args, phone)
	}
	stats := &repointerfaces.CustomerVisitStats{}
	if len(conds) == 0 {
		return stats, nil
	}
	if limit <= 0 {
		limit = 5
	}
	where := "b.shop_id = ? AND b.id <> ? AND (" + strings.Join(conds, " OR ") + ")"
	base := append([]any{shopID, excludeBookingID}, args...)
	db := r.db.WithContext(ctx)

	if err := db.Table("bookings b").
		Where(where+" AND b.status = ?", append(base, string(domain.BookingCompleted))...).
		Count(&stats.Completed).Error; err != nil {
		return nil, err
	}

	var first sql.NullTime
	if err := db.Table("bookings b").Select("MIN(b.created_at)").
		Where(where, base...).Row().Scan(&first); err != nil {
		return nil, err
	}
	if first.Valid {
		t := first.Time
		stats.FirstSeen = &t
	}

	var rows []repointerfaces.PastVisitRow
	if err := db.Table("bookings b").
		Select("b.id AS booking_id, b.service_ids AS service_ids, "+
			"COALESCE(b.actual_end, b.start_at, b.created_at) AS at, "+
			"COALESCE(NULLIF(v.total_minor, 0), b.price_display_amount_minor, 0) AS price_minor").
		Joins("LEFT JOIN booking_visits v ON v.booking_id = b.id").
		Where(where+" AND b.status = ?", append(base, string(domain.BookingCompleted))...).
		Order("at DESC").Limit(limit).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	stats.Recent = rows
	return stats, nil
}

// CreateBlock stores a blocked-time range.
func (r *bookingRepository) CreateBlock(ctx context.Context, b *domain.BookingBlock) error {
	if b.ID == "" {
		b.ID = domain.NewID(domain.PrefixBookingBlock)
	}
	return r.db.WithContext(ctx).Create(b).Error
}

// DeleteBlock removes a block of this shop; false when none matched.
func (r *bookingRepository) DeleteBlock(ctx context.Context, shopID, blockID string) (bool, error) {
	res := r.db.WithContext(ctx).Where("id = ? AND shop_id = ?", blockID, shopID).Delete(&domain.BookingBlock{})
	return res.RowsAffected > 0, res.Error
}

// ListBlocks returns the shop's blocks overlapping [from, to), earliest first.
// With a resourceID, whole-shop blocks and that provider's are returned.
func (r *bookingRepository) ListBlocks(ctx context.Context, shopID, resourceID string, from, to time.Time) ([]domain.BookingBlock, error) {
	q := r.db.WithContext(ctx).Where("shop_id = ? AND start_at < ? AND end_at > ?", shopID, to, from)
	if resourceID != "" {
		q = q.Where("(resource_id IS NULL OR resource_id = ?)", resourceID)
	}
	var out []domain.BookingBlock
	if err := q.Order("start_at ASC").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// CountActiveBookingsOverlapping counts live bookings overlapping [from, to).
func (r *bookingRepository) CountActiveBookingsOverlapping(ctx context.Context, shopID string, from, to time.Time) (int64, error) {
	active := []domain.BookingStatus{domain.BookingRequested, domain.BookingConfirmed, domain.BookingCheckedIn, domain.BookingInService}
	var n int64
	err := r.db.WithContext(ctx).Model(&domain.Booking{}).
		Where("shop_id = ? AND status IN ? AND start_at < ? AND end_at > ?", shopID, active, to, from).
		Count(&n).Error
	return n, err
}
