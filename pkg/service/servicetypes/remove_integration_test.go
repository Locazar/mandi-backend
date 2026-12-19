//go:build integration

package servicetypes

import (
	"context"
	"errors"
	"testing"
)

func TestRemove(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	for _, q := range []string{
		`ALTER TABLE booking_services ADD COLUMN active boolean NOT NULL DEFAULT false`,
		`CREATE TABLE product_items (id varchar(32) primary key, shop_id varchar(32), sub_category_id varchar(32))`,
		`CREATE TABLE bookings (id varchar(32) primary key, service_id varchar(32))`,
		// shopA: Haircut (booked, open), Hair colour (has a product), Shirt (product category).
		`INSERT INTO shop_departments (id, admin_id, shop_id, department_id, category_id, sub_category_id) VALUES
			('l1','adminA','shopA','d_srv','c_hair','s_cut'),
			('l2','adminA','shopA','d_srv','c_hair','s_color'),
			('l3','adminA','shopA','d_fash','c_cloth','s_shirt'),
			('l4','adminB','shopB','d_srv','c_hair','s_cut')`,
		`INSERT INTO booking_services (id, shop_id, sub_category_id, active) VALUES
			('bs1','shopA','s_cut',true), ('bs2','shopB','s_cut',true)`,
		`INSERT INTO bookings VALUES ('bk1','bs1')`,
		`INSERT INTO product_items VALUES ('p1','shopA','s_color')`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(q, err)
		}
	}
	s := New(db)
	count := func(q string, args ...any) int64 {
		var n int64
		if err := db.Raw(q, args...).Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}

	if err := s.Remove(ctx, "shopA", "s_cut"); err != nil {
		t.Fatalf("remove haircut: %v", err)
	}
	if n := count(`SELECT COUNT(*) FROM shop_departments WHERE shop_id='shopA' AND sub_category_id='s_cut'`); n != 0 {
		t.Fatalf("link still there: %d", n)
	}
	var active bool
	db.Raw(`SELECT active FROM booking_services WHERE id='bs1'`).Scan(&active)
	if active {
		t.Fatal("booking service should be switched off")
	}
	if n := count(`SELECT COUNT(*) FROM bookings WHERE service_id='bs1'`); n != 1 {
		t.Fatal("existing booking must be kept")
	}
	// Another shop's same service is untouched.
	db.Raw(`SELECT active FROM booking_services WHERE id='bs2'`).Scan(&active)
	if !active || count(`SELECT COUNT(*) FROM shop_departments WHERE shop_id='shopB'`) != 1 {
		t.Fatal("shopB must be untouched")
	}

	// Removing again reports it is gone.
	if err := s.Remove(ctx, "shopA", "s_cut"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second remove: %v", err)
	}
	// A service with products is refused and left exactly as it was.
	if err := s.Remove(ctx, "shopA", "s_color"); !errors.Is(err, ErrHasProducts) {
		t.Fatalf("with products: %v", err)
	}
	if count(`SELECT COUNT(*) FROM shop_departments WHERE id='l2'`) != 1 {
		t.Fatal("refused remove must keep the link")
	}
	// A product category is never removed through this.
	if err := s.Remove(ctx, "shopA", "s_shirt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("product category: %v", err)
	}
	if count(`SELECT COUNT(*) FROM shop_departments WHERE id='l3'`) != 1 {
		t.Fatal("product category link must stay")
	}

	// Adding it back works and the booking row is reused.
	if err := s.Attach(ctx, "shopA", "s_cut"); err != nil {
		t.Fatalf("re-attach: %v", err)
	}
	if count(`SELECT COUNT(*) FROM booking_services WHERE shop_id='shopA' AND sub_category_id='s_cut'`) != 1 {
		t.Fatal("booking row should be reused, not duplicated")
	}
}
