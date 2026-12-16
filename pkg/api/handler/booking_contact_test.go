package handler

import "testing"

func TestNormalizeIndianMobile(t *testing.T) {
	good := map[string]string{
		"9876543210":      "+919876543210",
		" 98765 43210 ":   "+919876543210",
		"+919876543210":   "+919876543210",
		"+91 98765-43210": "+919876543210",
		"919876543210":    "+919876543210",
		"09876543210":     "+919876543210",
		"7000000000":      "+917000000000",
		"8123456789":      "+918123456789",
	}
	for in, want := range good {
		if got, ok := normalizeIndianMobile(in); !ok || got != want {
			t.Errorf("%q => %q %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{
		"", "   ", "12345", "98765432", "98765432101", "5876543210", "0123456789",
		"abcdefghij", "98765x3210", "+1 9876543210", "98765 43210 ext 5", "९८७६५४३२१०", "++919876543210", "98765+43210",
	} {
		if got, ok := normalizeIndianMobile(in); ok {
			t.Errorf("%q must be rejected, got %q", in, got)
		}
	}
}

func TestCleanContact(t *testing.T) {
	n, p, err := cleanContact("  Asha   Verma ", "98765 43210")
	if err != nil || n != "Asha Verma" || p != "+919876543210" {
		t.Fatalf("got %q %q %v", n, p, err)
	}
	cases := []struct {
		name, phone string
		want        error
	}{
		{"", "9876543210", errNameRequired},
		{"   ", "9876543210", errNameRequired},
		{"Asha", "", errPhoneRequired},
		{"Asha", "  ", errPhoneRequired},
		{"Asha", "12345", errPhoneInvalid},
		{"Asha", "5876543210", errPhoneInvalid},
	}
	for _, c := range cases {
		if _, _, err := cleanContact(c.name, c.phone); err != c.want {
			t.Errorf("(%q,%q): err = %v, want %v", c.name, c.phone, err, c.want)
		}
	}
	long := make([]rune, 101)
	for i := range long {
		long[i] = 'a'
	}
	if _, _, err := cleanContact(string(long), "9876543210"); err != errNameTooLong {
		t.Errorf("101-character name: %v", err)
	}
	if _, _, err := cleanContact("आशा वर्मा", "9876543210"); err != nil {
		t.Errorf("a Hindi name must be accepted: %v", err)
	}
}
