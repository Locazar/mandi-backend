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
//
// A seller can also add their own options to any of their services (migration
// 000093): rows with shop_id set. They belong to that shop only, are accepted
// when added, and never show up in the admin's lists.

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
	// Own is true for an option the seller added themselves.
	Own bool `json:"own"`
}

// SubRequestTypes is the booking types of one sub-category.
type SubRequestTypes struct {
	SubCategoryID string              `json:"sub_category_id"`
	Types         []RequestTypeChoice `json:"types"`
}

// RequestTypes returns, for each of subIDs, its active booking types marked
// accepted for shopID: the admin's types, then the shop's own options, with
// "Other" last. Every sub-category is included, with an empty list when it has
// no types yet, so the seller can add their own. The result follows the order
// of subIDs.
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
		Own           bool
	}
	err := s.db.WithContext(ctx).Raw(`
		SELECT t.sub_category_id, t.id, t.name, t.is_other,
		       (a.request_type_id IS NOT NULL) AS accepted,
		       (t.shop_id IS NOT NULL) AS own
		FROM booking_request_types t
		LEFT JOIN booking_shop_request_types a
		       ON a.request_type_id = t.id AND a.shop_id = ?
		WHERE t.active AND t.sub_category_id IN ?
		  AND (t.shop_id IS NULL OR t.shop_id = ?)
		ORDER BY t.sub_category_id, t.is_other, (t.shop_id IS NOT NULL), t.sort_order, t.name`,
		shopID, subIDs, shopID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	bySub := map[string][]RequestTypeChoice{}
	for _, r := range rows {
		bySub[r.SubCategoryID] = append(bySub[r.SubCategoryID], RequestTypeChoice{
			ID: r.ID, Name: r.Name, IsOther: r.IsOther, Accepted: r.Accepted, Own: r.Own,
		})
	}
	seen := map[string]bool{}
	for _, id := range subIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		types := bySub[id]
		if types == nil {
			types = []RequestTypeChoice{}
		}
		out = append(out, SubRequestTypes{SubCategoryID: id, Types: types})
	}
	return out, nil
}

