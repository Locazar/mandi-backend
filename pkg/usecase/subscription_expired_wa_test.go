package usecase

import (
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
)

func TestNormaliseWAPhone(t *testing.T) {
	cases := map[string]string{
		"98290 12345":     "919829012345",
		"+91-98290-12345": "919829012345",
		"09829012345":     "919829012345",
		"00919829012345":  "919829012345",
		"919829012345":    "919829012345",
		"12345":           "",
		"":                "",
		"abc":             "",
	}
	for in, want := range cases {
		if got := normaliseWAPhone(in); got != want {
			t.Errorf("normaliseWAPhone(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRenderWAParams(t *testing.T) {
	end := time.Now().Add(-49 * time.Hour)
	r := domain.SubscriptionExpiredWARecipient{OwnerName: "Ramesh", ShopName: "Arihant", City: "Gulabpura", EndDate: &end}
	got := renderWAParams([]string{"{{city}}", "{{owner_name}} ji, {{shop_name}}", "{{days_expired}} din"}, r)
	want := []string{"Gulabpura", "Ramesh ji, Arihant", "3 din"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("param %d = %q, want %q", i, got[i], want[i])
		}
	}
	empty := renderWAParams([]string{"{{city}}"}, domain.SubscriptionExpiredWARecipient{})
	if empty[0] != "aapke sheher" {
		t.Errorf("fallback city = %q", empty[0])
	}
}
