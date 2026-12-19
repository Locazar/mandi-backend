//go:build integration

package servicetypes

import (
	"fmt"
	"os"
	"testing"
)

// catalog91 is what migration 000091 adds to the Services department.
var catalog91 = [][2]string{
	{"Photography", "Wedding Photography"}, {"Photography", "Event Photography"},
	{"Photography", "Portrait & Studio"}, {"Photography", "Product & Commercial"},
	{"Photography", "Videography & Drone"},
	{"Halwai", "Wedding Halwai"}, {"Halwai", "Function Halwai"}, {"Halwai", "Sweets Order"}, {"Halwai", "Live Counters"},
	{"Catering", "Wedding Catering"}, {"Catering", "Party Catering"}, {"Catering", "Corporate Catering"},
	{"Catering", "Outdoor & Bhandara"},
	{"Painting", "Interior Painting"}, {"Painting", "Exterior Painting"}, {"Painting", "Wood & Metal Polish"},
	{"Painting", "Waterproofing"},
	{"Tailor", "Ladies Tailor"}, {"Tailor", "Gents Tailor"}, {"Tailor", "Bridal & Designer"}, {"Tailor", "Uniform & Bulk"},
	{"Clinic & Healthcare", "General Physician"}, {"Clinic & Healthcare", "Dentist"},
	{"Clinic & Healthcare", "Child Specialist"}, {"Clinic & Healthcare", "Skin Specialist"},
	{"Clinic & Healthcare", "Physiotherapy"}, {"Clinic & Healthcare", "Pathology Lab"},
}

