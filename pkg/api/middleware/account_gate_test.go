package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/service/token"
)

type fakeTokens struct{ userID string }

func (f fakeTokens) GenerateToken(token.GenerateTokenRequest) (token.GenerateTokenResponse, error) {
	return token.GenerateTokenResponse{}, nil
}
func (f fakeTokens) VerifyToken(token.VerifyTokenRequest) (token.VerifyTokenResponse, error) {
	return token.VerifyTokenResponse{UserID: f.userID}, nil
}
func (f fakeTokens) DecodeTokenData(string) string { return "" }
func (f fakeTokens) DecodeTokenDataToGetData(string) (string, token.UserType, error) {
	return "", "", nil
}

type fakeGate struct {
	closed bool
	err    error
}

func (g fakeGate) IsClosed(context.Context, string) (bool, error) { return g.closed, g.err }

func gateStatus(t *testing.T, opts ...Option) int {
	t.Helper()
	gin.SetMode(gin.TestMode)
	m := NewMiddleware(fakeTokens{userID: "adm_1"}, opts...)
	r := gin.New()
	r.GET("/x", m.AuthenticateAdmin(), func(c *gin.Context) { c.Status(http.StatusOK) })
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Authorization", "Bearer abc")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code
}

func TestAccountGate(t *testing.T) {
	if got := gateStatus(t); got != http.StatusOK {
		t.Fatalf("no gate: %d", got)
	}
	if got := gateStatus(t, WithAccountGate(fakeGate{})); got != http.StatusOK {
		t.Fatalf("open account: %d", got)
	}
	if got := gateStatus(t, WithAccountGate(fakeGate{closed: true})); got != http.StatusUnauthorized {
		t.Fatalf("deleted account must be 401, got %d", got)
	}
	if got := gateStatus(t, WithAccountGate(fakeGate{err: errors.New("db down")})); got != http.StatusOK {
		t.Fatalf("gate error must fail open, got %d", got)
	}
}
