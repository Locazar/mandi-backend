package booking

import "strings"

// CategoryTemplate is a seedable set of CATEGORY-level config overrides for a
// kind of service business (spec §3.3). Templates are matched to real category
// rows by name keyword; a shop's bookable services are still created per
// sub-category by the seller (the per-sub-category toggle), so templates carry
// config only, not services.
type CategoryTemplate struct {
	Name      string         // human label
	Keywords  []string       // lowercase substrings matched against category.name
	Overrides map[string]any // config key → value (must validate against the catalog)
}

// categoryTemplates are the seed templates from spec §3.3. JSON-typed values use
// []any so they pass catalog validation (TypeJSON).
var categoryTemplates = []CategoryTemplate{
	{
		Name:     "Salon/Barber",
		Keywords: []string{"salon", "barber", "hair", "beauty", "spa", "parlour", "parlor"},
		Overrides: map[string]any{
			"booking.enabledModes": []any{"SLOT", "TOKEN"},
		},
	},
	{
		Name:     "Clinic",
		Keywords: []string{"clinic", "doctor", "dental", "dentist", "physio", "diagnostic"},
		Overrides: map[string]any{
			"booking.enabledModes": []any{"TOKEN", "SLOT"},
			"slot.stepMin":         15,
		},
	},
	{
		Name:     "Repair/Plumber/Electrician",
		Keywords: []string{"plumb", "electric", "appliance", "ac repair", "technician", "pest control", "carpenter"},
		Overrides: map[string]any{
			"booking.enabledModes": []any{"WINDOW"},
			"window.lengthMin":     120,
		},
	},
	{
		Name:     "Tailor/Laundry/Mobile repair",
		Keywords: []string{"tailor", "laundry", "dry clean", "mobile repair", "stitch", "boutique"},
		Overrides: map[string]any{
			"booking.enabledModes": []any{"TURNAROUND"},
		},
	},
	{
		Name:     "Turf/Gaming/Hall/Studio",
		Keywords: []string{"turf", "gaming", "banquet", "hall", "studio", "ground", "court", "playstation"},
		Overrides: map[string]any{
			"booking.enabledModes":         []any{"RENTAL"},
			"rental.blockMin":              60,
			"confirm.askBeforeMin":         1440,
			"confirm.autoReleaseBeforeMin": 720,
		},
	},
	{
		Name:     "Bakery/Sweets/Catering",
		Keywords: []string{"bakery", "sweet", "cake", "catering", "confection", "mithai"},
		Overrides: map[string]any{
			"booking.enabledModes": []any{"PICKUP"},
		},
	},
}

// CategoryTemplates returns the seed templates (defensive copy of the slice).
func CategoryTemplates() []CategoryTemplate {
	out := make([]CategoryTemplate, len(categoryTemplates))
	copy(out, categoryTemplates)
	return out
}

// MatchTemplate returns the first template whose keyword appears in the given
// category name (case-insensitive), or ok=false if none match.
func MatchTemplate(categoryName string) (CategoryTemplate, bool) {
	name := strings.ToLower(categoryName)
	for _, t := range categoryTemplates {
		for _, kw := range t.Keywords {
			if strings.Contains(name, kw) {
				return t, true
			}
		}
	}
	return CategoryTemplate{}, false
}
