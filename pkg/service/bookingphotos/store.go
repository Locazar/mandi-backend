// Package bookingphotos keeps the photos a seller uploads for a bookable
// service. Files live in object storage; this records which belong to which
// service and in what order.
package bookingphotos

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// MaxPerService is how many photos one service can have.
const MaxPerService = 8

var (
	ErrNotFound = errors.New("photo not found")
	ErrLimit    = errors.New("photo limit reached")
)

// Photo is one stored picture.
type Photo struct {
	ID        int64  `json:"id"`
	ServiceID string `json:"service_id"`
	ObjectKey string `json:"-"`
	SortOrder int    `json:"sort_order"`
}

type Store struct{ db *gorm.DB }

func New(db *gorm.DB) *Store { return &Store{db: db} }

// List returns the photos of the given services, in display order.
func (s *Store) List(ctx context.Context, serviceIDs []string) (map[string][]Photo, error) {
	out := map[string][]Photo{}
	if s == nil || s.db == nil || len(serviceIDs) == 0 {
		return out, nil
	}
	var rows []Photo
	err := s.db.WithContext(ctx).Raw(`
		SELECT id, service_id, object_key, sort_order FROM booking_service_photos
		WHERE service_id IN ? ORDER BY service_id, sort_order, id`, serviceIDs).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.ServiceID] = append(out[r.ServiceID], r)
	}
	return out, nil
}

// Add records an uploaded object as the next photo of the shop's service.
// The service must belong to the shop and have room.
func (s *Store) Add(ctx context.Context, shopID, serviceID, objectKey string) (*Photo, error) {
	var p Photo
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// One upload at a time per service, so the limit cannot be beaten by
		// parallel requests.
		if err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext(?))`, "bsp:"+serviceID).Error; err != nil {
			return err
		}
		var owned int
		if err := tx.Raw(`SELECT COUNT(*) FROM booking_services WHERE id = ? AND shop_id = ?`, serviceID, shopID).Scan(&owned).Error; err != nil {
			return err
		}
		if owned == 0 {
			return ErrNotFound
		}
		var n, next int
		if err := tx.Raw(`SELECT COUNT(*), COALESCE(MAX(sort_order), -1) + 1 FROM booking_service_photos WHERE service_id = ?`, serviceID).Row().Scan(&n, &next); err != nil {
			return err
		}
		if n >= MaxPerService {
			return ErrLimit
		}
		return tx.Raw(`
			INSERT INTO booking_service_photos (shop_id, service_id, object_key, sort_order)
			VALUES (?,?,?,?) RETURNING id, service_id, object_key, sort_order`,
			shopID, serviceID, objectKey, next).Scan(&p).Error
	})
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// Delete removes a photo of the shop's service and returns its object key so
// the caller can delete the file.
func (s *Store) Delete(ctx context.Context, shopID, serviceID string, id int64) (string, error) {
	var key string
	res := s.db.WithContext(ctx).Raw(`
		DELETE FROM booking_service_photos WHERE id = ? AND service_id = ? AND shop_id = ?
		RETURNING object_key`, id, serviceID, shopID).Scan(&key)
	if res.Error != nil {
		return "", res.Error
	}
	if res.RowsAffected == 0 {
		return "", ErrNotFound
	}
	return key, nil
}
