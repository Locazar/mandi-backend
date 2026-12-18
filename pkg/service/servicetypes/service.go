// Package servicetypes holds the list of services a shop can offer for
// booking without stocking a product (a haircut, a facial, a massage).
//
// A service type is an ordinary sub-category whose kind is 'service'. The admin
// decides which sub-categories are services; a seller picks from that list.
// The package only reads the catalog and links a shop to a type. It never
// touches products, bookings or the booking engine, so it cannot change how
// anything that already exists behaves.
package servicetypes

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	"gorm.io/gorm"
)

// Kinds of sub-category.
const (
	KindProduct = "product"
	KindService = "service"
)

// CatalogTTL is how long the list of service types is kept in memory. The list
// is read on every "add a service" screen and changes only when an admin edits
// it, so a few minutes is plenty. An admin save clears it at once on the
// instance that took the save.
const CatalogTTL = 5 * time.Minute

var (
	ErrNotFound = errors.New("service type not found")
	ErrBadKind  = errors.New("kind must be product or service")
)

// Type is one service type: a sub-category with kind 'service'.
type Type struct {
	ID             string `json:"sub_category_id"`
	Name           string `json:"name"`
	ImageURL       string `json:"image_url"`
	CategoryID     string `json:"category_id"`
	CategoryName   string `json:"category_name"`
	DepartmentID   string `json:"department_id"`
	DepartmentName string `json:"department_name"`
	Kind           string `json:"kind"`
	Active         bool   `json:"is_active" gorm:"column:is_active"`
}

// Store reads the catalog of service types and links shops to them.
type Store struct {
	db  *gorm.DB
	now func() time.Time

	mu    sync.Mutex
	list  []Type
	at    time.Time
	valid bool
}

func New(db *gorm.DB) *Store { return &Store{db: db, now: time.Now} }

// SetClock replaces the clock (tests).
func (s *Store) SetClock(f func() time.Time) { s.now = f }

// Invalidate drops the cached catalog.
func (s *Store) Invalidate() {
	s.mu.Lock()
	s.valid = false
	s.list = nil
	s.mu.Unlock()
}

const baseSelect = `
	SELECT sc.id,
	       sc.name,
	       COALESCE(sc.image_url, '') AS image_url,
	       sc.category_id,
	       c.name  AS category_name,
	       sc.department_id,
	       d.name  AS department_name,
	       sc.kind,
	       sc.is_active
	FROM sub_categories sc
	JOIN departments d ON d.id = sc.department_id
	JOIN categories  c ON c.id = sc.category_id`

// List returns the active service types, cached for CatalogTTL. The slice is a
// copy, so callers may change it.
func (s *Store) List(ctx context.Context) ([]Type, error) {
	s.mu.Lock()
	if s.valid && s.now().Sub(s.at) < CatalogTTL {
		out := append([]Type(nil), s.list...)
		s.mu.Unlock()
		return out, nil
	}
	s.mu.Unlock()

	var rows []Type
	err := s.db.WithContext(ctx).Raw(baseSelect + `
		WHERE sc.kind = 'service' AND sc.is_active
		ORDER BY d.sort_order ASC, d.name ASC, c.sort_order ASC, c.name ASC,
		         sc.sort_order ASC, sc.name ASC`).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.list, s.at, s.valid = rows, s.now(), true
	s.mu.Unlock()
	return append([]Type(nil), rows...), nil
}

// Get reads one active service type from the database (never the cache), so an
// add can never use a type the admin has just switched off.
func (s *Store) Get(ctx context.Context, id string) (*Type, error) {
	var rows []Type
	err := s.db.WithContext(ctx).Raw(baseSelect+`
		WHERE sc.id = ? AND sc.kind = 'service' AND sc.is_active LIMIT 1`, id).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return &rows[0], nil
}

// AdminList lists sub-categories for the admin portal so they can be marked as
// services. q filters by name; kind (optional) filters by kind. At most limit
// rows come back.
func (s *Store) AdminList(ctx context.Context, q, kind string, limit int) ([]Type, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	where := []string{"1=1"}
	args := []any{}
	if q = strings.TrimSpace(q); q != "" {
		where = append(where, "sc.name ILIKE ?")
		args = append(args, "%"+q+"%")
	}
	if kind == KindProduct || kind == KindService {
		where = append(where, "sc.kind = ?")
		args = append(args, kind)
	}
	args = append(args, limit)
	var rows []Type
	err := s.db.WithContext(ctx).Raw(baseSelect+` WHERE `+strings.Join(where, " AND ")+`
		ORDER BY d.name ASC, c.name ASC, sc.name ASC LIMIT ?`, args...).Scan(&rows).Error
	return rows, err
}

// SetKind marks a sub-category as a product or a service. Existing shop links
// and bookings are not changed: a sub-category that stops being a service just
// leaves the seller's picker.
func (s *Store) SetKind(ctx context.Context, id, kind string) error {
	if kind != KindProduct && kind != KindService {
		return ErrBadKind
	}
	res := s.db.WithContext(ctx).Exec(`UPDATE sub_categories SET kind = ? WHERE id = ?`, kind, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	s.Invalidate()
	return nil
}

// Attach links the shop to the service type, the same row the app writes when
// a seller registers a sub-category. It is idempotent: attaching twice is the
// same as once, so a retry after a dropped connection is safe.
func (s *Store) Attach(ctx context.Context, shopID, subCategoryID string) error {
	res := s.db.WithContext(ctx).Exec(`
		INSERT INTO shop_departments
		       (id, admin_id, shop_id, department_id, category_id, sub_category_id, created_at, updated_at)
		SELECT ?, sd.admin_id, sd.id, sc.department_id, sc.category_id, sc.id, NOW(), NOW()
		FROM shop_details sd, sub_categories sc
		WHERE sd.id = ? AND sc.id = ? AND sc.kind = 'service'
		ON CONFLICT (shop_id, department_id, category_id, sub_category_id) DO NOTHING`,
		domain.NewID(domain.PrefixShopDepartment), shopID, subCategoryID)
	if res.Error != nil {
		return res.Error
	}
	// 0 rows is fine when the link already existed. Check the pair exists so a
	// wrong shop or type is reported rather than ignored.
	if res.RowsAffected == 0 {
		var n int64
		if err := s.db.WithContext(ctx).Raw(`
			SELECT COUNT(*) FROM shop_departments WHERE shop_id = ? AND sub_category_id = ?`,
			shopID, subCategoryID).Scan(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
	}
	return nil
}
