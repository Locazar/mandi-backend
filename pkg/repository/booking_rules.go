package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var activeStatuses = []domain.BookingStatus{
	domain.BookingRequested, domain.BookingConfirmed, domain.BookingCheckedIn, domain.BookingInService,
}

// customerMatch limits a query to one person: by account id, by phone, or
// both. A guest has only a phone; matching on it keeps their history and
// strikes together. ok is false when the person cannot be identified.
func customerMatch(tx *gorm.DB, customerID, phone string) (*gorm.DB, bool) {
	customerID, phone = strings.TrimSpace(customerID), strings.TrimSpace(phone)
	switch {
	case customerID != "" && phone != "":
		return tx.Where("(customer_id = ? OR customer_phone = ?)", customerID, phone), true
	case customerID != "":
		return tx.Where("customer_id = ?", customerID), true
	case phone != "":
		return tx.Where("customer_phone = ?", phone), true
	}
	return tx, false
}

func (r *bookingRepository) GetBookingByIdempotencyKey(ctx context.Context, shopID, key string) (*domain.Booking, error) {
	var b domain.Booking
	if err := r.db.WithContext(ctx).Where("shop_id = ? AND idempotency_key = ?", shopID, key).First(&b).Error; err != nil {
		return nil, err
	}
	return &b, nil
}

func (r *bookingRepository) IsCustomerBlocked(ctx context.Context, shopID, customerID, phone string) (bool, error) {
	tx := r.db.WithContext(ctx).Model(&domain.BlockedCustomer{}).Where("shop_id = ?", shopID)
	customerID, phone = strings.TrimSpace(customerID), strings.TrimSpace(phone)
	switch {
	case customerID != "" && phone != "":
		tx = tx.Where("(customer_id = ? OR phone = ?)", customerID, phone)
	case customerID != "":
		tx = tx.Where("customer_id = ?", customerID)
	case phone != "":
		tx = tx.Where("phone = ?", phone)
	default:
		return false, nil
	}
	var n int64
	if err := tx.Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

func (r *bookingRepository) CountCustomerNoShows(ctx context.Context, customerID, phone string, since time.Time) (int64, error) {
	tx, ok := customerMatch(r.db.WithContext(ctx).Model(&domain.Booking{}), customerID, phone)
	if !ok {
		return 0, nil
	}
	var n int64
	err := tx.Where("status = ? AND COALESCE(start_at, created_at) >= ?", domain.BookingNoShow, since).Count(&n).Error
	return n, err
}

func (r *bookingRepository) CountCustomerActiveInRange(ctx context.Context, shopID, customerID, phone string, from, to time.Time) (int64, error) {
	tx, ok := customerMatch(r.db.WithContext(ctx).Model(&domain.Booking{}), customerID, phone)
	if !ok {
		return 0, nil
	}
	var n int64
	err := tx.Where("shop_id = ? AND status IN ? AND start_at >= ? AND start_at < ?", shopID, activeStatuses, from, to).Count(&n).Error
	return n, err
}

func (r *bookingRepository) ListCustomerOverlapping(ctx context.Context, customerID, phone string, from, to time.Time) ([]domain.Booking, error) {
	tx, ok := customerMatch(r.db.WithContext(ctx).Model(&domain.Booking{}), customerID, phone)
	if !ok {
		return nil, nil
	}
	var out []domain.Booking
	err := tx.Where("status IN ? AND start_at < ? AND end_at > ?", activeStatuses, to, from).
		Order("start_at ASC").Limit(10).Find(&out).Error
	return out, err
}

func (r *bookingRepository) ListActiveByEquipment(ctx context.Context, equipmentID string, from, to time.Time) ([]domain.Booking, error) {
	var out []domain.Booking
	err := r.db.WithContext(ctx).
		Where("equipment_id = ? AND status IN ? AND start_at < ? AND end_at > ?", equipmentID, activeStatuses, to, from).
		Order("start_at ASC").Find(&out).Error
	return out, err
}

// CountActiveByResourceInRange counts a provider's live bookings that start in
// [from, to) — used to share "Any available" work evenly.
func (r *bookingRepository) CountActiveByResourceInRange(ctx context.Context, resourceIDs []string, from, to time.Time) (map[string]int, error) {
	out := make(map[string]int, len(resourceIDs))
	if len(resourceIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		ResourceID string `gorm:"column:resource_id"`
		N          int    `gorm:"column:n"`
	}
	err := r.db.WithContext(ctx).Model(&domain.Booking{}).
		Select("resource_id, COUNT(*) AS n").
		Where("resource_id IN ? AND status IN ? AND start_at >= ? AND start_at < ?", resourceIDs, activeStatuses, from, to).
		Group("resource_id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ResourceID] = row.N
	}
	return out, nil
}

func (r *bookingRepository) CreateBlockedCustomer(ctx context.Context, c *domain.BlockedCustomer) error {
	if c.ID == "" {
		c.ID = domain.NewID(domain.PrefixBlockedCustomer)
	}
	return r.db.WithContext(ctx).Create(c).Error
}

func (r *bookingRepository) DeleteBlockedCustomer(ctx context.Context, shopID, id string) (bool, error) {
	res := r.db.WithContext(ctx).Where("shop_id = ? AND id = ?", shopID, id).Delete(&domain.BlockedCustomer{})
	return res.RowsAffected > 0, res.Error
}

func (r *bookingRepository) ListBlockedCustomers(ctx context.Context, shopID string) ([]domain.BlockedCustomer, error) {
	var out []domain.BlockedCustomer
	err := r.db.WithContext(ctx).Where("shop_id = ?", shopID).Order("created_at DESC").Find(&out).Error
	return out, err
}

// updateVersioned writes b only if it still carries the version that was read.
// On success b.Version is the new version. A stale writer gets ErrBookingStale
// and b.Version is restored.
func updateVersioned(tx *gorm.DB, b *domain.Booking) error {
	expected := b.Version
	b.Version = expected + 1
	res := tx.Model(&domain.Booking{}).
		Where("id = ? AND version = ?", b.ID, expected).
		Select("*").Omit("created_at").Updates(b)
	if res.Error != nil {
		b.Version = expected
		return res.Error
	}
	if res.RowsAffected == 0 {
		b.Version = expected
		return repointerfaces.ErrBookingStale{}
	}
	return nil
}

// GetProviderPrice returns a provider's own price/duration for a service, or
// (nil, nil) when none is set (the service's menu price then applies).
func (r *bookingServiceRepository) GetProviderPrice(ctx context.Context, resourceID, serviceID string) (*domain.ProviderPrice, error) {
	var p domain.ProviderPrice
	err := r.db.WithContext(ctx).Where("resource_id = ? AND service_id = ?", resourceID, serviceID).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *bookingServiceRepository) UpsertProviderPrice(ctx context.Context, p *domain.ProviderPrice) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "resource_id"}, {Name: "service_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"price_amount_minor", "duration_min", "updated_at"}),
	}).Create(p).Error
}

