//go:build integration

package servicetypes

import (
	"fmt"
	"os"
	"testing"
)

// liveCatalog is the production Services department as it was listed on
// 2026-12-18: category and sub-category names exactly as they are stored.
var liveCatalog = [][2]string{
	{"Beauty", "Hair Care"},
	{"Beauty", "Makeup"},
	{"Beauty", "Manicure & Pedicure"},
	{"Beauty", "Salon"},
	{"Beauty", "Skin Care"},
	{"Beauty", "Spa & Massage"},
	{"Delivery", "Bulk Parcel"},
	{"Delivery", "Electronics"},
	{"Delivery", "Furniture"},
	{"Delivery", "Grocery"},
	{"Delivery", "Medicine"},
	{"Delivery", "Same-Day"},
	{"Essentials", "Car Washing"},
	{"Essentials", "Courier & Logistics"},
	{"Essentials", "Laundry"},
	{"Essentials", "Office"},
	{"Essentials", "Stationery"},
	{"Essentials", "Travel"},
	{"Eye", "Spectacles"},
	{"Eye", "Sun Glasses"},
	{"Eye", "Testing Labs"},
	{"Eye", "Women Sunglasses"},
	{"Home", "AC & Cooler"},
	{"Home", "Cleaning"},
	{"Home", "Deep Cleaning"},
	{"Home", "Gas Cylinder"},
	{"Home", "Pest Control"},
	{"Home", "Water tanker"},
	{"Professional", "Digital Marketing"},
	{"Professional", "Event Planning"},
	{"Professional", "Financial"},
	{"Professional", "Home Decor"},
	{"Professional", "Legal Consultation"},
	{"Professional", "Photography"},
	{"Professional", "Tutoring & Training"},
	{"Repair", "Appliance"},
	{"Repair", "Automobile"},
	{"Repair", "Bicycle"},
	{"Repair", "Carpentry"},
	{"Repair", "Electrical"},
	{"Repair", "Electronics"},
	{"Repair", "Home Civil"},
	{"Repair", "Plumbing"},
	{"Restaurant", "Bakery"},
	{"Restaurant", "Catering Services"},
	{"Restaurant", "Cloud Kitchen Orders"},
	{"Restaurant", "Restaurant"},
	{"Restaurant", "Sweet Shop"},
	{"Restaurant", "Tiffin Services"},
	{"Services & SIMs", "Airtel"},
	{"Services & SIMs", "BSNL"},
	{"Services & SIMs", "Jio"},
	{"Services & SIMs", "Vodafone"},
	{"Solar & Battries", "Battery"},
	{"Solar & Battries", "Hybrid Inverter"},
	{"Solar & Battries", "Micro Inverter"},
	{"Solar & Battries", "Off-Grid Inverter"},
	{"Solar & Battries", "Single Inverter"},
	{"Solar & Battries", "Solar Plates"},
	{"Solar & Battries", "Vehicle Battery"},
	{"Tour & Travel", "Adventure"},
	{"Tour & Travel", "Luxury Vehicles"},
	{"Tour & Travel", "Sedan & Hatchback"},
	{"Tour & Travel", "SUV & MPV"},
	{"Tour & Travel", "Tempo Travellers"},
	{"Tour & Travel", "Tourist Buses"},
}

