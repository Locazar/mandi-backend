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

func TestIntegration_AdminRequestTypes(t *testing.T) {
	s := requestTypesDB(t)
	ctx := context.Background()

	subs, err := s.ServiceSubs(ctx)
	// Repair first (sort 0), then the categories 000091 added; Clinic has none.
	if err != nil || len(subs) != 2+27 || subs[0].Name != "Carpentry" || subs[0].ActiveTypes != 7 || subs[0].CategoryName != "Repair" {
		t.Fatalf("subs: %d %v", len(subs), err)
	}
	if last := subs[len(subs)-1]; last.CategoryName != "Clinic & Healthcare" || last.ActiveTypes != 0 {
		t.Errorf("clinic should have no types: %+v", last)
	}

	// Add: trimmed, placed before "Other", which stays last.
	nt, err := s.CreateType(ctx, "sc_carp", "  Bed   making ")
	if err != nil || nt.Name != "Bed making" {
		t.Fatalf("create: %+v %v", nt, err)
	}
	types, _ := s.AdminTypes(ctx, "sc_carp")
	if len(types) != 8 || types[6].Name != "Bed making" || !types[7].IsOther {
		t.Fatalf("order after add: %+v", types)
	}
	if _, err := s.CreateType(ctx, "sc_carp", "bed MAKING"); !errors.Is(err, ErrTypeNameTaken) {
		t.Errorf("duplicate name: %v", err)
	}
	if _, err := s.CreateType(ctx, "sc_carp", "   "); !errors.Is(err, ErrTypeNameRequired) {
		t.Errorf("empty name: %v", err)
	}
	if _, err := s.CreateType(ctx, "nope", "X"); !errors.Is(err, ErrSubNotFound) {
		t.Errorf("unknown sub: %v", err)
	}

	// A shop accepts it; hiding takes it out of the seller list but keeps the tick.
	if err := s.SetAcceptedRequestTypes(ctx, "old", "sc_carp", []string{nt.ID}); err != nil {
		t.Fatal(err)
	}
	off := false
	if err := s.UpdateType(ctx, nt.ID, nil, &off); err != nil {
		t.Fatal(err)
	}
	l, _ := s.RequestTypes(ctx, "old", []string{"sc_carp"})
	for _, ty := range l[0].Types {
		if ty.ID == nt.ID {
			t.Errorf("hidden type still offered to the seller")
		}
	}
	on := true
	if err := s.UpdateType(ctx, nt.ID, nil, &on); err != nil {
		t.Fatal(err)
	}
	l, _ = s.RequestTypes(ctx, "old", []string{"sc_carp"})
	found := false
	for _, ty := range l[0].Types {
		found = found || (ty.ID == nt.ID && ty.Accepted)
	}
	if !found {
		t.Errorf("showing it again should restore the shop's tick")
	}

	// Rename; renaming onto another name is refused.
	name := "Bed & cot making"
	if err := s.UpdateType(ctx, nt.ID, &name, nil); err != nil {
		t.Fatal(err)
	}
	taken := "Modular kitchen"
	if err := s.UpdateType(ctx, nt.ID, &taken, nil); !errors.Is(err, ErrTypeNameTaken) {
		t.Errorf("rename onto existing: %v", err)
	}
	if err := s.UpdateType(ctx, "brt_missing", &name, nil); !errors.Is(err, ErrTypeNotFound) {
		t.Errorf("unknown id: %v", err)
	}

	// Reorder: the new one first.
	types, _ = s.AdminTypes(ctx, "sc_carp")
	ids := []string{nt.ID}
	for _, ty := range types {
		if ty.ID != nt.ID {
			ids = append(ids, ty.ID)
		}
	}
	if err := s.ReorderTypes(ctx, "sc_carp", ids); err != nil {
		t.Fatal(err)
	}
	types, _ = s.AdminTypes(ctx, "sc_carp")
	if types[0].ID != nt.ID || types[0].ShopsAccepted != 1 {
		t.Errorf("after reorder: %+v", types[0])
	}
	// Another sub's id in the list is refused.
	plumb, _ := s.AdminTypes(ctx, "sc_plumb")
	if err := s.ReorderTypes(ctx, "sc_carp", append(ids[:1:1], plumb[0].ID)); !errors.Is(err, ErrTypeNotFound) {
		t.Errorf("foreign id in reorder: %v", err)
	}
}
