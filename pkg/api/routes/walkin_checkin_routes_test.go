package routes

import (
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	"github.com/rohit221990/mandi-backend/pkg/api/middleware"
)

// go build cannot see gin's path-parameter conflicts, which panic at startup.
func TestWalkInCheckinRoutes_NoGinConflict(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("walk-in check-in route registration panicked: %v", r)
		}
	}()
	engine := gin.New()
	api := engine.Group("/api")
	dummy := func(c *gin.Context) {}
	api.Group("/shops").GET("/:admin_id/products", dummy)
	api.Group("/seller").POST("/jobs", dummy)

	mw := middleware.NewMiddleware(nil)
	BookingRoutes(api, mw, handler.NewBookingPublicHandler(nil, nil, nil, "s", nil, nil, nil),
		handler.NewBookingSellerHandler(nil, nil, nil, "s", nil, nil, nil))
	TableBookingRoutes(api, mw, handler.NewTableBookingHandler(nil, nil))
	WalkInCheckinRoutes(api, mw, handler.NewWalkInCheckinHandler(nil, nil), handler.NewWalkInStaffHandler(nil, nil, nil))

	have := map[string]bool{}
	for _, r := range engine.Routes() {
		have[r.Method+" "+r.Path] = true
	}
	for _, w := range []string{
		"POST /api/walk-in-checkins/shops/:shop_id",
		"GET /api/seller/walk-in-checkins",
		"GET /api/seller/walk-in-checkins/link",
		"POST /api/seller/walk-in-checkins/:id/:action",
		"POST /api/seller/walk-in-staff",
		"GET /api/walk-in-staff/:token/board",
		"POST /api/walk-in-staff/:token/walk-ins/:id/seat",
		"POST /api/walk-in-staff/:token/bookings/:id/:action",
	} {
		if !have[w] {
			t.Errorf("route missing: %s", w)
		}
	}
}
