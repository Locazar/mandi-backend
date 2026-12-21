package bookingqr

import (
	"testing"

	"github.com/rohit221990/mandi-backend/pkg/service/shoplink"
)

func TestSlugFromTarget(t *testing.T) {
	cases := map[string]string{
		"https://locazar.in/shop/sharma-store-jaipur/book":    "sharma-store-jaipur",
		"https://locazar.in/shop/shp_abc/book":                "shp_abc",
		"https://locazar.in/shop/sharma-store-jaipur":         "sharma-store-jaipur",
		"https://locazar.in/shop/sharma-store-jaipur/walk-in": "sharma-store-jaipur",
		"https://locazar.in/other":                            "",
		"https://locazar.in/shop//book":                       "",
		"https://locazar.in/shop/a/b/book":                    "",
	}
	for in, want := range cases {
		if got := slugFromTarget(in); got != want {
			t.Errorf("slugFromTarget(%q)=%q want %q", in, got, want)
		}
	}
}

func TestTargetFor(t *testing.T) {
	l := shoplink.Link{URL: "https://locazar.in/shop/a/", BookingURL: "https://locazar.in/shop/a/book"}
	if got := targetFor(KindBooking, l); got != l.BookingURL {
		t.Errorf("booking: %s", got)
	}
	if got := targetFor(KindShop, l); got != l.URL {
		t.Errorf("shop: %s", got)
	}
	if got := targetFor(KindWalkIn, l); got != "https://locazar.in/shop/a/walk-in" {
		t.Errorf("walkin: %s", got)
	}
	if !ValidKind("shop") || ValidKind("x") {
		t.Error("ValidKind")
	}
}
