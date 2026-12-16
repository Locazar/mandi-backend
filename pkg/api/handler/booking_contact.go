package handler

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Customers booking online must give a name and a real mobile number: the shop
// has to be able to reach them. These are checked here, on the server, so an
// app or script that skips the page's own checks is held to the same rules.
var (
	errNameRequired  = errors.New("Please enter your name")
	errNameTooLong   = errors.New("Name is too long (100 characters at most)")
	errPhoneRequired = errors.New("Please enter your mobile number")
	errPhoneInvalid  = errors.New("Enter a valid 10-digit mobile number")
)

// normalizeIndianMobile accepts a 10-digit Indian mobile number written the
// usual ways ("98xxxxxxxx", "+91 98xxx xxxxx", "91-98…", "098…") and returns it
// as "+91XXXXXXXXXX". Indian mobiles start with 6, 7, 8 or 9.
func normalizeIndianMobile(raw string) (string, bool) {
	var digits strings.Builder
	for i, r := range strings.TrimSpace(raw) {
		switch {
		case unicode.IsDigit(r) && r < unicode.MaxASCII:
			digits.WriteRune(r)
		case r == '+' && i == 0, r == ' ', r == '-', r == '(', r == ')', r == '.':
			// allowed separators / leading plus
		default:
			return "", false
		}
	}
	d := digits.String()
	switch {
	case len(d) == 12 && strings.HasPrefix(d, "91"):
		d = d[2:]
	case len(d) == 11 && strings.HasPrefix(d, "0"):
		d = d[1:]
	}
	if len(d) != 10 || d[0] < '6' || d[0] > '9' {
		return "", false
	}
	return "+91" + d, true
}

// cleanContact validates a customer's name and mobile number and returns them
// in the form that is stored.
func cleanContact(name, phone string) (cleanName, cleanPhone string, err error) {
	cleanName = strings.Join(strings.Fields(name), " ")
	if cleanName == "" {
		return "", "", errNameRequired
	}
	if utf8.RuneCountInString(cleanName) > 100 {
		return "", "", errNameTooLong
	}
	if strings.TrimSpace(phone) == "" {
		return "", "", errPhoneRequired
	}
	p, ok := normalizeIndianMobile(phone)
	if !ok {
		return "", "", errPhoneInvalid
	}
	return cleanName, p, nil
}