// SetAcceptedRequestTypes replaces the booking types shopID accepts for one
// sub-category with typeIDs (empty = accepts none). Every id must be an active
// admin type of subID or one of the shop's own options there, otherwise
// nothing changes and ErrUnknownRequestType is returned. The caller checks that subID is one of the shop's services.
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
				WHERE active AND sub_category_id = ? AND id IN ?
				  AND (shop_id IS NULL OR shop_id = ?)`, subID, ids, shopID).Scan(&n).Error; err != nil {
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
		LEFT JOIN booking_request_types t ON t.sub_category_id = sc.id AND t.shop_id IS NULL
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
		WHERE t.sub_category_id = ? AND t.shop_id IS NULL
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
	// booking_request_types_sub_name: admin types; ..._shop_sub_name: a shop's own.
	return err != nil && (strings.Contains(err.Error(), "booking_request_types_sub_name") ||
		strings.Contains(err.Error(), "booking_request_types_shop_sub_name"))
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
			FROM booking_request_types WHERE sub_category_id = ? AND shop_id IS NULL`, subID).Scan(&sort).Error; err != nil {
			return err
		}
		// Keep "Other" after everything.
		if err := tx.Exec(`
			UPDATE booking_request_types SET sort_order = ? + 10
			WHERE sub_category_id = ? AND shop_id IS NULL AND is_other AND sort_order <= ?`, sort, subID, sort).Error; err != nil {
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
		`UPDATE booking_request_types SET `+strings.Join(sets, ", ")+` WHERE id = ? AND shop_id IS NULL`, args...)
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
			WHERE sub_category_id = ? AND shop_id IS NULL AND id IN ?`, subID, append(ids, "")).Scan(&n).Error; err != nil {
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

// ── Seller: their own booking options ──────────────────────────────────────

// maxOwnOptionsPerService caps a shop's own active options on one service.
const maxOwnOptionsPerService = 30

// Errors for a seller's own booking options.
var (
	ErrOwnOptionExists   = errors.New("this option is already in the list")
	ErrOwnOptionsFull    = errors.New("you can add up to 30 options for one service")
	ErrOwnOptionNotFound = errors.New("option not found")
)

// AddOwnOption adds one of the shop's own booking options to a service and
// accepts it, so customers can pick it straight away. A name that matches an
// admin type of the service, or another active option of the shop's, is
// refused with ErrOwnOptionExists. A removed option with the same name is
// brought back instead of adding a second row. The caller checks that subID
// is one of the shop's services.
func (s *Store) AddOwnOption(ctx context.Context, shopID, subID, name string) error {
	name, err := cleanTypeName(name)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// One add at a time per shop and service, so the cap holds.
		if err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext(?))`,
			"booking_own_option:"+shopID+":"+subID).Error; err != nil {
			return err
		}
		var clash int64
		if err := tx.Raw(`
			SELECT COUNT(*) FROM booking_request_types
			WHERE sub_category_id = ? AND LOWER(name) = LOWER(?)
			  AND ((shop_id IS NULL AND active) OR (shop_id = ? AND active))`,
			subID, name, shopID).Scan(&clash).Error; err != nil {
			return err
		}
		if clash > 0 {
			return ErrOwnOptionExists
		}
		var active int64
		if err := tx.Raw(`
			SELECT COUNT(*) FROM booking_request_types
			WHERE shop_id = ? AND sub_category_id = ? AND active`, shopID, subID).Scan(&active).Error; err != nil {
			return err
		}
		if active >= maxOwnOptionsPerService {
			return ErrOwnOptionsFull
		}
		var sort int
		if err := tx.Raw(`
			SELECT COALESCE(MAX(sort_order), 0) + 10 FROM booking_request_types
			WHERE shop_id = ? AND sub_category_id = ?`, shopID, subID).Scan(&sort).Error; err != nil {
			return err
		}
		// Bring back a removed option of the same name, else add a new one.
		var id string
		if err := tx.Raw(`
			UPDATE booking_request_types SET active = TRUE, name = ?, sort_order = ?
			WHERE shop_id = ? AND sub_category_id = ? AND LOWER(name) = LOWER(?) AND NOT active
			RETURNING id`, name, sort, shopID, subID, name).Scan(&id).Error; err != nil {
			return err
		}
		if id == "" {
			id = "brt_" + randomHex(12)
			if err := tx.Exec(`
				INSERT INTO booking_request_types (id, sub_category_id, name, sort_order, shop_id)
				VALUES (?, ?, ?, ?, ?)`, id, subID, name, sort, shopID).Error; err != nil {
				if isUniqueViolation(err) {
					return ErrOwnOptionExists
				}
				return err
			}
		}
		return tx.Exec(`
			INSERT INTO booking_shop_request_types (shop_id, request_type_id)
			VALUES (?, ?) ON CONFLICT DO NOTHING`, shopID, id).Error
	})
}

// RemoveOwnOption removes one of the shop's own options from a service.
// Customers can no longer pick it; booking requests already sent keep its
// name. The row is kept (inactive) so those requests still point at it.
func (s *Store) RemoveOwnOption(ctx context.Context, shopID, subID, id string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Exec(`
			UPDATE booking_request_types SET active = FALSE
			WHERE id = ? AND shop_id = ? AND sub_category_id = ? AND active`, id, shopID, subID)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrOwnOptionNotFound
		}
		return tx.Exec(`
			DELETE FROM booking_shop_request_types WHERE shop_id = ? AND request_type_id = ?`,
			shopID, id).Error
	})
}

// ── Seller: bulk orders per service (migration 000094) ─────────────────────

// ErrNotAService: the sub-category is not an active one in the Services
// department, so it can't take bulk orders.
var ErrNotAService = errors.New("large orders are only for services")

// BulkSettings is one service's bulk order setup for a shop.
type BulkSettings struct {
	SubCategoryID string              `json:"sub_category_id"`
	Enabled       bool                `json:"enabled"`
	Types         []RequestTypeChoice `json:"types"`
}

// IsService reports whether subID is an active sub-category of the Services
// department.
func (s *Store) IsService(ctx context.Context, subID string) (bool, error) {
	var n int64
	err := s.db.WithContext(ctx).Raw(`
		SELECT COUNT(*) FROM sub_categories sc
		JOIN departments d ON d.id = sc.department_id
		WHERE sc.id = ? AND sc.is_active AND LOWER(TRIM(d.name)) = 'services'`, subID).Scan(&n).Error
	return n > 0, err
}

