// Package shopfeatures decides which sellable features a shop has.
//
// A feature is on for a shop when the admin set it for that shop (an override,
// on or off), otherwise when the shop's active subscription plan includes it.
// A plan gives the restaurant table features only to restaurants: shops the
// admin gave the Restaurant appointment type.
// Plans include no features until the admin attaches some, so introducing this
// changes nothing by itself.
package shopfeatures

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

// Feature keys.
const (
	TableBooking       = "table_booking"
	TableBilling       = "table_billing"
	TableReviews       = "table_reviews"
	TableWalkInReserve = "table_walkin_reserve"
	ServicePhotos      = "service_photos"
	WalkInStaff        = "walkin_staff"
	ServicesStandalone = "services_standalone"
)

// Feature describes one sellable feature.
type Feature struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Group       string `json:"group"`
}

// Catalog lists every feature, in the order the admin sees them.
var Catalog = []Feature{
	{TableBooking, "Table booking", "Restaurant table bookings, meal hours, the Today screen and booking alerts.", "Restaurant"},
	{TableBilling, "Billing", "Enter what each visit was billed and see the day's total.", "Restaurant"},
	{TableReviews, "Guest reviews", "Guests rate their visit and the restaurant replies.", "Restaurant"},
	{TableWalkInReserve, "Walk-in seat reserve", "Keep a share of every slot back from online booking for walk-ins.", "Restaurant"},
	{WalkInStaff, "Staff board", "A private link so staff without the app can see walk-in guests and seat them.", "Restaurant"},
	{ServicesStandalone, "Add services without products", "Let the shop add bookable services from the Services list, without registering a product first.", "Appointments"},
	{ServicePhotos, "Service photos", "Photos for each appointment service, shown on the booking page.", "Appointments"},
}

// Valid reports whether key names a feature.
func Valid(key string) bool {
	for _, f := range Catalog {
		if f.Key == key {
			return true
		}
	}
	return false
}

// State is a feature's answer for one shop.
type State struct {
	Enabled bool `json:"enabled"`
	// Source is "admin" (set for this shop), "plan" (from the subscription)
	// or "off" (neither).
	Source string `json:"source"`
	// Override is the admin's choice for this shop; nil means "follow the plan".
	Override *bool `json:"override"`
	// NotRestaurant is true when the plan includes this restaurant feature but
	// the shop has no Restaurant type, so the plan does not give it.
	NotRestaurant bool `json:"not_restaurant,omitempty"`
}

// RestaurantTypeKey is the appointment type that marks a shop a restaurant.
const RestaurantTypeKey = "RESTAURANT"

// RestaurantOnly reports whether a plan gives key only to restaurants. These
// are the table features; an admin's per-shop choice still applies to any
// shop.
func RestaurantOnly(key string) bool {
	switch key {
	case TableBooking, TableBilling, TableReviews, TableWalkInReserve:
		return true
	}
	return false
}

var ErrUnknownFeature = errors.New("unknown feature")

const cacheTTL = 30 * time.Second

type entry struct {
	states map[string]State
	at     time.Time
}

// Store reads and writes feature entitlements.
type Store struct {
	db    *gorm.DB
	mu    sync.Mutex
	cache map[string]entry
	now   func() time.Time
}

func New(db *gorm.DB) *Store {
	return &Store{db: db, cache: map[string]entry{}, now: time.Now}
}

// SetClock replaces the clock (tests).
func (s *Store) SetClock(now func() time.Time) { s.now = now }

var (
	defaultMu    sync.RWMutex
	defaultStore *Store
)

// SetDefault installs the store the services consult.
func SetDefault(s *Store) {
	defaultMu.Lock()
	defaultStore = s
	defaultMu.Unlock()
}

// Default returns the installed store, or nil.
func Default() *Store {
	defaultMu.RLock()
	defer defaultMu.RUnlock()
	return defaultStore
}

// Enabled asks the installed store. With none installed (tests that build a
// service on its own) every feature counts as on.
func Enabled(ctx context.Context, shopID, key string) bool {
	st := Default()
	if st == nil {
		return true
	}
	return st.Enabled(ctx, shopID, key)
}

