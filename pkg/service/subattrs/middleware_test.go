package subattrs

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestInvalidateOnWrite(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := New(nil)
	SetDefault(s)
	t.Cleanup(func() { SetDefault(nil) })
	fill := func() {
		s.mu.Lock()
		s.entries["sub1"] = entry{attrs: []Attribute{{ID: "a"}}, at: time.Now()}
		s.mu.Unlock()
	}
	r := gin.New()
	g := r.Group("/attrs", InvalidateOnWrite())
	g.GET("", func(c *gin.Context) { c.Status(http.StatusOK) })
	g.POST("", func(c *gin.Context) { c.Status(http.StatusCreated) })
	g.PUT("", func(c *gin.Context) { c.Status(http.StatusBadRequest) })
	g.DELETE("", func(c *gin.Context) { c.Status(http.StatusOK) })

	cases := []struct {
		method string
		clears bool
	}{
		{http.MethodGet, false}, // reads never clear
		{http.MethodPut, false}, // a failed write changes nothing
		{http.MethodPost, true}, // a successful write clears
		{http.MethodDelete, true},
	}
	for _, tc := range cases {
		fill()
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(tc.method, "/attrs", nil))
		s.mu.Lock()
		_, still := s.entries["sub1"]
		s.mu.Unlock()
		if still == tc.clears {
			t.Errorf("%s: cleared=%v, want %v", tc.method, !still, tc.clears)
		}
	}
}
