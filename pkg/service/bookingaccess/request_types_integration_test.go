//go:build integration

package bookingaccess

import (
	"context"
	"errors"
	"os"
	"testing"
)

// requestTypesDB is testDB plus a tiny Services catalog (Repair: Carpentry,
// Plumbing) and migrations 000091 and 000093 run on it, twice each.
func requestTypesDB(t *testing.T) *Store {
	t.Helper()
	db := testDB(t)
	for _, q := range []string{
		`DROP TABLE IF EXISTS booking_bulk_services, booking_shop_request_types, booking_request_types, sub_categories, categories, departments CASCADE`,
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
	for _, f := range []string{"000091_booking_request_types", "000093_booking_shop_own_request_types", "000094_booking_bulk_services"} {
		up, err := os.ReadFile("../../db/migrations/" + f + ".up.sql")
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if err := db.Exec(string(up)).Error; err != nil {
				t.Fatalf("%s run %d: %v", f, i+1, err)
			}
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
	// Every service is listed, even one without types (so the seller can add
	// their own options there).
	if len(list) != 3 || list[0].SubCategoryID != "sc_carp" || list[1].SubCategoryID != "sc_plumb" ||
		list[2].SubCategoryID != "sc_missing" || list[2].Types == nil || len(list[2].Types) != 0 {
		t.Fatalf("want Carpentry, Plumbing, then an empty entry, got %+v", list)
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

func TestIntegration_OwnRequestOptions(t *testing.T) {
	s := requestTypesDB(t)
	ctx := context.Background()
	db := s.db

	// A service with no admin types: the seller adds their own.
	if err := db.Exec(`INSERT INTO sub_categories (id, department_id, category_id, name) VALUES ('sc_laundry','dept_s','cat_r','Laundry')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.AddOwnOption(ctx, "old", "sc_laundry", "  Wedding   clothes "); err != nil {
		t.Fatal(err)
	}
	if err := s.AddOwnOption(ctx, "old", "sc_laundry", "Hotel linen"); err != nil {
		t.Fatal(err)
	}
	l, err := s.RequestTypes(ctx, "old", []string{"sc_laundry"})
	if err != nil {
		t.Fatal(err)
	}
	got := l[0].Types
	if len(got) != 2 || got[0].Name != "Wedding clothes" || got[1].Name != "Hotel linen" ||
		!got[0].Own || !got[0].Accepted || !got[1].Accepted {
		t.Fatalf("own options wrong: %+v", got)
	}

	// Same name (any case) is refused; another shop may use it.
	if err := s.AddOwnOption(ctx, "old", "sc_laundry", "WEDDING CLOTHES"); !errors.Is(err, ErrOwnOptionExists) {
		t.Fatalf("want ErrOwnOptionExists, got %v", err)
	}
	if err := s.AddOwnOption(ctx, "new", "sc_laundry", "Wedding clothes"); err != nil {
		t.Fatalf("another shop: %v", err)
	}
	// A name matching an admin type of the service is refused.
	if err := s.AddOwnOption(ctx, "old", "sc_carp", "modular kitchen"); !errors.Is(err, ErrOwnOptionExists) {
		t.Fatalf("want ErrOwnOptionExists for admin name, got %v", err)
	}
	if err := s.AddOwnOption(ctx, "old", "sc_laundry", "   "); !errors.Is(err, ErrTypeNameRequired) {
		t.Fatalf("want ErrTypeNameRequired, got %v", err)
	}

	// Other shops never see someone else's options.
	l, _ = s.RequestTypes(ctx, "new", []string{"sc_laundry"})
	if len(l[0].Types) != 1 {
		t.Fatalf("shop new should only see its own option: %+v", l[0].Types)
	}
	// ...and cannot accept them.
	if err := s.SetAcceptedRequestTypes(ctx, "new", "sc_laundry", []string{got[0].ID}); !errors.Is(err, ErrUnknownRequestType) {
		t.Fatalf("accepting another shop's option: want ErrUnknownRequestType, got %v", err)
	}

	// Own options sit after admin types and before Other.
	if err := s.AddOwnOption(ctx, "old", "sc_carp", "Temple woodwork"); err != nil {
		t.Fatal(err)
	}
	l, _ = s.RequestTypes(ctx, "old", []string{"sc_carp"})
	carp := l[0].Types
	if len(carp) != 8 || carp[6].Name != "Temple woodwork" || !carp[6].Own || !carp[7].IsOther {
		t.Fatalf("carpentry order wrong: %+v", carp)
	}

	// Unticking keeps the option; saving ticks works with own options.
	if err := s.SetAcceptedRequestTypes(ctx, "old", "sc_laundry", []string{got[1].ID}); err != nil {
		t.Fatal(err)
	}
	l, _ = s.RequestTypes(ctx, "old", []string{"sc_laundry"})
	if l[0].Types[0].Accepted || !l[0].Types[1].Accepted {
		t.Fatalf("ticks wrong: %+v", l[0].Types)
	}

	// Remove: gone from the list; removing twice is not found; another shop can't remove it.
	if err := s.RemoveOwnOption(ctx, "new", "sc_laundry", got[1].ID); !errors.Is(err, ErrOwnOptionNotFound) {
		t.Fatalf("other shop removing: want ErrOwnOptionNotFound, got %v", err)
	}
	if err := s.RemoveOwnOption(ctx, "old", "sc_laundry", got[1].ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveOwnOption(ctx, "old", "sc_laundry", got[1].ID); !errors.Is(err, ErrOwnOptionNotFound) {
		t.Fatalf("want ErrOwnOptionNotFound, got %v", err)
	}
	l, _ = s.RequestTypes(ctx, "old", []string{"sc_laundry"})
	if len(l[0].Types) != 1 || l[0].Types[0].Name != "Wedding clothes" {
		t.Fatalf("after remove: %+v", l[0].Types)
	}
	// Adding it again brings back the same row, accepted.
	if err := s.AddOwnOption(ctx, "old", "sc_laundry", "hotel linen"); err != nil {
		t.Fatal(err)
	}
	l, _ = s.RequestTypes(ctx, "old", []string{"sc_laundry"})
	if len(l[0].Types) != 2 || l[0].Types[1].ID != got[1].ID || l[0].Types[1].Name != "hotel linen" || !l[0].Types[1].Accepted {
		t.Fatalf("re-add: %+v", l[0].Types)
	}

	// The admin never sees shops' own options.
	adm, err := s.AdminTypes(ctx, "sc_laundry")
	if err != nil || len(adm) != 0 {
		t.Fatalf("admin should see no laundry types: %+v %v", adm, err)
	}
	adm, _ = s.AdminTypes(ctx, "sc_carp")
	if len(adm) != 7 {
		t.Fatalf("admin carpentry types: want 7, got %d", len(adm))
	}
	subs, _ := s.ServiceSubs(ctx)
	for _, sub := range subs {
		if sub.SubCategoryID == "sc_laundry" && sub.ActiveTypes != 0 {
			t.Fatalf("laundry admin count should be 0: %+v", sub)
		}
	}
	// An admin type may share a name with a shop's own option.
	if _, err := s.CreateType(ctx, "sc_laundry", "Wedding clothes"); err != nil {
		t.Fatalf("admin type with a shop option's name: %v", err)
	}
	// Admin rename/reorder can't touch a shop's option.
	n := "Hacked"
	if err := s.UpdateType(ctx, got[0].ID, &n, nil); !errors.Is(err, ErrTypeNotFound) {
		t.Fatalf("admin update of own option: want ErrTypeNotFound, got %v", err)
	}
	if err := s.ReorderTypes(ctx, "sc_laundry", []string{got[0].ID}); !errors.Is(err, ErrTypeNotFound) {
		t.Fatalf("admin reorder of own option: want ErrTypeNotFound, got %v", err)
	}

	// The cap.
	for i := 0; i < maxOwnOptionsPerService; i++ {
		err := s.AddOwnOption(ctx, "cap", "sc_laundry", "Option "+string(rune('A'+i%26))+string(rune('a'+i/26)))
		if err != nil {
			t.Fatalf("option %d: %v", i, err)
		}
	}
	if err := s.AddOwnOption(ctx, "cap", "sc_laundry", "One too many"); !errors.Is(err, ErrOwnOptionsFull) {
		t.Fatalf("want ErrOwnOptionsFull, got %v", err)
	}
}

func TestIntegration_Migration93Down(t *testing.T) {
	s := requestTypesDB(t)
	ctx := context.Background()
	if err := s.AddOwnOption(ctx, "old", "sc_carp", "Temple woodwork"); err != nil {
		t.Fatal(err)
	}
	down, err := os.ReadFile("../../db/migrations/000093_booking_shop_own_request_types.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.db.Exec(string(down)).Error; err != nil {
		t.Fatalf("down: %v", err)
	}
	var n int64
	s.db.Raw(`SELECT COUNT(*) FROM booking_request_types`).Scan(&n)
	if n == 0 {
		t.Fatal("admin types should survive the down migration")
	}
	s.db.Raw(`SELECT COUNT(*) FROM booking_request_types WHERE name = 'Temple woodwork'`).Scan(&n)
	if n != 0 {
		t.Fatal("own options should be removed by the down migration")
	}
}

func TestIntegration_BulkServices(t *testing.T) {
	s := requestTypesDB(t)
	ctx := context.Background()
	db := s.db
	if err := db.Exec(`INSERT INTO departments VALUES ('dept_p','Grocery')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO categories (id, department_id, name) VALUES ('cat_g','dept_p','Staples')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO sub_categories (id, department_id, category_id, name) VALUES
		('sc_rice','dept_p','cat_g','Rice'), ('sc_old','dept_s','cat_r','Retired')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`UPDATE sub_categories SET is_active = FALSE WHERE id = 'sc_old'`).Error; err != nil {
		t.Fatal(err)
	}

	// Only active Services sub-categories take bulk orders.
	for _, sub := range []string{"sc_rice", "sc_old", "sc_nope"} {
		if _, err := s.Bulk(ctx, "old", sub); !errors.Is(err, ErrNotAService) {
			t.Errorf("Bulk(%s): want ErrNotAService, got %v", sub, err)
		}
		if err := s.SetBulk(ctx, "old", sub, true, nil); !errors.Is(err, ErrNotAService) {
			t.Errorf("SetBulk(%s): want ErrNotAService, got %v", sub, err)
		}
	}

	// Never set up: off, nothing accepted, the service's types listed.
	b, err := s.Bulk(ctx, "old", "sc_carp")
	if err != nil || b.Enabled || len(b.Types) != 7 || b.Types[0].Accepted {
		t.Fatalf("fresh: %+v %v", b, err)
	}
	if on, _ := s.BulkEnabledAny(ctx, "old"); on {
		t.Fatal("nothing should be on yet")
	}

	// On with two types.
	if err := s.SetBulk(ctx, "old", "sc_carp", true, []string{b.Types[0].ID, b.Types[1].ID}); err != nil {
		t.Fatal(err)
	}
	b, _ = s.Bulk(ctx, "old", "sc_carp")
	if !b.Enabled || !b.Types[0].Accepted || !b.Types[1].Accepted || b.Types[2].Accepted {
		t.Fatalf("after on: %+v", b)
	}
	if on, _ := s.BulkEnabledAny(ctx, "old"); !on {
		t.Fatal("should be on")
	}
	if on, _ := s.BulkEnabledAny(ctx, "new"); on {
		t.Fatal("another shop is not affected")
	}

	// A bad type id changes nothing, switch included.
	if err := s.SetBulk(ctx, "old", "sc_carp", false, []string{"brt_made_up"}); !errors.Is(err, ErrUnknownRequestType) {
		t.Fatalf("want ErrUnknownRequestType, got %v", err)
	}
	b, _ = s.Bulk(ctx, "old", "sc_carp")
	if !b.Enabled || !b.Types[0].Accepted {
		t.Fatalf("a failed save must change nothing: %+v", b)
	}

	// Off, keeping the ticks.
	if err := s.SetBulk(ctx, "old", "sc_carp", false, []string{b.Types[0].ID, b.Types[1].ID}); err != nil {
		t.Fatal(err)
	}
	b, _ = s.Bulk(ctx, "old", "sc_carp")
	if b.Enabled || !b.Types[0].Accepted || !b.Types[1].Accepted {
		t.Fatalf("after off: %+v", b)
	}
	if on, _ := s.BulkEnabledAny(ctx, "old"); on {
		t.Fatal("should be off")
	}

	// A service with no admin types: own types work through the same switch.
	if err := s.AddOwnOption(ctx, "old", "sc_plumb", "Hotel pipeline work"); err != nil {
		t.Fatal(err)
	}
	b, _ = s.Bulk(ctx, "old", "sc_plumb")
	var own string
	for _, ty := range b.Types {
		if ty.Own {
			own = ty.ID
		}
	}
	if own == "" {
		t.Fatalf("own type missing: %+v", b)
	}
	if err := s.SetBulk(ctx, "old", "sc_plumb", true, []string{own}); err != nil {
		t.Fatal(err)
	}
	b, _ = s.Bulk(ctx, "old", "sc_plumb")
	if !b.Enabled {
		t.Fatalf("plumbing should be on: %+v", b)
	}
}

func TestIntegration_ProductBulk(t *testing.T) {
	s := requestTypesDB(t)
	ctx := context.Background()
	for _, q := range []string{
		`DROP TABLE IF EXISTS product_items, product_bulk_orders`,
		`CREATE TABLE product_items (id varchar(32) primary key, shop_id varchar(32))`,
		`INSERT INTO product_items VALUES ('p1','shop_a'), ('p2','shop_a'), ('p3','shop_b')`,
	} {
		if err := s.db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	up, err := os.ReadFile("../../db/migrations/000099_product_bulk_orders.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // idempotent
		if err := s.db.Exec(string(up)).Error; err != nil {
			t.Fatal(err)
		}
	}
	if on, err := s.ProductBulk(ctx, "shop_a", "p1"); err != nil || on {
		t.Fatalf("default should be off: %v %v", on, err)
	}
	if err := s.SetProductBulk(ctx, "shop_a", "p1", true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetProductBulk(ctx, "shop_a", "p2", true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetProductBulk(ctx, "shop_a", "p2", false); err != nil {
		t.Fatal(err)
	}
	if on, _ := s.ProductBulk(ctx, "shop_a", "p1"); !on {
		t.Fatal("p1 should be on")
	}
	// Another shop's product, or an unknown one, is refused.
	if err := s.SetProductBulk(ctx, "shop_a", "p3", true); !errors.Is(err, ErrProductNotOwned) {
		t.Fatalf("want ErrProductNotOwned, got %v", err)
	}
	if _, err := s.ProductBulk(ctx, "shop_a", "nope"); !errors.Is(err, ErrProductNotOwned) {
		t.Fatalf("want ErrProductNotOwned, got %v", err)
	}
	if !s.ProductBulkAny(ctx, "shop_a") || s.ProductBulkAny(ctx, "shop_b") {
		t.Fatal("ProductBulkAny wrong")
	}
	got, err := s.ProductBulkEnabled(ctx, []string{"p1", "p2", "p3"})
	if err != nil || len(got) != 1 || got[0] != "p1" {
		t.Fatalf("enabled = %v %v", got, err)
	}
	if got, _ := s.ProductBulkEnabled(ctx, nil); len(got) != 0 {
		t.Fatal("empty in, empty out")
	}
}
