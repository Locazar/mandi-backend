package handler

import "testing"

func TestQRLink(t *testing.T) {
	cases := []struct {
		name, kind, shopID, override, code, want string
	}{
		{"shop QR carries the shop id for the released scanner", "shop", "shop_123", "", "abc123", "https://locazar.in/shop/shop_123"},
		{"shop id is escaped", "shop", "a b/c", "", "abc123", "https://locazar.in/shop/a%20b%2Fc"},
		{"shop QR without an id keeps the short link", "shop", "", "", "abc123", defaultQRRedirectBase + "/abc123"},
		{"walk-in keeps the short link", "walkin", "shop_123", "", "abc123", defaultQRRedirectBase + "/abc123"},
		{"booking keeps the short link", "booking", "shop_123", "", "abc123", defaultQRRedirectBase + "/abc123"},
		{"override applies to the short link", "booking", "shop_123", "http://x/r/", "abc123", "http://x/r/abc123"},
	}
	for _, c := range cases {
		if got := qrLink(c.kind, c.shopID, c.override, c.code); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