// Forget drops the installed store's cached answer for a shop, for changes
// made elsewhere that affect it (its appointment types).
func Forget(shopID string) {
	if st := Default(); st != nil {
		st.forget(shopID)
	}
}

// Installed reports whether a store is installed.
func Installed() bool { return Default() != nil }

// Enabled reports whether the shop has the feature. When the database cannot
// be read it keeps the last answer, and otherwise answers "no": a fault never
// switches a paid feature on.
func (s *Store) Enabled(ctx context.Context, shopID, key string) bool {
	if shopID == "" || !Valid(key) {
		return false
	}
	st, err := s.Effective(ctx, shopID)
	if err != nil {
		return false
	}
	return st[key].Enabled
}

// Effective returns every feature's state for the shop.
func (s *Store) Effective(ctx context.Context, shopID string) (map[string]State, error) {
	s.mu.Lock()
	e, ok := s.cache[shopID]
	s.mu.Unlock()
	if ok && s.now().Sub(e.at) < cacheTTL {
		return e.states, nil
	}
	out, err := s.compute(ctx, shopID)
	if err != nil {
		if ok {
			return e.states, nil // keep the last known answer through a fault
		}
		return nil, err
	}
	s.mu.Lock()
	s.cache[shopID] = entry{states: out, at: s.now()}
	s.mu.Unlock()
	return out, nil
}

func (s *Store) compute(ctx context.Context, shopID string) (map[string]State, error) {
	var ov []struct {
		FeatureKey string
		Enabled    bool
	}
	if err := s.db.WithContext(ctx).Raw(
		`SELECT feature_key, enabled FROM shop_feature_overrides WHERE shop_id = ?`, shopID).Scan(&ov).Error; err != nil {
		return nil, err
	}
	var plan []string
	if err := s.db.WithContext(ctx).Raw(`
		SELECT DISTINCT pf.feature_key
		FROM shop_details sd
		JOIN user_subscriptions us ON us.user_id = sd.admin_id
		     AND us.is_active AND us.start_date <= NOW() AND us.end_date > NOW()
		JOIN plan_feature_entitlements pf ON pf.plan_id = us.plan_id
		WHERE sd.id = ?`, shopID).Scan(&plan).Error; err != nil {
		return nil, err
	}
	inPlan := map[string]bool{}
	for _, k := range plan {
		inPlan[k] = true
	}
	override := map[string]bool{}
	for _, o := range ov {
		override[o.FeatureKey] = o.Enabled
	}
	// Only a plan-given table feature needs to know whether the shop is a
	// restaurant, so only then is it looked up.
	isRestaurant := false
	needsRestaurant := false
	for k := range inPlan {
		if _, set := override[k]; RestaurantOnly(k) && !set {
			needsRestaurant = true
		}
	}
	if needsRestaurant {
		var restaurantRows []bool
		if err := s.db.WithContext(ctx).Raw(
			`SELECT TRUE FROM booking_shop_types WHERE shop_id = ? AND type_key = ? LIMIT 1`,
			shopID, RestaurantTypeKey).Scan(&restaurantRows).Error; err != nil {
			return nil, err
		}
		isRestaurant = len(restaurantRows) > 0
	}
	out := map[string]State{}
	for _, f := range Catalog {
		st := State{Source: "off"}
		if v, set := override[f.Key]; set {
			vv := v
			st.Override = &vv
			st.Enabled = v
			if v {
				st.Source = "admin"
			}
		} else if inPlan[f.Key] {
			if RestaurantOnly(f.Key) && !isRestaurant {
				st.NotRestaurant = true
			} else {
				st.Enabled = true
				st.Source = "plan"
			}
		}
		out[f.Key] = st
	}
	return out, nil
}

func (s *Store) forget(shopID string) {
	s.mu.Lock()
	if shopID == "" {
		s.cache = map[string]entry{}
	} else {
		delete(s.cache, shopID)
	}
	s.mu.Unlock()
}

