//go:build integration

package shopfeatures

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func testDB(t *testing.T) *gorm.DB {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS shop_details (id varchar(32) primary key, admin_id varchar(32), shop_name text, city text)`,
		`ALTER TABLE shop_details ADD COLUMN IF NOT EXISTS admin_id varchar(32)`,
		`CREATE TABLE IF NOT EXISTS subscription_plans (id varchar(32) primary key, name text)`,
		`CREATE TABLE IF NOT EXISTS user_subscriptions (id varchar(32) primary key, user_id varchar(32), plan_id varchar(32), is_active boolean, start_date timestamptz, end_date timestamptz)`,
		`CREATE TABLE IF NOT EXISTS booking_shop_types (shop_id varchar(32) NOT NULL, type_key varchar(40) NOT NULL, is_default boolean NOT NULL DEFAULT FALSE, updated_by varchar(64) NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT NOW(), PRIMARY KEY (shop_id, type_key))`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	down, _ := os.ReadFile("../../db/migrations/000082_shop_features.down.sql")
	up, err := os.ReadFile("../../db/migrations/000082_shop_features.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(string(down))
	if err := db.Exec(string(up)).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

type fx struct {
	s                 *Store
	db                *gorm.DB
	shop, admin, plan string
}

func setup(t *testing.T) fx {
	db := testDB(t)
	n := time.Now().UnixNano()
	f := fx{s: New(db), db: db, shop: fmt.Sprintf("shp%d", n), admin: fmt.Sprintf("adm%d", n), plan: fmt.Sprintf("pln%d", n)}
	db.Exec(`INSERT INTO shop_details (id, admin_id, shop_name, city) VALUES (?,?,?,?)`, f.shop, f.admin, "Spice Hub", "Jaipur")
	db.Exec(`INSERT INTO subscription_plans (id, name) VALUES (?,?)`, f.plan, "Gold")
	// Spice Hub is a restaurant.
	db.Exec(`INSERT INTO booking_shop_types (shop_id, type_key) VALUES (?, 'RESTAURANT')`, f.shop)
	return f
}

func (f fx) subscribe(t *testing.T, active bool, from, to time.Time) {
	if err := f.db.Exec(`INSERT INTO user_subscriptions (id, user_id, plan_id, is_active, start_date, end_date) VALUES (?,?,?,?,?,?)`,
		fmt.Sprintf("us%d", time.Now().UnixNano()), f.admin, f.plan, active, from, to).Error; err != nil {
		t.Fatal(err)
	}
}

func on(b bool) *bool { return &b }

func TestFeatures_OffByDefault(t *testing.T) {
	f := setup(t)
	for _, ft := range Catalog {
		if f.s.Enabled(context.Background(), f.shop, ft.Key) {
			t.Fatalf("%s is on for a shop with no plan and no override", ft.Key)
		}
	}
}

func TestFeatures_PlanGrantsOnlyWhileTheSubscriptionIsActive(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if err := f.s.SetPlanFeatures(ctx, f.plan, []string{TableReviews, TableBilling}); err != nil {
		t.Fatal(err)
	}
	// Expired subscription: nothing.
	f.subscribe(t, true, time.Now().AddDate(0, -2, 0), time.Now().AddDate(0, -1, 0))
	f.s.forget(f.shop)
	if f.s.Enabled(ctx, f.shop, TableReviews) {
		t.Fatal("an expired subscription still grants the feature")
	}
	// Active one: the plan's features, and only those.
	f.subscribe(t, true, time.Now().AddDate(0, 0, -1), time.Now().AddDate(0, 1, 0))
	f.s.forget(f.shop)
	st, _ := f.s.Effective(ctx, f.shop)
	if !st[TableReviews].Enabled || st[TableReviews].Source != "plan" || !st[TableBilling].Enabled {
		t.Fatalf("plan features = %+v", st)
	}
	if st[TableBooking].Enabled || st[ServicePhotos].Enabled {
		t.Fatalf("features outside the plan are on: %+v", st)
	}
}

func TestFeatures_AdminOverrideBeatsThePlanBothWays(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.s.SetPlanFeatures(ctx, f.plan, []string{TableReviews})
	f.subscribe(t, true, time.Now().AddDate(0, 0, -1), time.Now().AddDate(0, 1, 0))
	f.s.forget(f.shop)
	// Plan says yes; admin says no for this shop.
	f.s.SetOverride(ctx, f.shop, TableReviews, on(false), "admin1")
	if f.s.Enabled(ctx, f.shop, TableReviews) {
		t.Fatal("admin Off did not beat the plan")
	}
	// Plan says no; admin says yes.
	f.s.SetOverride(ctx, f.shop, ServicePhotos, on(true), "admin1")
	st, _ := f.s.Effective(ctx, f.shop)
	if !st[ServicePhotos].Enabled || st[ServicePhotos].Source != "admin" || st[ServicePhotos].Override == nil {
		t.Fatalf("admin On = %+v", st[ServicePhotos])
	}
	// Clearing the override goes back to following the plan.
	f.s.SetOverride(ctx, f.shop, TableReviews, nil, "admin1")
	if !f.s.Enabled(ctx, f.shop, TableReviews) {
		t.Fatal("clearing the override did not restore the plan's answer")
	}
}

func TestFeatures_ChangesTakeEffectAtOnce(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if f.s.Enabled(ctx, f.shop, TableBilling) {
		t.Fatal("on before being granted")
	}
	f.s.SetOverride(ctx, f.shop, TableBilling, on(true), "a")
	if !f.s.Enabled(ctx, f.shop, TableBilling) {
		t.Fatal("a grant was hidden by the cache")
	}
	f.s.SetOverride(ctx, f.shop, TableBilling, on(false), "a")
	if f.s.Enabled(ctx, f.shop, TableBilling) {
		t.Fatal("a revoke was hidden by the cache")
	}
	// Editing a plan reaches shops already cached.
	f.subscribe(t, true, time.Now().AddDate(0, 0, -1), time.Now().AddDate(0, 1, 0))
	f.s.SetOverride(ctx, f.shop, TableBilling, nil, "a")
	f.s.Enabled(ctx, f.shop, TableBilling)
	f.s.SetPlanFeatures(ctx, f.plan, []string{TableBilling})
	if !f.s.Enabled(ctx, f.shop, TableBilling) {
		t.Fatal("adding a feature to the plan did not reach a cached shop")
	}
	f.s.SetPlanFeatures(ctx, f.plan, nil)
	if f.s.Enabled(ctx, f.shop, TableBilling) {
		t.Fatal("removing a feature from the plan did not reach a cached shop")
	}
}

func TestFeatures_UnknownKeysAndPlansAreRefused(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if err := f.s.SetOverride(ctx, f.shop, "made_up", on(true), "a"); err != ErrUnknownFeature {
		t.Fatalf("override: %v", err)
	}
	if err := f.s.SetPlanFeatures(ctx, f.plan, []string{"made_up"}); err != ErrUnknownFeature {
		t.Fatalf("plan: %v", err)
	}
	if err := f.s.SetPlanFeatures(ctx, "no-such-plan", []string{TableReviews}); err == nil {
		t.Fatal("a missing plan was accepted")
	}
	if f.s.Enabled(ctx, f.shop, "made_up") || f.s.Enabled(ctx, "", TableReviews) {
		t.Fatal("unknown key or shop answered yes")
	}
}

func TestFeatures_ListShopsShowsPlanAndStates(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.subscribe(t, true, time.Now().AddDate(0, 0, -1), time.Now().AddDate(0, 1, 0))
	f.s.SetOverride(ctx, f.shop, TableBooking, on(true), "a")
	rows, err := f.s.ListShops(ctx, f.shop, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	var row *ShopRow
	for i := range rows {
		if rows[i].ShopID == f.shop {
			row = &rows[i]
		}
	}
	if row == nil || row.Plan != "Gold" || row.Status != "active" || !row.Features[TableBooking].Enabled {
		t.Fatalf("row = %+v", row)
	}
}

func TestMigration_ExistingShopsKeepTheirFeatures(t *testing.T) {
	db := testDB(t)
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS table_booking_shop_access (shop_id varchar(32) primary key, allowed boolean)`,
		`CREATE TABLE IF NOT EXISTS booking_shop_access (shop_id varchar(32) primary key, allowed boolean)`,
	} {
		db.Exec(q)
	}
	n := time.Now().UnixNano()
	a, b := fmt.Sprintf("old-on-%d", n), fmt.Sprintf("old-off-%d", n)
	db.Exec(`INSERT INTO table_booking_shop_access VALUES (?,TRUE),(?,FALSE)`, a, b)
	db.Exec(`INSERT INTO booking_shop_access VALUES (?,TRUE)`, a)
	down, _ := os.ReadFile("../../db/migrations/000082_shop_features.down.sql")
	up, _ := os.ReadFile("../../db/migrations/000082_shop_features.up.sql")
	db.Exec(string(down))
	if err := db.Exec(string(up)).Error; err != nil {
		t.Fatal(err)
	}
	s := New(db)
	ctx := context.Background()
	for _, k := range []string{TableBooking, TableBilling, TableReviews, TableWalkInReserve, ServicePhotos} {
		if !s.Enabled(ctx, a, k) {
			t.Errorf("a shop that had table booking and appointments lost %s", k)
		}
		if k != ServicePhotos && s.Enabled(ctx, b, k) {
			t.Errorf("a shop that had table booking switched off gained %s", k)
		}
	}
}

