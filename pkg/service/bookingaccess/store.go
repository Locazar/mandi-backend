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
	return rows, total, nil
}

// ShopExists reports whether a shop id is real, so a typo can't create a row.
func (s *Store) ShopExists(ctx context.Context, shopID string) (bool, error) {
	var n int64
	err := s.db.WithContext(ctx).Raw(`SELECT COUNT(*) FROM shop_details WHERE id = ?`, shopID).Scan(&n).Error
	return n > 0, err
}