// SetOverride sets (true/false) or clears (nil) the admin's choice for a shop.
func (s *Store) SetOverride(ctx context.Context, shopID, key string, enabled *bool, by string) error {
	if !Valid(key) {
		return ErrUnknownFeature
	}
	var err error
	if enabled == nil {
		err = s.db.WithContext(ctx).Exec(`DELETE FROM shop_feature_overrides WHERE shop_id = ? AND feature_key = ?`, shopID, key).Error
	} else {
		err = s.db.WithContext(ctx).Exec(`
			INSERT INTO shop_feature_overrides (shop_id, feature_key, enabled, updated_by, updated_at)
			VALUES (?,?,?,?,NOW())
			ON CONFLICT (shop_id, feature_key) DO UPDATE SET enabled = EXCLUDED.enabled,
			  updated_by = EXCLUDED.updated_by, updated_at = NOW()`, shopID, key, *enabled, by).Error
	}
	s.forget(shopID)
	return err
}

// PlanFeatures returns the features each plan includes.
func (s *Store) PlanFeatures(ctx context.Context) (map[string][]string, error) {
	var rows []struct {
		PlanID     string
		FeatureKey string
	}
	if err := s.db.WithContext(ctx).Raw(`SELECT plan_id, feature_key FROM plan_feature_entitlements ORDER BY plan_id, feature_key`).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, r := range rows {
		out[r.PlanID] = append(out[r.PlanID], r.FeatureKey)
	}
	return out, nil
}

// SetPlanFeatures replaces the features a plan includes.
func (s *Store) SetPlanFeatures(ctx context.Context, planID string, keys []string) error {
	seen := map[string]bool{}
	clean := make([]string, 0, len(keys))
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if !Valid(k) {
			return ErrUnknownFeature
		}
		if !seen[k] {
			seen[k] = true
			clean = append(clean, k)
		}
	}
	sort.Strings(clean)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var n int
		if err := tx.Raw(`SELECT COUNT(*) FROM subscription_plans WHERE id = ?`, planID).Scan(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return gorm.ErrRecordNotFound
		}
		if err := tx.Exec(`DELETE FROM plan_feature_entitlements WHERE plan_id = ?`, planID).Error; err != nil {
			return err
		}
		for _, k := range clean {
			if err := tx.Exec(`INSERT INTO plan_feature_entitlements (plan_id, feature_key) VALUES (?,?)`, planID, k).Error; err != nil {
				return err
			}
		}
		return nil
	})
	s.forget("") // every shop on that plan changes
	return err
}

// ShopRow is one shop in the admin list.
type ShopRow struct {
	ShopID   string           `json:"shop_id"`
	Name     string           `json:"name"`
	City     string           `json:"city"`
	Plan     string           `json:"plan"`
	Status   string           `json:"subscription_status"` // active | expired | none
	Features map[string]State `json:"features"`
}

// ListShops lists shops with their feature states, filtered by name or city.
func (s *Store) ListShops(ctx context.Context, search string, limit, offset int) ([]ShopRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	q := `SELECT sd.id AS shop_id, COALESCE(sd.shop_name,'') AS name, COALESCE(sd.city,'') AS city,
	             COALESCE(p.name,'') AS plan,
	             CASE WHEN us.id IS NULL THEN 'none'
	                  WHEN us.is_active AND us.end_date > NOW() THEN 'active' ELSE 'expired' END AS status
	      FROM shop_details sd
	      LEFT JOIN LATERAL (SELECT * FROM user_subscriptions u WHERE u.user_id = sd.admin_id
	                         ORDER BY u.end_date DESC LIMIT 1) us ON TRUE
	      LEFT JOIN subscription_plans p ON p.id = us.plan_id
	      WHERE 1=1`
	args := []any{}
	if t := strings.TrimSpace(search); t != "" {
		q += ` AND (sd.shop_name ILIKE ? OR sd.city ILIKE ? OR sd.id = ?)`
		args = append(args, "%"+t+"%", "%"+t+"%", t)
	}
	q += ` ORDER BY sd.shop_name LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	var rows []ShopRow
	if err := s.db.WithContext(ctx).Raw(q, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		st, err := s.compute(ctx, rows[i].ShopID)
		if err != nil {
			return nil, err
		}
		rows[i].Features = st
	}
	if rows == nil {
		rows = []ShopRow{}
	}
	return rows, nil
}
