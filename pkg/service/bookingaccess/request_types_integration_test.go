//go:build integration

package bookingaccess

import (
	"context"
	"errors"
	"os"
	"testing"
)

// requestTypesDB is testDB plus a tiny Services catalog (Repair: Carpentry,
// Plumbing) and migration 000091 run on it, twice.
func requestTypesDB(t *testing.T) *Store {
	t.Helper()
	db := testDB(t)
	for _, q := range []string{
		`DROP TABLE IF EXISTS booking_shop_request_types, booking_request_types, sub_categories, categories, departments CASCADE`,
		`CREATE TABLE departments (id varchar(32) primary key, name varchar(50) not null)`,
		`CREATE TABLE categories (id varchar(32) primary key, department_id varchar(32) not null references departments(id),
			name varchar(50) not null, sort_order int not null default 0, is_active boolean not null default true)`,
		`CREATE TABLE sub_categories (id varchar(32) primary key, department_id varchar(32) not null references departments(id),
			category_id varchar(32) not null references categories(id), name varchar(50) not null,
			sort_order int not null default 0, is_active boolean not null default true,
			kind varchar(10) not null default 'product')`,
		`INSERT INTO departments VALUES ('dept_s','Services')`,
		`INSERT INTO categories (id, department_id, name) VALUES ('cat_r','dept_s','Repair')`,
		`INSERT INTO sub_categories (id, department_id, category_id, name) VALUES
			('sc_carp','dept_s','cat_r','Carpentry'), ('sc_plumb','dept_s','cat_r','Plumbing')`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	up, err := os.ReadFile("../../db/migrations/000091_booking_request_types.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := db.Exec(string(up)).Error; err != nil {
			t.Fatalf("migration run %d: %v", i+1, err)
		}
	}
	return New(db)
}

func TestIntegration_RequestTypes(t *testing.T) {
	s := requestTypesDB(t)
	ctx := context.Background()

	list, err := s.RequestTypes(ctx, "old", []string{"sc_carp", "sc_plumb", "sc_missing"})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].SubCategoryID != "sc_carp" || list[1].SubCategoryID != "sc_plumb" {
		t.Fatalf("want Carpentry then Plumbing, got %+v", list)
	}
	carp := list[0].Types
	if len(carp) != 7 || carp[0].Name != "Whole house furniture work" || !carp[6].IsOther {
		t.Fatalf("carpentry types wrong: %+v", carp)
	}
	for _, ty := range carp {
		if ty.Accepted {
			t.Fatalf("nothing should be accepted yet: %+v", ty)
		}
	}

	// Accept two (a duplicate id is ignored).
	if err := s.SetAcceptedRequestTypes(ctx, "old", "sc_carp", []string{carp[0].ID, carp[2].ID, carp[0].ID}); err != nil {
		t.Fatal(err)
	}
	// Another shop's choice is separate.
	if err := s.SetAcceptedRequestTypes(ctx, "new", "sc_carp", []string{carp[1].ID}); err != nil {
		t.Fatal(err)
	}
	// Plumbing is separate too.
	plumb := list[1].Types
	if err := s.SetAcceptedRequestTypes(ctx, "old", "sc_plumb", []string{plumb[0].ID}); err != nil {
		t.Fatal(err)
	}
	accepted := func(shop, sub string) []string {
		t.Helper()
		l, err := s.RequestTypes(ctx, shop, []string{sub})
		if err != nil || len(l) != 1 {
			t.Fatalf("reload %s/%s: %+v %v", shop, sub, l, err)
		}
		var names []string
		for _, ty := range l[0].Types {
			if ty.Accepted {
				names = append(names, ty.Name)
			}
		}
		return names
	}
	if got := accepted("old", "sc_carp"); len(got) != 2 || got[0] != "Whole house furniture work" || got[1] != "Modular kitchen" {
		t.Errorf("old carpentry accepted = %v", got)
	}
	if got := accepted("new", "sc_carp"); len(got) != 1 || got[0] != "New building furniture work" {
		t.Errorf("new carpentry accepted = %v", got)
	}

	// Replace: only the new set remains.
	if err := s.SetAcceptedRequestTypes(ctx, "old", "sc_carp", []string{carp[5].ID}); err != nil {
		t.Fatal(err)
	}
	if got := accepted("old", "sc_carp"); len(got) != 1 || got[0] != "Table & chair hire" {
		t.Errorf("after replace = %v", got)
	}

	// A Plumbing type sent for Carpentry is refused and changes nothing.
	err = s.SetAcceptedRequestTypes(ctx, "old", "sc_carp", []string{carp[0].ID, plumb[1].ID})
	if !errors.Is(err, ErrUnknownRequestType) {
		t.Fatalf("foreign type: want ErrUnknownRequestType, got %v", err)
	}
	if got := accepted("old", "sc_carp"); len(got) != 1 || got[0] != "Table & chair hire" {
		t.Errorf("refused save must not change anything, got %v", got)
	}
	if err := s.SetAcceptedRequestTypes(ctx, "old", "sc_carp", []string{"brt_made_up"}); !errors.Is(err, ErrUnknownRequestType) {
		t.Fatalf("unknown id: want ErrUnknownRequestType, got %v", err)
	}

	// Clear Carpentry: Plumbing stays.
	if err := s.SetAcceptedRequestTypes(ctx, "old", "sc_carp", []string{}); err != nil {
		t.Fatal(err)
	}
	if got := accepted("old", "sc_carp"); len(got) != 0 {
		t.Errorf("after clear = %v", got)
	}
	if got := accepted("old", "sc_plumb"); len(got) != 1 {
		t.Errorf("clearing carpentry touched plumbing: %v", got)
	}

	// No sub-categories → empty list, not nil.
	if l, err := s.RequestTypes(ctx, "old", nil); err != nil || l == nil || len(l) != 0 {
		t.Errorf("empty input: %+v %v", l, err)
	}
}
