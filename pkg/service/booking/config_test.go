package booking

import "testing"

func TestResolve_FallsBackToPlatformDefault(t *testing.T) {
	cfg := Resolve(nil)
	if got := cfg.Int("slot.stepMin"); got != 15 {
		t.Fatalf("slot.stepMin default = %d, want 15", got)
	}
	if got := cfg.Bool("booking.enabled"); got != false {
		t.Fatalf("booking.enabled default = %v, want false", got)
	}
	if got := cfg.Float("duration.fallbackMultiplier"); got != 1.2 {
		t.Fatalf("fallbackMultiplier default = %v, want 1.2", got)
	}
	if got := cfg.String("booking.approvalMode"); got != "AUTO_CONFIRM" {
		t.Fatalf("approvalMode default = %q, want AUTO_CONFIRM", got)
	}
}

func TestResolve_MostSpecificWins(t *testing.T) {
	// Layers are most-specific first: resource, service, shop, category.
	layers := []OverrideSet{
		{"slot.stepMin": float64(5)},   // resource
		{"slot.stepMin": float64(10)},  // service
		{"slot.stepMin": float64(20)},  // shop
		{"slot.bufferMin": float64(9)}, // category (different key)
	}
	cfg := Resolve(layers)
	if got := cfg.Int("slot.stepMin"); got != 5 {
		t.Fatalf("slot.stepMin = %d, want 5 (resource wins)", got)
	}
	if got := cfg.Int("slot.bufferMin"); got != 9 {
		t.Fatalf("slot.bufferMin = %d, want 9 (category layer)", got)
	}
}

func TestResolve_ShopOverridesWhenNoResourceOrService(t *testing.T) {
	layers := []OverrideSet{
		{},                                      // resource: no override for this key
		{},                                      // service
		{"booking.maxAdvanceDays": float64(30)}, // shop
	}
	cfg := Resolve(layers)
	if got := cfg.Int("booking.maxAdvanceDays"); got != 30 {
		t.Fatalf("maxAdvanceDays = %d, want 30 (shop override)", got)
	}
}

func TestResolveKey(t *testing.T) {
	layers := []OverrideSet{{"slot.stepMin": float64(7)}}
	v, ok := ResolveKey("slot.stepMin", layers)
	if !ok || v.(float64) != 7 {
		t.Fatalf("ResolveKey = %v,%v want 7,true", v, ok)
	}
	if _, ok := ResolveKey("nonexistent.key", layers); ok {
		t.Fatalf("ResolveKey unknown should be ok=false")
	}
	// Missing key falls to default.
	v, ok = ResolveKey("slot.bufferMin", layers)
	if !ok || v.(int) != 5 {
		t.Fatalf("ResolveKey default = %v,%v want 5,true", v, ok)
	}
}

func TestValidate_TypeAndBounds(t *testing.T) {
	cases := []struct {
		name    string
		key     string
		value   any
		wantErr bool
	}{
		{"int ok", "slot.stepMin", float64(15), false},
		{"int below min", "slot.stepMin", float64(0), true},
		{"int above max", "slot.stepMin", float64(9999), true},
		{"int non-integer", "slot.stepMin", float64(15.5), true},
		{"bool ok", "booking.enabled", true, false},
		{"bool wrong type", "booking.enabled", "yes", true},
		{"enum ok", "booking.approvalMode", "REQUEST", false},
		{"enum bad value", "booking.approvalMode", "MAYBE", true},
		{"number ok", "slack.utilizationCap", float64(0.9), false},
		{"number above max", "slack.utilizationCap", float64(1.5), true},
		{"nullable string null ok", "booking.pausedUntil", nil, false},
		{"string ok", "booking.timezone", "Asia/Kolkata", false},
		{"json array ok", "notify.channelOrder", []any{"APP_PUSH"}, false},
		{"json wrong type", "notify.channelOrder", "APP_PUSH", true},
		{"unknown key", "no.such.key", float64(1), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.key, tc.value)
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate(%s,%v) err=%v wantErr=%v", tc.key, tc.value, err, tc.wantErr)
			}
		})
	}
}

func TestValidateLevel(t *testing.T) {
	// booking.enabled is shop-level only; SERVICE is not allowed.
	if err := ValidateLevel("booking.enabled", LevelShop); err != nil {
		t.Fatalf("booking.enabled at SHOP should be allowed: %v", err)
	}
	if err := ValidateLevel("booking.enabled", LevelService); err == nil {
		t.Fatalf("booking.enabled at SERVICE should be rejected")
	}
}

func TestValidateSet(t *testing.T) {
	err := ValidateSet(LevelShop, OverrideSet{
		"booking.maxAdvanceDays": float64(10),
		"booking.enabled":        true,
	})
	if err != nil {
		t.Fatalf("valid shop set rejected: %v", err)
	}
	// A key not overridable at SHOP, or an out-of-range value, must be rejected.
	if err := ValidateSet(LevelShop, OverrideSet{"slot.stepMin": float64(0)}); err == nil {
		t.Fatalf("out-of-range slot.stepMin should be rejected")
	}
}

func TestCatalog_NoDuplicateKeys(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range Catalog() {
		if seen[d.Key] {
			t.Fatalf("duplicate catalog key %q", d.Key)
		}
		seen[d.Key] = true
	}
}
