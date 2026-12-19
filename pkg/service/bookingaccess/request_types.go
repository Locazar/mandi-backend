package bookingaccess

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
)

// Booking request types (migration 000091): the kinds of work a customer can
// ask for in a booking request, per sub-category (Carpentry: Whole house
// furniture work, Modular kitchen, ...). A shop accepts a subset of them
// (booking_shop_request_types); only accepted types are offered to customers.

// maxRequestTypesPerSave guards the PUT body; no sub-category has close to this.
const maxRequestTypesPerSave = 100

// ErrUnknownRequestType: a type id is not an active type of that sub-category.
var ErrUnknownRequestType = errors.New("booking type does not belong to this service")

// RequestTypeChoice is one booking type with whether the shop accepts it.
type RequestTypeChoice struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	IsOther  bool   `json:"is_other"`
	Accepted bool   `json:"accepted"`
}

// SubRequestTypes is the booking types of one sub-category.
type SubRequestTypes struct {
	SubCategoryID string              `json:"sub_category_id"`
	Types         []RequestTypeChoice `json:"types"`
}

// RequestTypes returns, for each of subIDs that has active booking types, its
// types (in display order) marked accepted for shopID. Sub-categories without
// types are left out; the result follows the order of subIDs.
func (s *Store) RequestTypes(ctx context.Context, shopID string, subIDs []string) ([]SubRequestTypes, error) {
	out := []SubRequestTypes{}
	if len(subIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		SubCategoryID string
		ID            string
		Name          string
		IsOther       bool
		Accepted      bool
	}
	err := s.db.WithContext(ctx).Raw(`
		SELECT t.sub_category_id, t.id, t.name, t.is_other,
		       (a.request_type_id IS NOT NULL) AS accepted
		FROM booking_request_types t
		LEFT JOIN booking_shop_request_types a
		       ON a.request_type_id = t.id AND a.shop_id = ?
		WHERE t.active AND t.sub_category_id IN ?
		ORDER BY t.sub_category_id, t.sort_order, t.name`, shopID, subIDs).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	bySub := map[string][]RequestTypeChoice{}
	for _, r := range rows {
		bySub[r.SubCategoryID] = append(bySub[r.SubCategoryID], RequestTypeChoice{
			ID: r.ID, Name: r.Name, IsOther: r.IsOther, Accepted: r.Accepted,
		})
	}
	seen := map[string]bool{}
	for _, id := range subIDs {
		if types, ok := bySub[id]; ok && !seen[id] {
			seen[id] = true
			out = append(out, SubRequestTypes{SubCategoryID: id, Types: types})
		}
	}
	return out, nil
}

// SetAcceptedRequestTypes replaces the booking types shopID accepts for one
// sub-category with typeIDs (empty = accepts none). Every id must be an active
// type of subID, otherwise nothing changes and ErrUnknownRequestType is
// returned. The caller checks that subID is one of the shop's services.
func (s *Store) SetAcceptedRequestTypes(ctx context.Context, shopID, subID string, typeIDs []string) error {
	ids := make([]string, 0, len(typeIDs))
	seen := map[string]bool{}
	for _, id := range typeIDs {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) > maxRequestTypesPerSave {
		return ErrUnknownRequestType
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(ids) > 0 {
			var n int64
			if err := tx.Raw(`
				SELECT COUNT(*) FROM booking_request_types
				WHERE active AND sub_category_id = ? AND id IN ?`, subID, ids).Scan(&n).Error; err != nil {
				return err
			}
			if n != int64(len(ids)) {
				return ErrUnknownRequestType
			}
		}
		if err := tx.Exec(`
			DELETE FROM booking_shop_request_types
			WHERE shop_id = ? AND request_type_id IN (
				SELECT id FROM booking_request_types WHERE sub_category_id = ?)`,
			shopID, subID).Error; err != nil {
			return err
		}
		for _, id := range ids {
			if err := tx.Exec(`
				INSERT INTO booking_shop_request_types (shop_id, request_type_id)
				VALUES (?, ?) ON CONFLICT DO NOTHING`, shopID, id).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
