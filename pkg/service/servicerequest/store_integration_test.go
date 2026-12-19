//go:build integration

package servicerequest

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// testStore builds a tiny world: two shops, Repair › Carpentry with its 000091
// booking types, and runs 000092 twice, then 000093 and 000094. Admin booking
// access is the opposite of the bulk switch, to show it plays no part.
func testStore(t *testing.T) (*Store, *gorm.DB) {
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
		`DROP TABLE IF EXISTS booking_bulk_services, booking_service_requests, booking_shop_request_types, booking_request_types,
			booking_shop_access, sub_categories, categories, departments, shop_details CASCADE`,
		`CREATE TABLE shop_details (id varchar(32) primary key, shop_name text)`,
		`INSERT INTO shop_details VALUES ('on','Raju Furniture'),('off','Closed Shop')`,
		`CREATE TABLE booking_shop_access (shop_id varchar(32) primary key, allowed boolean not null)`,
		`INSERT INTO booking_shop_access VALUES ('on', false), ('off', true)`,
		`CREATE TABLE departments (id varchar(32) primary key, name varchar(50) not null)`,
		`CREATE TABLE categories (id varchar(32) primary key, department_id varchar(32) not null, name varchar(50) not null,
			sort_order int not null default 0, is_active boolean not null default true)`,
		`CREATE TABLE sub_categories (id varchar(32) primary key, department_id varchar(32) not null, category_id varchar(32) not null,
			name varchar(50) not null, sort_order int not null default 0, is_active boolean not null default true,
			kind varchar(10) not null default 'product')`,
		`INSERT INTO departments VALUES ('d','Services')`,
		`INSERT INTO categories (id, department_id, name) VALUES ('c','d','Repair')`,
		`INSERT INTO sub_categories (id, department_id, category_id, name) VALUES ('carp','d','c','Carpentry')`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, f := range []string{"000091_booking_request_types", "000092_booking_service_requests", "000092_booking_service_requests", "000093_booking_shop_own_request_types", "000094_booking_bulk_services", "000094_booking_bulk_services"} {
		up, err := os.ReadFile("../../db/migrations/" + f + ".up.sql")
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Exec(string(up)).Error; err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	return New(db), db
}

func typeID(t *testing.T, db *gorm.DB, name string) string {
	t.Helper()
	var id string
	if err := db.Raw(`SELECT id FROM booking_request_types WHERE name = ? AND sub_category_id = 'carp'`, name).Scan(&id).Error; err != nil || id == "" {
		t.Fatalf("type %q: %v", name, err)
	}
	return id
}

func TestIntegration_ServiceRequests(t *testing.T) {
	s, db := testStore(t)
	ctx := context.Background()
	whole := typeID(t, db, "Whole house furniture work")
	kitchen := typeID(t, db, "Modular kitchen")
	for _, q := range []string{
		`INSERT INTO booking_shop_request_types (shop_id, request_type_id) VALUES ('on', '` + whole + `'), ('off', '` + whole + `')`,
		// Bulk orders on for 'on'; switched off for 'off' (ticks kept).
		`INSERT INTO booking_bulk_services (shop_id, sub_category_id, enabled) VALUES ('on', 'carp', true), ('off', 'carp', false)`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}

	// Offered: only the ticked type, only where bulk orders are switched on.
	off, err := s.Offered(ctx, "on")
	if err != nil || len(off) != 1 || off[0].ServiceName != "Carpentry" || off[0].CategoryName != "Repair" ||
		len(off[0].Types) != 1 || off[0].Types[0].ID != whole {
		t.Fatalf("offered: %+v %v", off, err)
	}
	if o, _ := s.Offered(ctx, "off"); len(o) != 0 {
		t.Errorf("shop with bulk orders off must offer nothing: %+v", o)
	}

	today := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	in := CreateInput{
		ShopID: "on", RequestTypeID: whole, CustomerID: "usr_1", CustomerName: "Asha", CustomerPhone: "9876543210",
		PreferredDate: today.AddDate(0, 0, 2), Today: today, TimeWindow: "Morning",
		Details: "  3 BHK, wardrobes and beds  ", ExpiryHours: 48,
	}

	// Validation.
	bad := []struct {
		name string
		mut  func(*CreateInput)
		want error
	}{
		{"type not ticked", func(i *CreateInput) { i.RequestTypeID = kitchen }, ErrTypeNotOffered},
		{"shop bulk orders off", func(i *CreateInput) { i.ShopID = "off" }, ErrTypeNotOffered},
		{"past date", func(i *CreateInput) { i.PreferredDate = today.AddDate(0, 0, -1) }, ErrInvalidDate},
		{"too far", func(i *CreateInput) { i.PreferredDate = today.AddDate(2, 0, 0) }, ErrInvalidDate},
		{"bad window", func(i *CreateInput) { i.TimeWindow = "midnight" }, ErrInvalidWindow},
		{"no details", func(i *CreateInput) { i.Details = "   " }, ErrDetailsRequired},
	}
	for _, b := range bad {
		c := in
		b.mut(&c)
		if _, _, err := s.Create(ctx, c); !errors.Is(err, b.want) {
			t.Errorf("%s: want %v, got %v", b.name, b.want, err)
		}
	}

	r, created, err := s.Create(ctx, in)
	if err != nil || !created {
		t.Fatalf("create: %+v %v %v", r, created, err)
	}
	if r.Status != StatusPending || r.ShopName != "Raju Furniture" || r.ServiceName != "Carpentry" ||
		r.TypeName != "Whole house furniture work" || r.TimeWindow != "morning" ||
		r.Details != "3 BHK, wardrobes and beds" || r.PreferredDate != "2026-12-21" {
		t.Errorf("created row wrong: %+v", r)
	}
	if d := r.ExpiresAt.Sub(r.CreatedAt); d < 47*time.Hour || d > 49*time.Hour {
		t.Errorf("expiry should be ~48h after creation, got %v", d)
	}

	// A double tap returns the same request.
	r2, created, err := s.Create(ctx, in)
	if err != nil || created || r2.ID != r.ID {
		t.Fatalf("repeat: %+v created=%v %v", r2, created, err)
	}

	// Seller sees it; the customer sees it.
	list, _ := s.ListForShop(ctx, ListFilter{ShopID: "on", Status: "open"})
	if len(list) != 1 || list[0].CustomerPhone != "9876543210" {
		t.Errorf("shop list: %+v", list)
	}
	if n, _ := s.PendingCount(ctx, "on"); n != 1 {
		t.Errorf("pending = %d", n)
	}
	mine, _ := s.ListForCustomer(ctx, "usr_1", 0)
	if len(mine) != 1 {
		t.Errorf("customer list: %+v", mine)
	}

	// Another shop can't answer it; the right shop can, once.
	if _, err := s.Decide(ctx, "off", r.ID, true, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("other shop deciding: %v", err)
	}
	acc, err := s.Decide(ctx, "on", r.ID, true, "  Will call at 11  ")
	if err != nil || acc.Status != StatusAccepted || acc.SellerNote != "Will call at 11" || acc.DecidedAt == nil {
		t.Fatalf("accept: %+v %v", acc, err)
	}
	if _, err := s.Decide(ctx, "on", r.ID, false, ""); !errors.Is(err, ErrNotPending) {
		t.Errorf("second answer: %v", err)
	}
	if _, err := s.Cancel(ctx, "usr_1", r.ID); !errors.Is(err, ErrNotPending) {
		t.Errorf("cancelling an accepted request: %v", err)
	}

	// The customer cancels a new one; another customer can't.
	in.PreferredDate = today.AddDate(0, 0, 3)
	r3, _, err := s.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cancel(ctx, "usr_2", r3.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone else cancelling: %v", err)
	}
	if c, err := s.Cancel(ctx, "usr_1", r3.ID); err != nil || c.Status != StatusCancelled {
		t.Errorf("cancel: %+v %v", c, err)
	}

	// Expiry: an overdue request expires once and can't be answered.
	in.PreferredDate = today.AddDate(0, 0, 4)
	r4, _, err := s.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`UPDATE booking_service_requests SET expires_at = NOW() - INTERVAL '1 minute' WHERE id = ?`, r4.ID)
	if _, err := s.Decide(ctx, "on", r4.ID, true, ""); !errors.Is(err, ErrNotPending) {
		t.Errorf("answering an overdue request: %v", err)
	}
	exp, err := s.ExpireDue(ctx)
	if err != nil || len(exp) != 1 || exp[0].ID != r4.ID || exp[0].Status != StatusExpired || exp[0].CustomerID != "usr_1" {
		t.Fatalf("expire: %+v %v", exp, err)
	}
	if again, _ := s.ExpireDue(ctx); len(again) != 0 {
		t.Errorf("expired twice: %+v", again)
	}

	// Daily limit.
	for i := 5; ; i++ {
		in.PreferredDate = today.AddDate(0, 0, i)
		_, _, err := s.Create(ctx, in)
		if errors.Is(err, ErrTooMany) {
			var n int64
			db.Raw(`SELECT COUNT(*) FROM booking_service_requests WHERE customer_id = 'usr_1'`).Scan(&n)
			if n != MaxPerCustomerPerDay {
				t.Errorf("limit hit at %d requests, want %d", n, MaxPerCustomerPerDay)
			}
			break
		}
		if err != nil || i > 40 {
			t.Fatalf("filling up: %v (i=%d)", err, i)
		}
	}
}