// ListExpiredRequests returns requests still unanswered after their deadline,
// oldest first, bounded so one sweep never loads an unbounded set.
func (r *bookingRepository) ListExpiredRequests(ctx context.Context, now time.Time, limit int) ([]domain.Booking, error) {
	var out []domain.Booking
	err := r.db.WithContext(ctx).
		Where("status = ? AND expires_at IS NOT NULL AND expires_at <= ?", domain.BookingRequested, now).
		Order("expires_at ASC").Limit(limit).Find(&out).Error
	return out, err
}

// ListLapsedProposals returns live bookings whose owner-proposed time went
// unanswered past its deadline.
func (r *bookingRepository) ListLapsedProposals(ctx context.Context, now time.Time, limit int) ([]domain.Booking, error) {
	var out []domain.Booking
	err := r.db.WithContext(ctx).
		Where("status IN ? AND proposal_expires_at IS NOT NULL AND proposal_expires_at <= ?",
			[]domain.BookingStatus{domain.BookingRequested, domain.BookingConfirmed}, now).
		Order("proposal_expires_at ASC").Limit(limit).Find(&out).Error
	return out, err
}

func (r *bookingRepository) CountCustomerLateCancels(ctx context.Context, customerID, phone string, since time.Time) (int64, error) {
	tx, ok := customerMatch(r.db.WithContext(ctx).Model(&domain.Booking{}), customerID, phone)
	if !ok {
		return 0, nil
	}
	var n int64
	err := tx.Where("status = ? AND COALESCE(start_at, created_at) >= ?", domain.BookingCancelledLate, since).Count(&n).Error
	return n, err
}

// ShopRequestOutcomes counts how a shop's requests since a date ended: how
// many were answered (accepted or declined) and how many lapsed unanswered.
func (r *bookingRepository) ShopRequestOutcomes(ctx context.Context, shopID string, since time.Time) (*repointerfaces.RequestOutcomes, error) {
	var rows []struct {
		Status string `gorm:"column:status"`
		N      int64  `gorm:"column:n"`
	}
	err := r.db.WithContext(ctx).Model(&domain.Booking{}).
		Select("status, COUNT(*) AS n").
		Where("shop_id = ? AND created_at >= ? AND expires_at IS NOT NULL", shopID, since).
		Group("status").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := &repointerfaces.RequestOutcomes{}
	for _, row := range rows {
		switch domain.BookingStatus(row.Status) {
		case domain.BookingExpired:
			out.Expired += row.N
		case domain.BookingRequested:
			out.Waiting += row.N
		default:
			out.Answered += row.N
		}
	}
	return out, nil
}

func (r *bookingRepository) ListOpenPastStart(ctx context.Context, now, since time.Time, limit int) ([]domain.Booking, error) {
	var out []domain.Booking
	err := r.db.WithContext(ctx).
		Where("status IN ? AND start_at IS NOT NULL AND start_at <= ? AND start_at >= ?",
			[]domain.BookingStatus{domain.BookingConfirmed, domain.BookingCheckedIn, domain.BookingInService}, now, since).
		Order("start_at ASC").Limit(limit).Find(&out).Error
	return out, err
}
