package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func deleteAccountStatus(t *testing.T, userID, body string) int {
	t.Helper()
	gin.SetMode(gin.TestMode)
	h := NewBookingSellerHandler(nil, nil, nil, "s", nil, nil, nil)
	r := gin.New()
	r.POST("/d", func(c *gin.Context) {
		if userID != "" {
			c.Set("userId", userID)
		}
		h.DeleteAccount(c)
	})
	req := httptest.NewRequest(http.MethodPost, "/d", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code
}

func TestDeleteAccount_Guards(t *testing.T) {
	cases := []struct {
		name, user, body string
		want             int
	}{
		{"no session", "", `{"confirm":"DELETE"}`, http.StatusUnauthorized},
		{"no confirmation", "adm_1", `{}`, http.StatusBadRequest},
		{"wrong word", "adm_1", `{"confirm":"delete"}`, http.StatusBadRequest},
		{"bad json", "adm_1", `not json`, http.StatusBadRequest},
		{"confirmed but not wired", "adm_1", `{"confirm":"DELETE"}`, http.StatusServiceUnavailable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := deleteAccountStatus(t, c.user, c.body); got != c.want {
				t.Fatalf("got %d, want %d", got, c.want)
			}
		})
	}
}
