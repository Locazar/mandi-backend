package bookingaccess

import (
	"crypto/rand"
	"encoding/hex"
)

// randomHex returns 2n random hex characters, for ids.
func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(b)
}