func TestServiceAttributesLiveNamesMigration(t *testing.T) {
	db := testDB(t)
	// Replace the small sample catalog from testDB with the live one.
	db.Exec(`DELETE FROM sub_type_attribute_options`)
	db.Exec(`DELETE FROM sub_type_attributes`)
	db.Exec(`DELETE FROM sub_categories`)
	db.Exec(`DELETE FROM categories`)
	db.Exec(`INSERT INTO departments VALUES ('d_other','Fashion',9) ON CONFLICT DO NOTHING`)
	cats := map[string]string{}
	for i, p := range liveCatalog {
		cid, ok := cats[p[0]]
		if !ok {
			cid = fmt.Sprintf("c%d", len(cats))
			cats[p[0]] = cid
			db.Exec(`INSERT INTO categories VALUES (?, ?, ?)`, cid, p[0], len(cats))
		}
		db.Exec(`INSERT INTO sub_categories (id, department_id, category_id, name, sort_order) VALUES (?, 'd_srv', ?, ?, ?)`,
			fmt.Sprintf("s%d", i), cid, p[1], i)
	}
	// A same-named sub-category in another department must never be touched.
	db.Exec(`INSERT INTO categories VALUES ('c_fash','Home',99)`)
	db.Exec(`INSERT INTO sub_categories (id, department_id, category_id, name) VALUES ('s_fash','d_other','c_fash','Cleaning')`)
	idOf := func(cat, sub string) string {
		var id string
		db.Raw(`SELECT sc.id FROM sub_categories sc JOIN categories c ON c.id = sc.category_id
			JOIN departments d ON d.id = sc.department_id
			WHERE d.id = 'd_srv' AND c.name = ? AND sc.name = ?`, cat, sub).Scan(&id)
		return id
	}
	qs := func(cat, sub string) int {
		return count(db, `SELECT COUNT(*) FROM sub_type_attributes WHERE sub_category_id = ?`, idOf(cat, sub))
	}
	// What production already has: Repair's fees, and a differently-cased duplicate of a new question.
	plumb := idOf("Repair", "Plumbing")
	db.Exec(`INSERT INTO sub_type_attributes VALUES ('sta_00561', ?, 'Inspection Fee', 'number', false, 1), ('sta_pre_warr', ?, 'warranty ON work', 'text', false, 2)`, plumb, plumb)
	eyeBefore := qs("Eye", "Spectacles")

	up88, _ := os.ReadFile("../../db/migrations/000088_service_attributes.up.sql")
	up89, err := os.ReadFile("../../db/migrations/000089_service_attributes_live_names.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	down89, _ := os.ReadFile("../../db/migrations/000089_service_attributes_live_names.down.sql")
	db.Exec(`ALTER TABLE booking_services ADD COLUMN IF NOT EXISTS attributes jsonb NOT NULL DEFAULT '[]'::jsonb`)
	if err := db.Exec(string(up88)).Error; err != nil {
		t.Fatalf("88: %v", err)
	}
	after88 := count(db, `SELECT COUNT(*) FROM sub_type_attributes`)
	if err := db.Exec(string(up89)).Error; err != nil {
		t.Fatalf("89: %v", err)
	}
	after89 := count(db, `SELECT COUNT(*) FROM sub_type_attributes`)
	if after89 <= after88 {
		t.Fatalf("89 must add what 88 could not match: %d -> %d", after88, after89)
	}

	// The gaps you reported are filled.
	for sub, want := range map[string]int{"AC & Cooler": 4, "Cleaning": 5, "Deep Cleaning": 5, "Gas Cylinder": 3, "Water tanker": 4} {
		if got := qs("Home", sub); got != want {
			t.Errorf("Home / %s: %d questions, want %d", sub, got, want)
		}
	}
	if got := qs("Beauty", "Hair Care"); got != 4 {
		t.Errorf("Hair Care: %d, want 4", got)
	}
	// Left alone on purpose.
	if got := qs("Beauty", "Spa & Massage"); got != 0 {
		t.Errorf("Spa & Massage must get none, got %d", got)
	}
	for _, p := range [][2]string{{"Eye", "Spectacles"}, {"Services & SIMs", "Jio"}, {"Solar & Battries", "Battery"}, {"Tour & Travel", "Adventure"}, {"Restaurant", "Restaurant"}, {"Professional", "Home Decor"}} {
		if got := qs(p[0], p[1]); got != 0 {
			t.Errorf("%v must be untouched, got %d", p, got)
		}
	}
	_ = eyeBefore
	// The same-named sub-category in another department is untouched.
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attributes WHERE sub_category_id = 's_fash'`); n != 0 {
		t.Errorf("another department's sub-category got %d questions", n)
	}
	// Existing questions stay, and nothing is duplicated (even with different case).
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attributes WHERE sub_category_id = ? AND field_name = 'Inspection Fee'`, plumb); n != 1 {
		t.Errorf("Inspection Fee: %d", n)
	}
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attributes WHERE sub_category_id = ? AND LOWER(field_name) = 'warranty on work'`, plumb); n != 1 {
		t.Errorf("warranty on work duplicated: %d", n)
	}
	if n := count(db, `SELECT COUNT(*) FROM (SELECT sub_category_id, LOWER(TRIM(field_name)) FROM sub_type_attributes
		GROUP BY 1, 2 HAVING COUNT(*) > 1) x`); n != 0 {
		t.Errorf("%d duplicated question names after running 88 then 89", n)
	}
	// Optional, and ids fit the column.
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attributes WHERE id LIKE 'sta\_svcat2\_%' AND (is_required OR length(id) > 32)`); n != 0 {
		t.Errorf("%d new questions are required or have a long id", n)
	}
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attribute_options WHERE length(id) > 32`); n != 0 {
		t.Errorf("%d option ids too long", n)
	}

	// Running it again adds nothing.
	if err := db.Exec(string(up89)).Error; err != nil {
		t.Fatalf("second 89: %v", err)
	}
	if got := count(db, `SELECT COUNT(*) FROM sub_type_attributes`); got != after89 {
		t.Fatalf("a second run changed the count: %d -> %d", after89, got)
	}

	// Down removes only what 89 added.
	if err := db.Exec(string(down89)).Error; err != nil {
		t.Fatalf("down 89: %v", err)
	}
	if got := count(db, `SELECT COUNT(*) FROM sub_type_attributes`); got != after88 {
		t.Fatalf("down must return to the state after 88: %d, want %d", got, after88)
	}
	if n := count(db, `SELECT COUNT(*) FROM sub_type_attributes WHERE id IN ('sta_00561','sta_pre_warr')`); n != 2 {
		t.Fatal("down removed an existing question")
	}
}
