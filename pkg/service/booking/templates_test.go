package booking

import "testing"

// TestCategoryTemplates_Validate ensures every seed template's overrides are
// valid at the CATEGORY level — so a malformed template is caught here rather
// than silently skipped at seed time.
func TestCategoryTemplates_Validate(t *testing.T) {
	for _, tmpl := range CategoryTemplates() {
		if err := ValidateSet(LevelCategory, OverrideSet(tmpl.Overrides)); err != nil {
			t.Errorf("template %q has invalid overrides: %v", tmpl.Name, err)
		}
	}
}

func TestMatchTemplate(t *testing.T) {
	cases := map[string]string{
		"Salon & Spa":     "Salon/Barber",
		"Men's Barber":    "Salon/Barber",
		"Dental Clinic":   "Clinic",
		"Plumbing":        "Repair/Plumber/Electrician",
		"Electrical":      "Repair/Plumber/Electrician",
		"Tailoring":       "Tailor/Laundry/Mobile repair",
		"Turf Ground":     "Turf/Gaming/Hall/Studio",
		"Sweets & Bakery": "Bakery/Sweets/Catering",
	}
	for name, want := range cases {
		got, ok := MatchTemplate(name)
		if !ok || got.Name != want {
			t.Errorf("MatchTemplate(%q) = %q,%v want %q", name, got.Name, ok, want)
		}
	}
	if _, ok := MatchTemplate("Grocery Store"); ok {
		t.Errorf("MatchTemplate(Grocery Store) should not match any template")
	}
}
