package handler

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingqr"
)

type fakeLookup struct{}

func (fakeLookup) Lookup(_ context.Context, code string) (bookingqr.Resolved, error) {
	if code == "UHRKA2Ch" {
		return bookingqr.Resolved{ShopID: "shp_real"}, nil
	}
	return bookingqr.Resolved{}, errors.New("nf")
}

func TestResolveShopRef(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/", nil)
	old := shopCodeResolver
	defer func() { shopCodeResolver = old }()

	shopCodeResolver = nil
	if got := resolveShopRef(c, "UHRKA2Ch"); got != "UHRKA2Ch" {
		t.Fatalf("no resolver must pass through, got %s", got)
	}
	shopCodeResolver = fakeLookup{}
	for in, want := range map[string]string{
		"UHRKA2Ch":               "shp_real",
		"shp_abc":                "shp_abc",
		"unknown1":               "unknown1",
		"":                       "",
		"averyveryverylongvalue": "averyveryverylongvalue",
	} {
		if got := resolveShopRef(c, in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}
