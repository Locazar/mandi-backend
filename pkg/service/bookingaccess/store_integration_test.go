//go:build integration

package bookingaccess

import (
	"context"
	"os"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`DROP TABLE IF EXISTS booking_shop_access, booking_services, bookings, shop_details CASCADE`,
		`CREATE TABLE shop_details (id varchar(32) primary key, shop_name text, city text)`,
		`CREATE TABLE booking_services (id varchar(32) primary key, shop_id varchar(32))`,
		`CREATE TABLE bookings (id varchar(32) primary key, shop_id varchar(32))`,
		`INSERT INTO shop_details VALUES ('old','Old Salon','Pune'),('new','New Salon','Delhi'),('third','Third Shop','Pune')`,
		`INSERT INTO booking_services VALUES ('s1','old')`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	up, err := os.ReadFile("../../db/migrations/000073_booking_shop_access.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(string(up)).Error; err != nil {
		t.Fatal(err)
	}
	db.Exec(`DROP TABLE IF EXISTS booking_shop_types, booking_appointment_types CASCADE`)
	up2, err := os.ReadFile("../../db/migrations/000074_booking_appointment_types.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(string(up2)).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func TestIntegration_BookingAccess(t *testing.T) {
	db := testDB(t)
	s := New(db)
	ctx := context.Background()

	// The migration keeps shops that already use booking on, and nobody else.
	if !s.Allowed(ctx, "old") {
		t.Error("a shop with existing booking services must stay enabled")
	}
	if s.Allowed(ctx, "new") || s.Allowed(ctx, "third") {
		t.Error("a shop with no booking history is off until the admin enables it")
	}
	if s.Allowed(ctx, "no-such-shop") {
		t.Error("an unknown shop is off")
	}

	// Enabling takes effect straight away, despite the cache.
	if err := s.Set(ctx, "new", true, "admin1"); err != nil {
		t.Fatal(err)
	}
	if !s.Allowed(ctx, "new") {
		t.Error("enabled shop must be allowed")
	}
	if err := s.Set(ctx, "old", false, "admin1"); err != nil {
		t.Fatal(err)
	}
	if s.Allowed(ctx, "old") {
		t.Error("a shop the admin switched off must be off")
	}

	// The admin list: filters, search and counts.
	rows, total, err := s.List(ctx, ListFilter{Status: "allowed"})
	if err != nil || total != 1 || len(rows) != 1 || rows[0].ShopID != "new" {
		t.Errorf("allowed list = %+v total %d err %v", rows, total, err)
	}
	rows, total, _ = s.List(ctx, ListFilter{Status: "not_allowed"})
	if total != 2 {
		t.Errorf("not_allowed total = %d, want 2", total)
	}
	rows, total, _ = s.List(ctx, ListFilter{Search: "pune"})
	if total != 2 {
		t.Errorf("search pune total = %d, want 2", total)
	}
	var old *ShopRow
	all, _, _ := s.List(ctx, ListFilter{})
	for i := range all {
		if all[i].ShopID == "old" {
			old = &all[i]
		}
	}
	if old == nil || old.Services != 1 {
		t.Errorf("old shop row = %+v, want services=1", old)
	}
	if ok, _ := s.ShopExists(ctx, "new"); !ok {
		t.Error("shop exists")
	}
	if ok, _ := s.ShopExists(ctx, "nope"); ok {
		t.Error("shop must not exist")
	}
}

func TestIntegration_AppointmentTypes(t *testing.T) {
	db := testDB(t)
	s := New(db)
	ctx := context.Background()

	cat, err := s.AllTypes(ctx)
	if err != nil || len(cat) != 4 || cat[0].Key != "SALON" || cat[3].Key != "OTHERS" {
		t.Fatalf("catalogue = %+v err %v", cat, err)
	}
	// The migration gave the existing booking shop one kind (no picker for it).
	types, def, _ := s.ShopTypes(ctx, "old")
	if len(types) != 1 || types[0].Key != "OTHERS" || def != "" {
		t.Errorf("existing shop types = %+v default %q", types, def)
	}
	if types, _, _ := s.ShopTypes(ctx, "new"); len(types) != 0 {
		t.Errorf("new shop has no types yet: %+v", types)
	}

	// The admin gives a shop several kinds, in catalogue order.
	if err := s.SetShopTypes(ctx, "new", []string{"restaurant", "SALON", "salon"}, "admin1"); err != nil {
		t.Fatal(err)
	}
	types, _, _ = s.ShopTypes(ctx, "new")
	if len(types) != 2 || types[0].Key != "SALON" || types[1].Key != "RESTAURANT" {
		t.Errorf("types = %+v", types)
	}
	if err := s.SetShopTypes(ctx, "new", []string{"NOPE"}, "admin1"); err != ErrInvalidType {
		t.Errorf("unknown type must be refused, got %v", err)
	}

	// The seller's default: can be set, changed and cleared; only among their kinds.
	if err := s.SetDefaultType(ctx, "new", "salon"); err != nil {
		t.Fatal(err)
	}
	if _, def, _ := s.ShopTypes(ctx, "new"); def != "SALON" {
		t.Errorf("default = %q", def)
	}
	if err := s.SetDefaultType(ctx, "new", "RESTAURANT"); err != nil {
		t.Fatal(err)
	}
	if _, def, _ := s.ShopTypes(ctx, "new"); def != "RESTAURANT" {
		t.Errorf("changed default = %q", def)
	}
	if err := s.SetDefaultType(ctx, "new", "OTHERS"); err != ErrInvalidType {
		t.Errorf("a type the shop doesn't have can't be the default, got %v", err)
	}
	if _, def, _ := s.ShopTypes(ctx, "new"); def != "RESTAURANT" {
		t.Errorf("a refused change must leave the default alone, got %q", def)
	}
	if err := s.SetDefaultType(ctx, "new", ""); err != nil {
		t.Fatal(err)
	}
	if _, def, _ := s.ShopTypes(ctx, "new"); def != "" {
		t.Errorf("cleared default = %q", def)
	}

	// Removing a kind from the shop drops it as the default too.
	_ = s.SetDefaultType(ctx, "new", "SALON")
	_ = s.SetShopTypes(ctx, "new", []string{"RESTAURANT"}, "admin1")
	if _, def, _ := s.ShopTypes(ctx, "new"); def != "" {
		t.Errorf("default for a removed kind must go, got %q", def)
	}
	if !s.HasType(ctx, "new", "RESTAURANT") || s.HasType(ctx, "new", "SALON") {
		t.Error("HasType wrong")
	}
	rows, _, _ := s.List(ctx, ListFilter{Search: "New Salon"})
	if len(rows) != 1 || len(rows[0].Types) != 1 || rows[0].Types[0] != "RESTAURANT" {
		t.Errorf("admin list types = %+v", rows)
	}
}
