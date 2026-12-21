package bookingqr

import "testing"

func TestSlugFromTarget(t *testing.T) {
	cases := map[string]string{
		"https://locazar.in/shop/sharma-store-jaipur/book": "sharma-store-jaipur",
		"https://locazar.in/shop/shp_abc/book":             "shp_abc",
		"https://locazar.in/other":                         "",
		"https://locazar.in/shop//book":                    "",
		"https://locazar.in/shop/a/b/book":                 "",
	}
	for in, want := range cases {
		if got := slugFromTarget(in); got != want {
			t.Errorf("slugFromTarget(%q)=%q want %q", in, got, want)
		}
	}
}