// Bulk returns whether bulk orders are on for the shop's service, with the
// service's types (admin types, then the shop's own, "Other" last) marked
// accepted. A service never set up is off with nothing accepted.
func (s *Store) Bulk(ctx context.Context, shopID, subID string) (*BulkSettings, error) {
	ok, err := s.IsService(ctx, subID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotAService
	}
	var enabled []bool
	if err := s.db.WithContext(ctx).Raw(`
		SELECT enabled FROM booking_bulk_services WHERE shop_id = ? AND sub_category_id = ?`,
		shopID, subID).Scan(&enabled).Error; err != nil {
		return nil, err
	}
	types, err := s.RequestTypes(ctx, shopID, []string{subID})
	if err != nil {
		return nil, err
	}
	out := &BulkSettings{SubCategoryID: subID, Types: []RequestTypeChoice{}}
	if len(enabled) > 0 {
		out.Enabled = enabled[0]
	}
	if len(types) > 0 {
		out.Types = types[0].Types
	}
	return out, nil
}

// SetBulk switches bulk orders on or off for the shop's service and replaces
// the types it accepts there, together. Switching off keeps the ticks, so
// switching on again restores them; pass the current ticks to keep them.
func (s *Store) SetBulk(ctx context.Context, shopID, subID string, enabled bool, typeIDs []string) error {
	ok, err := s.IsService(ctx, subID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotAService
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := New(tx).SetAcceptedRequestTypes(ctx, shopID, subID, typeIDs); err != nil {
			return err
		}
		return tx.Exec(`
			INSERT INTO booking_bulk_services (shop_id, sub_category_id, enabled, updated_at)
			VALUES (?, ?, ?, NOW())
			ON CONFLICT (shop_id, sub_category_id)
			DO UPDATE SET enabled = EXCLUDED.enabled, updated_at = NOW()`,
			shopID, subID, enabled).Error
	})
}

// BulkEnabledAny reports whether the shop has bulk orders on for any service.
func (s *Store) BulkEnabledAny(ctx context.Context, shopID string) (bool, error) {
	var n int64
	err := s.db.WithContext(ctx).Raw(`
		SELECT COUNT(*) FROM booking_bulk_services WHERE shop_id = ? AND enabled`, shopID).Scan(&n).Error
	return n > 0, err
}

// ErrProductNotOwned: the product does not exist or belongs to another shop.
var ErrProductNotOwned = errors.New("product not found for this shop")

// ProductBulk reports whether bulk orders are on for a product of the shop.
func (s *Store) ProductBulk(ctx context.Context, shopID, productItemID string) (bool, error) {
	if err := s.ownsProduct(ctx, shopID, productItemID); err != nil {
		return false, err
	}
	var n int64
	err := s.db.WithContext(ctx).Raw(
		`SELECT COUNT(*) FROM product_bulk_orders WHERE product_item_id = ? AND shop_id = ? AND enabled`,
		productItemID, shopID).Scan(&n).Error
	return n > 0, err
}

// SetProductBulk switches bulk orders on or off for a product of the shop.
func (s *Store) SetProductBulk(ctx context.Context, shopID, productItemID string, on bool) error {
	if err := s.ownsProduct(ctx, shopID, productItemID); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Exec(
		`INSERT INTO product_bulk_orders (product_item_id, shop_id, enabled, updated_at)
		 VALUES (?, ?, ?, NOW())
		 ON CONFLICT (product_item_id) DO UPDATE SET enabled = EXCLUDED.enabled, updated_at = NOW()`,
		productItemID, shopID, on).Error
}

func (s *Store) ownsProduct(ctx context.Context, shopID, productItemID string) error {
	var n int64
	if err := s.db.WithContext(ctx).Raw(
		`SELECT COUNT(*) FROM product_items WHERE id = ? AND shop_id = ?`,
		productItemID, shopID).Scan(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return ErrProductNotOwned
	}
	return nil
}

// ProductBulkEnabled returns, of the given product ids, those with bulk
// orders on. Public: it exposes nothing but "this product takes bulk orders".
func (s *Store) ProductBulkEnabled(ctx context.Context, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	out := []string{}
	err := s.db.WithContext(ctx).Raw(
		`SELECT product_item_id FROM product_bulk_orders WHERE enabled AND product_item_id IN ?`,
		ids).Scan(&out).Error
	return out, err
}

// ProductBulkAny reports whether any existing product of the shop has bulk
// orders on. False (not an error) if the table is not there yet, so an old
// database never breaks the status call.
func (s *Store) ProductBulkAny(ctx context.Context, shopID string) bool {
	var n int64
	err := s.db.WithContext(ctx).Raw(`
		SELECT COUNT(*) FROM product_bulk_orders b
		  JOIN product_items p ON p.id = b.product_item_id AND p.shop_id = b.shop_id
		 WHERE b.shop_id = ? AND b.enabled`, shopID).Scan(&n).Error
	return err == nil && n > 0
}