func TestFeatures_PlanGivesTableFeaturesOnlyToRestaurants(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	// Raju Furniture: same plan, but only the Salon type.
	furniture := f.shop + "f"
	f.db.Exec(`INSERT INTO shop_details (id, admin_id, shop_name, city) VALUES (?,?,?,?)`, furniture, f.admin+"f", "Raju Furniture", "Jaipur")
	f.db.Exec(`INSERT INTO booking_shop_types (shop_id, type_key) VALUES (?, 'SALON')`, furniture)
	f.db.Exec(`INSERT INTO user_subscriptions (id, user_id, plan_id, is_active, start_date, end_date) VALUES (?,?,?,?,?,?)`,
		fmt.Sprintf("us%df", time.Now().UnixNano()), f.admin+"f", f.plan, true, time.Now().AddDate(0, 0, -1), time.Now().AddDate(0, 1, 0))
	f.subscribe(t, true, time.Now().AddDate(0, 0, -1), time.Now().AddDate(0, 1, 0))
	if err := f.s.SetPlanFeatures(ctx, f.plan, []string{TableBooking, TableReviews, ServicePhotos, WalkInStaff}); err != nil {
		t.Fatal(err)
	}

	st, _ := f.s.Effective(ctx, furniture)
	if st[TableBooking].Enabled || st[TableReviews].Enabled {
		t.Fatalf("a non-restaurant got table features from the plan: %+v", st)
	}
	if !st[TableBooking].NotRestaurant {
		t.Fatalf("the admin is not told why: %+v", st[TableBooking])
	}
	if !st[ServicePhotos].Enabled || !st[WalkInStaff].Enabled {
		t.Fatalf("non-table plan features must still apply: %+v", st)
	}
	// The restaurant on the same plan keeps them.
	if !f.s.Enabled(ctx, f.shop, TableBooking) {
		t.Fatal("the restaurant lost table booking")
	}
	// The admin can still switch it on for any shop.
	f.s.SetOverride(ctx, furniture, TableBooking, on(true), "admin1")
	if !f.s.Enabled(ctx, furniture, TableBooking) {
		t.Fatal("an admin On must apply to any shop")
	}
	// Giving the shop the Restaurant type lets the plan apply.
	f.s.SetOverride(ctx, furniture, TableBooking, nil, "admin1")
	f.db.Exec(`INSERT INTO booking_shop_types (shop_id, type_key) VALUES (?, 'RESTAURANT')`, furniture)
	f.s.forget(furniture)
	if !f.s.Enabled(ctx, furniture, TableBooking) {
		t.Fatal("a shop given the Restaurant type should get the plan's table booking")
	}
}
