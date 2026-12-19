// Package bookingaccess records which shops the platform admin has enabled
// appointment booking for.
//
// Booking is off for a shop until an admin turns it on (shops that were already
// using booking when this shipped were switched on by the migration). The
// answer is cached briefly; an admin change takes effect immediately in the
// process that made it and within the cache lifetime elsewhere.
package bookingaccess

import (
	"context"
	"errors"
	"github.com/rohit221990/mandi-backend/pkg/service/shopfeatures"
	"log"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

const cacheTTL = 30 * time.Second

// Store reads and writes booking_shop_access.
type Store struct {
	db *gorm.DB

	mu    sync.Mutex
	cache map[string]entry
	now   func() time.Time
}

type entry struct {
	allowed bool
	at      time.Time
}

// New builds a Store over the database. A nil db means "everything allowed":
// it can't happen in the running app, but it keeps tests that build the use
// cases without a database unchanged.
func New(db *gorm.DB) *Store {
	return &Store{db: db, cache: map[string]entry{}, now: time.Now}
}

// Allowed reports whether booking is enabled for the shop. When the database
// can't be read it keeps the last known answer, and otherwise answers "not
// allowed" — a database fault never opens booking for a shop that was off.
func (s *Store) Allowed(ctx context.Context, shopID string) bool {
	if s == nil || s.db == nil {
		return true
	}
	if shopID == "" {
		return true
	}
	s.mu.Lock()
	e, ok := s.cache[shopID]
	s.mu.Unlock()
	if ok && s.now().Sub(e.at) < cacheTTL {
		return e.allowed
	}
	var allowed bool
	var rows []bool
	err := s.db.WithContext(ctx).Raw(`SELECT allowed FROM booking_shop_access WHERE shop_id = ?`, shopID).Scan(&rows).Error
	if err != nil {
		log.Printf("WARN bookingaccess: read failed for %s: %v", shopID, err)
		return ok && e.allowed
	}
	if len(rows) > 0 {
		allowed = rows[0]
	}
	s.mu.Lock()
	s.cache[shopID] = entry{allowed: allowed, at: s.now()}
	s.mu.Unlock()
	return allowed
}

// Set turns booking on or off for a shop and forgets any cached answer.
func (s *Store) Set(ctx context.Context, shopID string, allowed bool, updatedBy string) error {
	err := s.db.WithContext(ctx).Exec(`
		INSERT INTO booking_shop_access (shop_id, allowed, updated_by, updated_at)
		VALUES (?, ?, ?, NOW())
		ON CONFLICT (shop_id) DO UPDATE
		SET allowed = EXCLUDED.allowed, updated_by = EXCLUDED.updated_by, updated_at = NOW()`,
		shopID, allowed, updatedBy).Error
	if err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.cache, shopID)
	s.mu.Unlock()
	return nil
}

// ShopRow is one shop in the admin list.
type ShopRow struct {
	ShopID    string     `json:"shop_id"`
	ShopName  string     `json:"shop_name"`
	City      string     `json:"city"`
	Allowed   bool       `json:"allowed"`
	Services  int        `json:"services"`
	Bookings  int        `json:"bookings"`
	UpdatedAt *time.Time `json:"updated_at"`
	Types     []string   `json:"types" gorm:"-"`
}

// ListFilter narrows the admin list.
type ListFilter struct {
	Search string
	Status string // "", "allowed" or "not_allowed"
	Limit  int
	Offset int
}

// List returns shops with their booking status, and the total matching.
func (s *Store) List(ctx context.Context, f ListFilter) ([]ShopRow, int64, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 25
	}
	where := []string{"1=1"}
	args := []any{}
	if q := strings.TrimSpace(f.Search); q != "" {
		where = append(where, "(sd.shop_name ILIKE ? OR sd.city ILIKE ? OR sd.id = ?)")
		like := "%" + q + "%"
		args = append(args, like, like, q)
	}
	switch f.Status {
	case "allowed":
		where = append(where, "COALESCE(a.allowed, FALSE) = TRUE")
	case "not_allowed":
		where = append(where, "COALESCE(a.allowed, FALSE) = FALSE")
	}
	cond := strings.Join(where, " AND ")
	from := `FROM shop_details sd LEFT JOIN booking_shop_access a ON a.shop_id = sd.id WHERE ` + cond

	var total int64
	if err := s.db.WithContext(ctx).Raw(`SELECT COUNT(*) `+from, args...).Scan(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []ShopRow
	q := `SELECT sd.id AS shop_id, COALESCE(sd.shop_name,'') AS shop_name, COALESCE(sd.city,'') AS city,
	             COALESCE(a.allowed, FALSE) AS allowed, a.updated_at AS updated_at,
	             (SELECT COUNT(*) FROM booking_services bs WHERE bs.shop_id = sd.id) AS services,
	             (SELECT COUNT(*) FROM bookings b WHERE b.shop_id = sd.id) AS bookings ` + from +
		` ORDER BY COALESCE(a.allowed, FALSE) DESC, sd.shop_name ASC LIMIT ? OFFSET ?`
	if err := s.db.WithContext(ctx).Raw(q, append(args, f.Limit, f.Offset)...).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ShopID)
	}
	if types, err := s.TypesForShops(ctx, ids); err == nil {
		for i := range rows {
			rows[i].Types = types[rows[i].ShopID]
		}
	}
	for i := range rows {
		if rows[i].Types == nil {
			rows[i].Types = []string{}
		}
	}
	return rows, total, nil
}