func TestIntegration_BulkByShops(t *testing.T) {
	s, db := testStore(t)
	ctx := context.Background()
	whole := typeID(t, db, "Whole house furniture work")
	for _, q := range []string{
		`INSERT INTO shop_details VALUES ('noticks','No Ticks')`,
		`INSERT INTO booking_shop_request_types (shop_id, request_type_id) VALUES ('on', '` + whole + `'), ('off', '` + whole + `')`,
		// 'on' switched on with a tick; 'off' switched off; 'noticks' on but nothing ticked.
		`INSERT INTO booking_bulk_services (shop_id, sub_category_id, enabled) VALUES ('on','carp',true), ('off','carp',false), ('noticks','carp',true)`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.BulkByShops(ctx, []string{"on", "off", "noticks", "missing"})
	if err != nil || len(got) != 1 || got[0].ShopID != "on" || got[0].SubCategoryID != "carp" {
		t.Fatalf("bulk refs: %+v %v", got, err)
	}
	if got, err := s.BulkByShops(ctx, nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty input must give an empty list: %+v %v", got, err)
	}
	// A retired type no longer counts.
	if err := db.Exec(`UPDATE booking_request_types SET active = false WHERE id = ?`, whole).Error; err != nil {
		t.Fatal(err)
	}
	if got, _ := s.BulkByShops(ctx, []string{"on"}); len(got) != 0 {
		t.Errorf("inactive type must hide the service: %+v", got)
	}
}
