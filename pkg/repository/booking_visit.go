package repository

import (
	"context"
	"errors"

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
