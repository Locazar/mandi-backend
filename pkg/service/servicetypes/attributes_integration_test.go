//go:build integration

package servicetypes

import (
	"context"
	"os"
	"strings"
	"testing"

	"gorm.io/gorm"
)

func attrSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Exec(`
	INSERT INTO sub_categories (id, department_id, category_id, name, sort_order) VALUES
		('s_hair','d_srv','c_hair','Hair Care Services',1),
		('s_plumb','d_srv','c_hair','Plumbing Services',2),
		('s_spa','d_srv','c_hair','Spa & Massage',3),
		('s_hair_fashion','d_fash','c_cloth','Hair Care Services',4);
	-- An attribute that already exists (as Repair has in the real catalog) and one an admin made by hand.
	INSERT INTO sub_type_attributes VALUES
		('sta_00560','s_plumb','Inspection Fee','number',false,1),
		('sta_adminmade1','s_hair','Hand made','text',false,1);`).Error; err != nil {
		t.Fatal(err)
	}
}

func count(db *gorm.DB, q string, args ...any) int {
	var n int
	db.Raw(q, args...).Scan(&n)
	return n
}

func TestServiceAttributesMigration(t *testing.T) {
	db := testDB(t)
	attrSchema(t, db)
	up, err := os.ReadFile("../../db/migrations/000088_service_attributes.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	down, _ := os.ReadFile("../../db/migrations/000088_service_attributes.down.sql")

	if err := db.Exec(string(up)).Error; err != nil {
		t.Fatalf("up: %v", err)
	}
	total := count(db, `SELECT COUNT(*) FROM sub_type_attributes`)
	opts := count(db, `SELECT COUNT(*) FROM sub_type_attribute_options`)

	// Hair Care: the admin-made attribute stays, four new ones are added after it.
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attributes WHERE sub_category_id='s_hair'`); n != 1+4 {
		t.Fatalf("hair care attributes: %d", n)
	}
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attribute_options o JOIN sub_type_attributes a ON a.id=o.sub_type_attribute_id
		WHERE a.sub_category_id='s_hair' AND a.field_name='Serves'`); n != 3 {
		t.Fatalf("Serves should have 3 options, got %d", n)
	}
	// Plumbing keeps its one existing attribute exactly once and gains the shared repair ones.
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attributes WHERE sub_category_id='s_plumb' AND field_name='Inspection Fee'`); n != 1 {
		t.Fatalf("Inspection Fee must not be duplicated, got %d", n)
	}
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attributes WHERE sub_category_id='s_plumb'`); n != 1+3 {
		t.Fatalf("plumbing attributes: %d", n)
	}
	// New ones follow the existing sort order, and are optional.
	if n := count(db, `SELECT MIN(sort_order) FROM sub_type_attributes WHERE sub_category_id='s_plumb' AND field_name='Warranty on work'`); n != 2 {
		t.Fatalf("new attributes must come after existing ones, got sort %d", n)
	}
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attributes WHERE id LIKE 'sta\_svcattr\_%' AND is_required`); n != 0 {
		t.Fatalf("seeded attributes must be optional, %d are required", n)
	}
	// Spa & Massage and a same-named sub-category in another department get none.
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attributes WHERE sub_category_id IN ('s_spa','s_hair_fashion')`); n != 0 {
		t.Fatalf("spa and non-service sub-categories must get none, got %d", n)
	}
	// Ids fit the column and carry the marker the down migration relies on.
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attributes WHERE id LIKE 'sta\_svcattr\_%' AND length(id) <= 32`); n != total-2 {
		t.Fatalf("seeded ids: %d of %d", n, total-2)
	}

	// Running it again changes nothing.
	if err := db.Exec(string(up)).Error; err != nil {
		t.Fatalf("second up: %v", err)
	}
	if count(db, `SELECT COUNT(*) FROM sub_type_attributes`) != total || count(db, `SELECT COUNT(*) FROM sub_type_attribute_options`) != opts {
		t.Fatal("a second run must add nothing")
	}

	// The list now carries the questions, in order, with options.
	s := New(db)
	types, err := s.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var hair *Type
	for i := range types {
		if types[i].ID == "s_hair" {
			hair = &types[i]
		}
	}
	if hair == nil || len(hair.Attributes) != 5 || hair.Attributes[0].Name != "Hand made" ||
		hair.Attributes[1].Name != "Serves" || hair.Attributes[1].Type != TypeDropdown ||
		strings.Join(hair.Attributes[1].Options, ",") != "Women,Men,Everyone" {
		t.Fatalf("hair care in the list: %+v", hair)
	}

	// Down removes only what up added.
	if err := db.Exec(string(down)).Error; err != nil {
		t.Fatalf("down: %v", err)
	}
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attributes`); n != 2 {
		t.Fatalf("down must leave the 2 existing attributes, got %d", n)
	}
	if n := count(db, `SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = 'st_test' AND table_name='booking_services' AND column_name='attributes'`); n != 0 {
		t.Fatal("down must drop the attributes column")
	}
}

func TestBuildValues(t *testing.T) {
	defs := []Attribute{
		{Name: "Serves", Type: TypeDropdown, Options: []string{"Women", "Men"}},
		{Name: "Rate", Type: TypeNumber},
		{Name: "Notes", Type: TypeText},
		{Name: "Licence", Type: TypeText, Required: true},
	}
	ok := map[string]any{"Serves": "Women", "Rate": "250", "Notes": "  hello ", "Licence": "L-1", "Ignored": "x"}
	got, err := BuildValues(defs, ok)
	if err != nil || len(got) != 4 || got[0].Name != "Serves" || got[1].Value != float64(250) || got[2].Value != "hello" {
		t.Fatalf("good input: %+v %v", got, err)
	}
	for _, c := range []struct {
		name string
		in   map[string]any
	}{
		{"unknown option", map[string]any{"Serves": "Aliens", "Licence": "x"}},
		{"not a number", map[string]any{"Rate": "abc", "Licence": "x"}},
		{"negative", map[string]any{"Rate": -5, "Licence": "x"}},
		{"too long", map[string]any{"Notes": strings.Repeat("a", MaxTextLen+1), "Licence": "x"}},
		{"missing required", map[string]any{"Serves": "Men"}},
		{"required but blank", map[string]any{"Licence": "   "}},
	} {
		if _, err := BuildValues(defs, c.in); err == nil {
			t.Errorf("%s: expected an error", c.name)
		} else if _, isBad := err.(*BadAttributeError); !isBad {
			t.Errorf("%s: wrong error type %T", c.name, err)
		}
	}
	// Optional answers left blank are simply skipped.
	if got, err := BuildValues(defs, map[string]any{"Serves": "", "Licence": "x"}); err != nil || len(got) != 1 {
		t.Fatalf("blank optional: %+v %v", got, err)
	}
}
