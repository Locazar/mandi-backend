package usecase

import (
	"testing"

	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
)

func TestVerifyDecision(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name               string
		photo, addr        bool
		flag               *bool
		wantVerified, live bool
	}{
		{"old caller, mandatory pass", true, true, nil, true, true},
		{"old caller, mandatory missing", true, false, nil, false, false},
		{"admin: not verified, docs pass → live without badge", true, true, &no, false, true},
		{"admin: verified, docs missing → verified and live", false, false, &yes, true, true},
		{"admin: not verified, docs missing → hidden", false, true, &no, false, false},
		{"admin: verified, docs pass", true, true, &yes, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, live := verifyDecision(request.ShopVerification{
				Photo_Shop_Verification:    c.photo,
				Address_Proof_Verification: c.addr,
				ShopVerificationStatus:     c.flag,
			})
			if v != c.wantVerified || live != c.live {
				t.Fatalf("got verified=%v live=%v, want %v %v", v, live, c.wantVerified, c.live)
			}
		})
	}
}
