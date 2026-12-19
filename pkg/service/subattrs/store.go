// Package subattrs serves a sub-category's attributes (the product
// "specifications" questions) together with every dropdown's options, in one
// response, from an in-memory cache.
//
// The seller app used to fetch the attribute list and then one request per
// dropdown, one after another, so a sub-category with six dropdowns took seven
// round trips. Attributes change only when an admin edits them, so they are
// cached for TTL and dropped at once when the admin portal changes any of them
// (Invalidate). Another server instance sees such a change within TTL.
//
// Read-only and additive: the admin endpoints that edit attributes are
// unchanged apart from calling Invalidate after a successful write.
package subattrs

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// TTL is how long a sub-category's attributes are served from memory.
const TTL = 5 * time.Minute

// maxEntries bounds the cache; past it the whole cache is dropped, which is
// cheap because entries are rebuilt on demand.
const maxEntries = 5000

// Option is one dropdown choice, in the same fields as the admin endpoint.
type Option struct {
	ID                 string `json:"id"`
	SubTypeAttributeID string `json:"sub_type_attribute_id"`
	OptionValue        string `json:"option_value"`
	SortOrder          int    `json:"sort_order"`
}

// Attribute has the same fields as the admin attributes endpoint, plus its
// options (empty for non-dropdown fields), so clients parse it the same way.
type Attribute struct {
	ID            string   `json:"id"`
	SubCategoryID string   `json:"sub_category_id"`
	FieldName     string   `json:"field_name"`
	FieldType     string   `json:"field_type"`
	IsRequired    bool     `json:"is_required"`
	SortOrder     int      `json:"sort_order"`
	Options       []Option `json:"options" gorm:"-"`
}

type entry struct {
	attrs []Attribute
	at    time.Time
}

// Store reads attributes and keeps them for TTL.
type Store struct {
	db  *gorm.DB
	now func() time.Time

	mu      sync.Mutex
	entries map[string]entry
	gen     uint64 // bumped by Invalidate, so a read that raced it isn't cached
}

func New(db *gorm.DB) *Store {
	return &Store{db: db, now: time.Now, entries: map[string]entry{}}
}

// SetClock replaces the clock (tests).
func (s *Store) SetClock(f func() time.Time) { s.now = f }

// Invalidate drops everything cached.
func (s *Store) Invalidate() {
	s.mu.Lock()
	s.entries = map[string]entry{}
	s.gen++
	s.mu.Unlock()
}

// Get returns the sub-category's attributes in the admin's order, each with
// its options in order. An unknown sub-category returns an empty list. The
// result is a copy, so callers may change it.
func (s *Store) Get(ctx context.Context, subCategoryID string) ([]Attribute, error) {
	s.mu.Lock()
	if e, ok := s.entries[subCategoryID]; ok && s.now().Sub(e.at) < TTL {
		s.mu.Unlock()
		return clone(e.attrs), nil
	}
	gen := s.gen
	s.mu.Unlock()

	attrs, err := s.load(ctx, subCategoryID)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	if s.gen == gen {
		if len(s.entries) >= maxEntries {
			s.entries = map[string]entry{}
		}
		s.entries[subCategoryID] = entry{attrs: attrs, at: s.now()}
	}
	s.mu.Unlock()
	return clone(attrs), nil
}

// load is two queries whatever the number of dropdowns. The order matches the
// admin endpoints (sort_order), with id as a tie-break so it is stable.
func (s *Store) load(ctx context.Context, subCategoryID string) ([]Attribute, error) {
	attrs := []Attribute{}
	if err := s.db.WithContext(ctx).Raw(`
		SELECT id, sub_category_id, field_name, field_type, is_required, sort_order
		FROM sub_type_attributes
		WHERE sub_category_id = ?
		ORDER BY sort_order ASC, id ASC`, subCategoryID).Scan(&attrs).Error; err != nil {
		return nil, err
	}
	if len(attrs) == 0 {
		return attrs, nil
	}
	var opts []Option
	if err := s.db.WithContext(ctx).Raw(`
		SELECT o.id, o.sub_type_attribute_id, o.option_value, o.sort_order
		FROM sub_type_attribute_options o
		JOIN sub_type_attributes a ON a.id = o.sub_type_attribute_id
		WHERE a.sub_category_id = ?
		ORDER BY o.sub_type_attribute_id, o.sort_order ASC, o.id ASC`, subCategoryID).Scan(&opts).Error; err != nil {
		return nil, err
	}
	byAttr := map[string][]Option{}
	for _, o := range opts {
		byAttr[o.SubTypeAttributeID] = append(byAttr[o.SubTypeAttributeID], o)
	}
	for i := range attrs {
		attrs[i].Options = byAttr[attrs[i].ID]
		if attrs[i].Options == nil {
			attrs[i].Options = []Option{}
		}
	}
	return attrs, nil
}

func clone(in []Attribute) []Attribute {
	out := make([]Attribute, len(in))
	for i, a := range in {
		a.Options = append([]Option{}, a.Options...)
		out[i] = a
	}
	return out
}

var defaultStore atomic.Pointer[Store]

// SetDefault installs the store used by the handler and by Invalidate.
func SetDefault(s *Store) { defaultStore.Store(s) }

// Default returns the installed store, or nil.
func Default() *Store { return defaultStore.Load() }

// Invalidate drops the default store's cache. Safe to call when none is set.
func Invalidate() {
	if s := defaultStore.Load(); s != nil {
		s.Invalidate()
	}
}

// InvalidateOnWrite is gin middleware for the admin routes that change
// attributes: after a successful non-GET request it drops the cache, so the
// seller app sees the change on its next load.
func InvalidateOnWrite() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if c.Request.Method != http.MethodGet && c.Writer.Status() < http.StatusBadRequest {
			Invalidate()
		}
	}
}
