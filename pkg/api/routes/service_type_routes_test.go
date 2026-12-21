package routes

import (
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	"github.com/rohit221990/mandi-backend/pkg/api/middleware"
)

// go build cannot see gin's path-parameter conflicts, which panic at startup.
// This registers the new routes next to the booking, table and walk-in routes
// they sit beside, the same way the server does.
func TestServiceTypeRoutes_NoGinConflict(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("service type route registration panicked: %v", r)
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
	h := handler.NewServiceTypeHandler(nil, nil, nil, nil)
	ServiceTypeRoutes(api, mw, h)
	SubCategoryAttributeRoutes(api, mw)

	have := map[string]bool{}
	for _, r := range engine.Routes() {
		have[r.Method+" "+r.Path] = true
	}
	for _, w := range []string{
		"GET /api/seller/service-types",
		"POST /api/seller/service-types/:sub_category_id",
		"DELETE /api/seller/service-types/:sub_category_id",
		"GET /api/seller/service-attributes",
		"GET /api/seller/product-bulk/:product_item_id",
		"PUT /api/seller/product-bulk/:product_item_id",
		"GET /api/product-bulk",
		"PUT /api/seller/service-attributes/:sub_category_id",
		"GET /api/seller/sub-categories/:sub_category_id/attributes",
		"POST /api/seller/booking/services", // the old route is still there
	} {
		if !have[w] {
			t.Errorf("route missing: %s", w)
		}
	}
}
