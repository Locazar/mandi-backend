package shoplink

import (
	"strings"
	"testing"
)

func TestPick(t *testing.T) {
	self := shopRow{ID: "shp_abc", Name: "Sharma General Store", City: "Jaipur"}

	t.Run("name link, no shop id", func(t *testing.T) {
		l := pick(self, nil)
		if l.URL != "https://locazar.in/shop/sharma-general-store-jaipur" || !l.ByName {
			t.Fatalf("got %+v", l)
		}
		if strings.Contains(l.URL, "shp_") {
			t.Fatalf("link leaks the id: %s", l.URL)
		}
		if l.BookingURL != l.URL+"/book" {
			t.Fatalf("booking %s", l.BookingURL)
		}
	})

	t.Run("same name in another city is fine", func(t *testing.T) {
		l := pick(self, []shopRow{{ID: "shp_x", Name: "Sharma General Store", City: "Delhi"}})
		if !l.ByName {
			t.Fatalf("got %+v", l)
		}
	})

	t.Run("clash with another listed shop falls back to the id", func(t *testing.T) {
		l := pick(self, []shopRow{{ID: "shp_x", Name: "sharma general store", City: "jaipur"}})
		if l.ByName || l.URL != "https://locazar.in/shop/shp_abc" {
			t.Fatalf("got %+v", l)
		}
	})

	t.Run("name with no usable letters falls back to the id", func(t *testing.T) {
		for _, n := range []string{"", "   ", "★★★"} {
			l := pick(shopRow{ID: "shp_abc", Name: n, City: "Jaipur"}, nil)
			if l.ByName || l.Slug != "shp_abc" {
				t.Fatalf("%q: got %+v", n, l)
			}
		}
	})

	t.Run("Hindi name gets a readable address", func(t *testing.T) {
		l := pick(shopRow{ID: "shp_abc", Name: "राम किराना", City: "Jaipur"}, nil)
		if !l.ByName || strings.Contains(l.URL, "shp_") {
			t.Fatalf("got %+v", l)
		}
	})
}

func TestPick_AdminLinkWins(t *testing.T) {
	self := shopRow{ID: "shp_abc", Name: "Sharma General Store", City: "Jaipur",
		ShareURL: " https://locazar.in/shop/sharma-kirana/ "}
	l := pick(self, nil)
	if !l.AdminSet || l.URL != "https://locazar.in/shop/sharma-kirana" {
		t.Fatalf("got %+v", l)
	}
	if l.BookingURL != "https://locazar.in/shop/sharma-general-store-jaipur/book" {
		t.Fatalf("booking must stay on the shop's own page: %s", l.BookingURL)
	}

	// An admin link also fixes a name clash: no id anywhere in the shared link.
	clash := []shopRow{{ID: "shp_x", Name: "Sharma General Store", City: "Jaipur"}}
	if l := pick(self, clash); l.URL != "https://locazar.in/shop/sharma-kirana" {
		t.Fatalf("clash with admin link: %+v", l)
	}
	// No admin link: unchanged behaviour.
	self.ShareURL = ""
	if l := pick(self, nil); l.AdminSet || l.URL != "https://locazar.in/shop/sharma-general-store-jaipur" {
		t.Fatalf("no admin link: %+v", l)
	}
}

func TestAdminLink(t *testing.T) {
	cases := map[string]string{
		"":                                   "",
		"   ":                                "",
		"https://locazar.in/shop/x":          "https://locazar.in/shop/x",
		"http://locazar.in/shop/x":           "https://locazar.in/shop/x",
		"HTTP://locazar.in/shop/x":           "https://locazar.in/shop/x",
		"locazar.in/shop/x/":                 "https://locazar.in/shop/x",
		"javascript:alert(1)":                "",
		"javascript:evil.com":                "",
		"ftp://locazar.in/x":                 "",
		"https://":                           "",
		"not a link":                         "",
		"sharma":                             "",
		"https://wa.me/919876543210?text=hi": "https://wa.me/919876543210?text=hi",
	}
	for in, want := range cases {
		if got := AdminLink(in); got != want {
			t.Errorf("AdminLink(%q) = %q, want %q", in, got, want)
		}
	}
}
