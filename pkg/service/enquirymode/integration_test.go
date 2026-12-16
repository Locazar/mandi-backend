//go:build integration

package enquirymode

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func setup(t *testing.T) *gorm.DB {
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
		`DROP TABLE IF EXISTS sub_categories, categories, departments CASCADE`,
		`CREATE TABLE departments (id varchar(32) primary key, name text not null)`,
		`CREATE TABLE categories (id varchar(32) primary key, name text not null, department_id varchar(32))`,
		`CREATE TABLE sub_categories (id varchar(32) primary key, name text not null, category_id varchar(32))`,
		`INSERT INTO departments VALUES ('d_food','Food & Dining'),('d_elec','Electronics')`,
		`INSERT INTO categories VALUES ('c_pizza','Pizza','d_food'),('c_grocery','Grocery','d_food'),('c_phone','Phones','d_elec')`,
		`INSERT INTO sub_categories VALUES ('s_veg','Veg Pizza','c_pizza'),('s_packaged','Packaged','c_grocery')`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	up, err := os.ReadFile("../../db/migrations/000071_enquiry_mode.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(string(up)).Error; err != nil {
		t.Fatalf("migration: %v", err)
	}
	return db
}

func TestIntegration_EnquiryMode_EndToEnd(t *testing.T) {
	db := setup(t)
	ctx := context.Background()
	r := NewWithLoader(dbLoader(db), time.Minute)

	// Nothing flagged: negotiation everywhere (production behaviour today).
	if got := r.ModeFor(ctx, "d_food", "c_pizza", "s_veg"); got != Negotiation {
		t.Fatalf("unflagged = %q", got)
	}

	// Flag Food & Dining; a mixed shop's items resolve per item.
	if err := Set(ctx, db, LevelDepartment, "d_food", StoredAvailabilityOnly); err != nil {
		t.Fatal(err)
	}
	r.Invalidate()
	if got := r.ModeFor(ctx, "d_food", "c_pizza", "s_veg"); got != Availability {
		t.Errorf("food item = %q", got)
	}
	if got := r.ModeFor(ctx, "d_elec", "c_phone", ""); got != Negotiation {
		t.Errorf("non-food item = %q", got)
	}

	// A sub-category opts back out.
	if err := Set(ctx, db, LevelSubCategory, "s_packaged", StoredNegotiation); err != nil {
		t.Fatal(err)
	}
	r.Invalidate()
	if got := r.ModeFor(ctx, "d_food", "c_grocery", "s_packaged"); got != Negotiation {
		t.Errorf("opted-out sub-category = %q", got)
	}
	if got := r.ModeFor(ctx, "d_food", "c_grocery", "other"); got != Availability {
		t.Errorf("rest of the category = %q", got)
	}

	// List shows the explicit rows, with names.
	list, err := List(ctx, db)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list[0].Level != LevelDepartment || list[0].Name != "Food & Dining" || list[0].Mode != StoredAvailabilityOnly {
		t.Errorf("first row = %+v", list[0])
	}

	// Clearing goes back to inheriting.
	if err := Set(ctx, db, LevelSubCategory, "s_packaged", "INHERIT"); err != nil {
		t.Fatal(err)
	}
	r.Invalidate()
	if got := r.ModeFor(ctx, "d_food", "c_grocery", "s_packaged"); got != Availability {
		t.Errorf("after clearing = %q", got)
	}

	// Bad input and unknown rows are refused, nothing changes.
	if err := Set(ctx, db, "shop", "x", StoredAvailabilityOnly); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad level err = %v", err)
	}
	if err := Set(ctx, db, LevelDepartment, "d_food", "SOMETIMES"); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad mode err = %v", err)
	}
	if err := Set(ctx, db, LevelDepartment, "missing", StoredAvailabilityOnly); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown row err = %v", err)
	}
	// The database itself refuses a bad value.
	if err := db.Exec(`UPDATE departments SET enquiry_mode = 'BOGUS' WHERE id = 'd_elec'`).Error; err == nil {
		t.Error("the CHECK constraint should reject an unknown mode")
	}
}
