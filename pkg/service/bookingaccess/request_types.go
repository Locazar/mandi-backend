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

// ── Admin: managing the booking types themselves ───────────────────────────

// Errors for the admin booking-types screen.
var (
	ErrTypeNameRequired = errors.New("enter a name for the booking type")
	ErrTypeNameTaken    = errors.New("this service already has a booking type with that name")
	ErrTypeNotFound     = errors.New("booking type not found")
	ErrSubNotFound      = errors.New("service not found")
)

const maxTypeNameLen = 80

// ServiceSub is a Services sub-category with how many booking types it has.
type ServiceSub struct {
	SubCategoryID string `json:"sub_category_id"`
	Name          string `json:"name"`
	CategoryName  string `json:"category_name"`
	ActiveTypes   int    `json:"active_types"`
	HiddenTypes   int    `json:"hidden_types"`
}

// ServiceSubs lists every sub-category of the Services department, by
// category then name, with its booking type counts.
func (s *Store) ServiceSubs(ctx context.Context) ([]ServiceSub, error) {
	out := []ServiceSub{}
	err := s.db.WithContext(ctx).Raw(`
		SELECT sc.id AS sub_category_id, sc.name, c.name AS category_name,
		       COUNT(t.id) FILTER (WHERE t.active)     AS active_types,
		       COUNT(t.id) FILTER (WHERE NOT t.active) AS hidden_types
		FROM sub_categories sc
		JOIN categories c  ON c.id = sc.category_id
		JOIN departments d ON d.id = sc.department_id
		LEFT JOIN booking_request_types t ON t.sub_category_id = sc.id
		WHERE LOWER(TRIM(d.name)) = 'services'
		GROUP BY sc.id, sc.name, c.name, c.sort_order, sc.sort_order
		ORDER BY c.sort_order, c.name, sc.sort_order, sc.name`).Scan(&out).Error
	return out, err
}

// AdminType is a booking type as the admin sees it.
type AdminType struct {
	ID            string `json:"id"`
	SubCategoryID string `json:"sub_category_id"`
	Name          string `json:"name"`
	IsOther       bool   `json:"is_other"`
	SortOrder     int    `json:"sort_order"`
	Active        bool   `json:"active"`
	ShopsAccepted int    `json:"shops_accepted"`
}

// AdminTypes lists all types of a sub-category, hidden ones included.
func (s *Store) AdminTypes(ctx context.Context, subID string) ([]AdminType, error) {
	out := []AdminType{}
	err := s.db.WithContext(ctx).Raw(`
		SELECT t.id, t.sub_category_id, t.name, t.is_other, t.sort_order, t.active,
		       (SELECT COUNT(*) FROM booking_shop_request_types a WHERE a.request_type_id = t.id) AS shops_accepted
		FROM booking_request_types t
		WHERE t.sub_category_id = ?
		ORDER BY t.sort_order, t.name`, subID).Scan(&out).Error
	return out, err
}

func cleanTypeName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "", ErrTypeNameRequired
	}
	if r := []rune(name); len(r) > maxTypeNameLen {
		name = string(r[:maxTypeNameLen])
	}
	return name, nil
}

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "booking_request_types_sub_name")
}

// CreateType adds a booking type to a Services sub-category. It goes before
// the "Other" type so that one stays last.
func (s *Store) CreateType(ctx context.Context, subID, name string) (*AdminType, error) {
	name, err := cleanTypeName(name)
	if err != nil {
		return nil, err
	}
	var out *AdminType
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var n int64
		if err := tx.Raw(`
			SELECT COUNT(*) FROM sub_categories sc JOIN departments d ON d.id = sc.department_id
			WHERE sc.id = ? AND LOWER(TRIM(d.name)) = 'services'`, subID).Scan(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return ErrSubNotFound
		}
		var sort int
		if err := tx.Raw(`
			SELECT COALESCE(MAX(sort_order) FILTER (WHERE NOT is_other), 0) + 10
			FROM booking_request_types WHERE sub_category_id = ?`, subID).Scan(&sort).Error; err != nil {
			return err
		}
		// Keep "Other" after everything.
		if err := tx.Exec(`
			UPDATE booking_request_types SET sort_order = ? + 10
			WHERE sub_category_id = ? AND is_other AND sort_order <= ?`, sort, subID, sort).Error; err != nil {
			return err
		}
		id := "brt_" + randomHex(12)
		if err := tx.Exec(`
			INSERT INTO booking_request_types (id, sub_category_id, name, sort_order)
			VALUES (?, ?, ?, ?)`, id, subID, name, sort).Error; err != nil {
			if isUniqueViolation(err) {
				return ErrTypeNameTaken
			}
			return err
		}
		out = &AdminType{ID: id, SubCategoryID: subID, Name: name, SortOrder: sort, Active: true}
		return nil
	})
	return out, err
}

// UpdateType renames a type and/or shows or hides it. A hidden type is no
// longer offered to customers; shops keep their tick so showing it again
// restores it.
func (s *Store) UpdateType(ctx context.Context, id string, name *string, active *bool) error {
	sets, args := []string{}, []any{}
	if name != nil {
		n, err := cleanTypeName(*name)
		if err != nil {
			return err
		}
		sets, args = append(sets, "name = ?"), append(args, n)
	}
	if active != nil {
		sets, args = append(sets, "active = ?"), append(args, *active)
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, id)
	res := s.db.WithContext(ctx).Exec(
		`UPDATE booking_request_types SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	if res.Error != nil {
		if isUniqueViolation(res.Error) {
			return ErrTypeNameTaken
		}
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrTypeNotFound
	}
	return nil
}

// ReorderTypes sets the display order of a sub-category's types to ids. Every
// id must belong to the sub-category; types left out keep their place after.
func (s *Store) ReorderTypes(ctx context.Context, subID string, ids []string) error {
	if len(ids) > maxRequestTypesPerSave {
		return ErrTypeNotFound
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var n int64
		if err := tx.Raw(`SELECT COUNT(DISTINCT id) FROM booking_request_types
			WHERE sub_category_id = ? AND id IN ?`, subID, append(ids, "")).Scan(&n).Error; err != nil {
			return err
		}
		uniq := map[string]bool{}
		for _, id := range ids {
			uniq[id] = true
		}
		if n != int64(len(uniq)) || len(uniq) != len(ids) {
			return ErrTypeNotFound
		}
		for i, id := range ids {
			if err := tx.Exec(`UPDATE booking_request_types SET sort_order = ? WHERE id = ?`,
				(i+1)*10, id).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