func TestServiceAttributesRemainingMigration(t *testing.T) {
	db := testDB(t)
	db.Exec(`DELETE FROM sub_type_attribute_options`)
	db.Exec(`DELETE FROM sub_type_attributes`)
	db.Exec(`DELETE FROM sub_categories`)
	db.Exec(`DELETE FROM categories`)
	all := append(append([][2]string{}, liveCatalog...), catalog91...)
	cats := map[string]string{}
	for i, p := range all {
		cid, ok := cats[p[0]]
		if !ok {
			cid = fmt.Sprintf("c%d", len(cats))
			cats[p[0]] = cid
			db.Exec(`INSERT INTO categories VALUES (?, ?, ?)`, cid, p[0], len(cats))
		}
		db.Exec(`INSERT INTO sub_categories (id, department_id, category_id, name, sort_order) VALUES (?, 'd_srv', ?, ?, ?)`,
			fmt.Sprintf("s%d", i), cid, p[1], i)
	}
	idOf := func(cat, sub string) string {
		var id string
		db.Raw(`SELECT sc.id FROM sub_categories sc JOIN categories c ON c.id = sc.category_id
			WHERE sc.department_id = 'd_srv' AND c.name = ? AND sc.name = ?`, cat, sub).Scan(&id)
		return id
	}
	qs := func(cat, sub string) int {
		return count(db, `SELECT COUNT(*) FROM sub_type_attributes WHERE sub_category_id = ?`, idOf(cat, sub))
	}
	// The admin already gave Dentist one question by hand: it must be left as it is.
	dentist := idOf("Clinic & Healthcare", "Dentist")
	db.Exec(`INSERT INTO sub_type_attributes VALUES ('sta_admin_1', ?, 'Clinic timings', 'text', false, 1)`, dentist)

	db.Exec(`ALTER TABLE booking_services ADD COLUMN IF NOT EXISTS attributes jsonb NOT NULL DEFAULT '[]'::jsonb`)
	for _, f := range []string{"000088_service_attributes", "000089_service_attributes_live_names"} {
		up, _ := os.ReadFile("../../db/migrations/" + f + ".up.sql")
		if err := db.Exec(string(up)).Error; err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	before := count(db, `SELECT COUNT(*) FROM sub_type_attributes`)
	delivery := count(db, `SELECT COUNT(*) FROM sub_type_attributes a JOIN sub_categories sc ON sc.id = a.sub_category_id
		JOIN categories c ON c.id = sc.category_id WHERE c.name = 'Delivery'`)
	up95, err := os.ReadFile("../../db/migrations/000095_service_attributes_remaining.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	down95, _ := os.ReadFile("../../db/migrations/000095_service_attributes_remaining.down.sql")
	if err := db.Exec(string(up95)).Error; err != nil {
		t.Fatalf("95: %v", err)
	}
	after := count(db, `SELECT COUNT(*) FROM sub_type_attributes`)

	// Every bookable Services sub-category now has questions, except the ones left out on purpose.
	skip := map[[2]string]bool{
		{"Beauty", "Spa & Massage"}: true, {"Restaurant", "Restaurant"}: true,
		{"Eye", "Sun Glasses"}: true, {"Eye", "Women Sunglasses"}: true,
	}
	for _, p := range all {
		n := qs(p[0], p[1])
		switch {
		case skip[p] && n != 0:
			t.Errorf("%v must stay without questions, got %d", p, n)
		case !skip[p] && n == 0:
			t.Errorf("%v still has no questions", p)
		}
	}
	// Delivery is untouched.
	if got := count(db, `SELECT COUNT(*) FROM sub_type_attributes a JOIN sub_categories sc ON sc.id = a.sub_category_id
		JOIN categories c ON c.id = sc.category_id WHERE c.name = 'Delivery'`); got != delivery {
		t.Errorf("Delivery changed: %d -> %d", delivery, got)
	}
	// A sub-category that already had a question is skipped entirely.
	if got := qs("Clinic & Healthcare", "Dentist"); got != 1 {
		t.Errorf("Dentist had one question by hand, now %d", got)
	}
	// Spot checks.
	if got := qs("Tailor", "Ladies Tailor"); got != 7 {
		t.Errorf("Ladies Tailor: %d, want 7", got)
	}
	if got := count(db, `SELECT COUNT(*) FROM sub_type_attribute_options o JOIN sub_type_attributes a ON a.id = o.sub_type_attribute_id
		WHERE a.sub_category_id = ? AND a.field_name = 'Paint brands'`, idOf("Painting", "Interior Painting")); got != 5 {
		t.Errorf("Paint brands options: %d, want 5", got)
	}
	// Only 95's rows changed; none mention delivery; all optional; ids fit.
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attributes WHERE id LIKE 'sta\_svcat3\_%' AND (is_required OR length(id) > 32 OR LOWER(field_name) LIKE '%deliver%')`); n != 0 {
		t.Errorf("%d new questions are required, mention delivery or have a long id", n)
	}
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attribute_options WHERE length(id) > 32`); n != 0 {
		t.Errorf("%d option ids too long", n)
	}
	if n := count(db, `SELECT COUNT(*) FROM (SELECT sub_category_id, LOWER(TRIM(field_name)) FROM sub_type_attributes
		GROUP BY 1, 2 HAVING COUNT(*) > 1) x`); n != 0 {
		t.Errorf("%d duplicated question names", n)
	}

	// Running it again adds nothing.
	if err := db.Exec(string(up95)).Error; err != nil {
		t.Fatalf("second 95: %v", err)
	}
	if got := count(db, `SELECT COUNT(*) FROM sub_type_attributes`); got != after {
		t.Fatalf("a second run changed the count: %d -> %d", after, got)
	}
	// Down removes only what 95 added.
	if err := db.Exec(string(down95)).Error; err != nil {
		t.Fatalf("down 95: %v", err)
	}
	if got := count(db, `SELECT COUNT(*) FROM sub_type_attributes`); got != before {
		t.Fatalf("down must return to the state before 95: %d, want %d", got, before)
	}
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attribute_options WHERE id LIKE 'stao\_svcop3\_%'`); n != 0 {
		t.Fatalf("down left %d options", n)
	}
	t.Logf("95 added %d questions", after-before)
}
