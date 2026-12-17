package routes

import (
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	"github.com/rohit221990/mandi-backend/pkg/api/middleware"
)

// gin panics at startup when two routes disagree on a path parameter name;
// go build cannot catch that. Register the table booking routes next to the
// neighbours they share a prefix with.
func TestTableBookingRoutes_NoGinConflict(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("table booking route registration panicked: %v", r)
		}
	}()
	engine := gin.New()
	api := engine.Group("/api")
	dummy := func(c *gin.Context) {}
	api.Group("/shops").GET("/:admin_id/products", dummy)
	api.Group("/seller").POST("/jobs", dummy)
	api.Group("/admin").GET("/booking/shops", dummy)

	mw := middleware.NewMiddleware(nil)
	BookingRoutes(api, mw, handler.NewBookingPublicHandler(nil, nil, nil, "s", nil, nil, nil),
		handler.NewBookingSellerHandler(nil, nil, nil, "s", nil, nil, nil))
	TableBookingRoutes(api, mw, handler.NewTableBookingHandler(nil, nil))

	have := map[string]bool{}
	for _, r := range engine.Routes() {
		have[r.Method+" "+r.Path] = true
	}
	for _, w := range []string{
		"GET /api/table-booking/shops/:shop_id/availability",
		"POST /api/table-booking/bookings",
		"PATCH /api/table-booking/bookings/:id",
		"POST /api/table-booking/bookings/:id/cancel",
		"GET /api/table-booking/me/bookings",
		"POST /api/seller/table-booking/bookings/:id/:action",
		"POST /api/seller/table-booking/walk-ins",
		"PUT /api/seller/table-booking/templates",
		"GET /api/seller/table-booking/bookings",
	} {
		if !have[w] {
			t.Errorf("route missing: %s", w)
		}
	}
}
