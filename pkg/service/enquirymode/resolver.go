// Package enquirymode decides how a customer may enquire about an item:
// by negotiating the price (the default) or, for departments such as
// Food & Dining, only by asking whether it is available.
//
// The switch lives on the taxonomy (department, category, sub-category) and
// the most specific level that has a value wins, so a sub-category can
// override its category, and a category its department. A level with no value
// inherits. Nothing is flagged by default, so behaviour is unchanged until an
// admin flags a level.
package enquirymode

import (
	"context"
	"log"
	"sync"
	"time"

	"gorm.io/gorm"
)

// Mode values as stored in the database.
const (
	StoredAvailabilityOnly = "AVAILABILITY_ONLY"
	StoredNegotiation      = "NEGOTIATION"
)

// Mode values as sent to the apps.
const (
	Negotiation  = "negotiation"
	Availability = "availability"
)

// Flags is the set of explicitly flagged taxonomy rows, by id.
type Flags struct {
	Departments   map[string]string
	Categories    map[string]string
	SubCategories map[string]string
}

// Resolve returns the enquiry mode for an item in the given taxonomy rows.
func (f Flags) Resolve(departmentID, categoryID, subCategoryID string) string {
	for _, v := range []string{f.SubCategories[subCategoryID], f.Categories[categoryID], f.Departments[departmentID]} {
		switch v {
		case StoredAvailabilityOnly:
			return Availability
		case StoredNegotiation:
			return Negotiation
		}
	}
	return Negotiation
}

// Loader reads the flags. It is an interface so the cache is testable without
// a database.
type Loader func(ctx context.Context) (Flags, error)

// Resolver caches the flags (they change rarely and the tables are tiny).
type Resolver struct {
	load Loader
	ttl  time.Duration
	now  func() time.Time

	mu      sync.RWMutex
	flags   Flags
	loaded  time.Time
	hasData bool
}

// New builds a Resolver backed by the database.
func New(db *gorm.DB) *Resolver {
	return NewWithLoader(dbLoader(db), time.Minute)
}

// NewWithLoader builds a Resolver with a custom loader and cache lifetime.
func NewWithLoader(load Loader, ttl time.Duration) *Resolver {
	return &Resolver{load: load, ttl: ttl, now: time.Now}
}

func dbLoader(db *gorm.DB) Loader {
	return func(ctx context.Context) (Flags, error) {
		f := Flags{Departments: map[string]string{}, Categories: map[string]string{}, SubCategories: map[string]string{}}
		for table, dst := range map[string]map[string]string{
			"departments": f.Departments, "categories": f.Categories, "sub_categories": f.SubCategories,
		} {
			var rows []struct {
				ID          string
				EnquiryMode string
			}
			if err := db.WithContext(ctx).Table(table).Select("id, enquiry_mode").
				Where("enquiry_mode IS NOT NULL").Scan(&rows).Error; err != nil {
				return Flags{}, err
			}
			for _, r := range rows {
				dst[r.ID] = r.EnquiryMode
			}
		}
		return f, nil
	}
}

// Flags returns the current flags, reloading when the cache is stale. If a
// reload fails the last good flags are kept; with none at all the result is the
// default (negotiation everywhere), so a database problem can never break a
// product response.
func (r *Resolver) current(ctx context.Context) Flags {
	r.mu.RLock()
	fresh := r.hasData && r.now().Sub(r.loaded) < r.ttl
	f := r.flags
	r.mu.RUnlock()
	if fresh {
		return f
	}
	loaded, err := r.load(ctx)
	if err != nil {
		log.Printf("WARN enquirymode: reload failed, using last known flags: %v", err)
		r.mu.Lock()
		// Back off: try again after the ttl, not on every request.
		r.loaded = r.now()
		r.hasData = true
		f = r.flags
		r.mu.Unlock()
		return f
	}
	r.mu.Lock()
	r.flags, r.loaded, r.hasData = loaded, r.now(), true
	r.mu.Unlock()
	return loaded
}

// ModeFor is the enquiry mode for an item in these taxonomy rows.
func (r *Resolver) ModeFor(ctx context.Context, departmentID, categoryID, subCategoryID string) string {
	if r == nil {
		return Negotiation
	}
	return r.current(ctx).Resolve(departmentID, categoryID, subCategoryID)
}

// Invalidate drops the cache so the next call reloads (after an admin change).
func (r *Resolver) Invalidate() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.hasData = false
	r.mu.Unlock()
}