// ShopExists reports whether a shop id is real, so a typo can't create a row.
func (s *Store) ShopExists(ctx context.Context, shopID string) (bool, error) {
	var n int64
	err := s.db.WithContext(ctx).Raw(`SELECT COUNT(*) FROM shop_details WHERE id = ?`, shopID).Scan(&n).Error
	return n > 0, err
}

// ── Appointment types (Salon, Beauty parlour, Restaurant, Others) ───────────

// TypeRef is one kind of appointment.
type TypeRef struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// ErrInvalidType: a type key that isn't in the catalogue, or isn't one of the
// shop's types.
var ErrInvalidType = errors.New("unknown appointment type")

// AllTypes is the catalogue the admin picks from.
func (s *Store) AllTypes(ctx context.Context) ([]TypeRef, error) {
	var out []TypeRef
	err := s.db.WithContext(ctx).Raw(
		`SELECT key, name FROM booking_appointment_types WHERE active ORDER BY sort_order, name`).Scan(&out).Error
	return out, err
}

// ShopTypes is the kinds a shop has, in catalogue order, and which one (if any)
// the seller made their default.
func (s *Store) ShopTypes(ctx context.Context, shopID string) ([]TypeRef, string, error) {
	var rows []struct {
		Key       string
		Name      string
		IsDefault bool
	}
	err := s.db.WithContext(ctx).Raw(`
		SELECT t.key, t.name, st.is_default
		FROM booking_shop_types st
		JOIN booking_appointment_types t ON t.key = st.type_key AND t.active
		WHERE st.shop_id = ? ORDER BY t.sort_order, t.name`, shopID).Scan(&rows).Error
	if err != nil {
		return nil, "", err
	}
	out := make([]TypeRef, 0, len(rows))
	def := ""
	for _, r := range rows {
		out = append(out, TypeRef{Key: r.Key, Name: r.Name})
		if r.IsDefault {
			def = r.Key
		}
	}
	return out, def, nil
}

// SetShopTypes replaces the shop's kinds. A default that is no longer among
// them is dropped; every key must exist in the catalogue.
func (s *Store) SetShopTypes(ctx context.Context, shopID string, keys []string, updatedBy string) error {
	seen := map[string]bool{}
	var clean []string
	for _, k := range keys {
		k = strings.ToUpper(strings.TrimSpace(k))
		if k != "" && !seen[k] {
			seen[k] = true
			clean = append(clean, k)
		}
	}
	// The Restaurant type decides whether a plan gives the table features.
	defer shopfeatures.Forget(shopID)
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(clean) > 0 {
			var n int64
			if err := tx.Raw(`SELECT COUNT(*) FROM booking_appointment_types WHERE active AND key IN ?`, clean).Scan(&n).Error; err != nil {
				return err
			}
			if int(n) != len(clean) {
				return ErrInvalidType
			}
		}
		if len(clean) == 0 {
			return tx.Exec(`DELETE FROM booking_shop_types WHERE shop_id = ?`, shopID).Error
		}
		if err := tx.Exec(`DELETE FROM booking_shop_types WHERE shop_id = ? AND type_key NOT IN ?`, shopID, clean).Error; err != nil {
			return err
		}
		for _, k := range clean {
			if err := tx.Exec(`
				INSERT INTO booking_shop_types (shop_id, type_key, updated_by) VALUES (?, ?, ?)
				ON CONFLICT (shop_id, type_key) DO NOTHING`, shopID, k, updatedBy).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// SetDefaultType makes key the shop's default kind; an empty key clears it.
// Only a kind the shop has can be the default.
func (s *Store) SetDefaultType(ctx context.Context, shopID, key string) error {
	key = strings.ToUpper(strings.TrimSpace(key))
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`UPDATE booking_shop_types SET is_default = FALSE WHERE shop_id = ? AND is_default`, shopID).Error; err != nil {
			return err
		}
		if key == "" {
			return nil
		}
		res := tx.Exec(`UPDATE booking_shop_types SET is_default = TRUE WHERE shop_id = ? AND type_key = ?`, shopID, key)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrInvalidType
		}
		return nil
	})
}

// HasType reports whether the shop has this kind.
func (s *Store) HasType(ctx context.Context, shopID, key string) bool {
	var n int64
	_ = s.db.WithContext(ctx).Raw(`SELECT COUNT(*) FROM booking_shop_types WHERE shop_id = ? AND type_key = ?`, shopID, key).Scan(&n).Error
	return n > 0
}

// TypesForShops returns each listed shop's type keys, for the admin list.
func (s *Store) TypesForShops(ctx context.Context, shopIDs []string) (map[string][]string, error) {
	out := map[string][]string{}
	if len(shopIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		ShopID  string
		TypeKey string
	}
	err := s.db.WithContext(ctx).Raw(`
		SELECT st.shop_id, st.type_key FROM booking_shop_types st
		JOIN booking_appointment_types t ON t.key = st.type_key
		WHERE st.shop_id IN ? ORDER BY t.sort_order`, shopIDs).Scan(&rows).Error
	for _, r := range rows {
		out[r.ShopID] = append(out[r.ShopID], r.TypeKey)
	}
	return out, err
}
