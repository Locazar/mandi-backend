package routes

import (
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	handlerInterface "github.com/rohit221990/mandi-backend/pkg/api/handler/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/api/middleware"
	"github.com/rohit221990/mandi-backend/pkg/domain"
)

// TestBookingRoutes_NoGinConflict registers the booking routes alongside the
// existing neighbouring routes that share a path prefix, and asserts gin does
// not panic on a route/param conflict at registration time (a startup crash).
func TestBookingRoutes_NoGinConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("booking route registration panicked: %v", r)
		}
	}()

	engine := gin.New()
	api := engine.Group("/api")
	dummy := func(c *gin.Context) {}

	// Replicate the real neighbouring registrations that could collide.
	api.Group("/shops").GET("/:admin_id/products", dummy)           // UserRoutes
	api.Group("/rewards").GET("/shops/:shop_id/eligibility", dummy) // RewardRoutes
	api.Group("/seller").POST("/jobs", dummy)                       // SellerRoutes (AuthenticateUser)
	api.GET("/public/shops", dummy)                                 // UserRoutes public
	engine.POST("/api/public/shop/action-log", dummy)               // server.go public

	// Register the actual booking routes (nil deps — handlers are never invoked,
	// only their method values are attached to the tree).
	mw := middleware.NewMiddleware(nil)
	pub := handler.NewBookingPublicHandler(nil, nil, nil, "test-secret", nil, nil, nil)
	sel := handler.NewBookingSellerHandler(nil, nil, nil, "test-secret", nil, nil, nil)
	BookingRoutes(api, mw, pub, sel)

	// The service-desk and feedback routes must be in the tree.
	want := map[string]bool{
		"POST /api/seller/booking/walk-ins":                 false,
		"POST /api/seller/account/delete":                   false,
		"POST /api/seller/booking/assignments/:id":          false,
		"GET /api/seller/booking/visits/:id":                false,
		"PUT /api/seller/booking/visits/:id":                false,
		"GET /api/seller/booking/history/:id":               false,
		"GET /api/seller/booking/blocks":                    false,
		"POST /api/seller/booking/blocks":                   false,
		"DELETE /api/seller/booking/blocks/:id":             false,
		"GET /api/booking/public/b/:code/feedback":          false,
		"POST /api/booking/public/b/:code/feedback":         false,
		"POST /api/seller/booking/bookings/:id/:action":     false,
		"POST /api/seller/booking/proposals/:id":            false,
		"GET /api/seller/booking/response-score":            false,
		"POST /api/booking/public/b/:code/reschedule":       false,
		"POST /api/booking/public/b/:code/proposal/accept":  false,
		"POST /api/booking/public/b/:code/proposal/decline": false,
		"GET /api/booking/shops/:shop_id/staff":             false,
		"GET /api/seller/booking/access":                    false,
		"GET /api/seller/booking/qr":                        false,
		"GET /api/booking/public/qr/:code":                  false,
		"GET /api/seller/shop/qr":                           false,
		"GET /api/seller/shop/qr/image":                     false,
		"GET /api/seller/booking/types":                     false,
		"PUT /api/seller/booking/default-type":              false,
	}
	for _, r := range engine.Routes() {
		if _, ok := want[r.Method+" "+r.Path]; ok {
			want[r.Method+" "+r.Path] = true
		}
	}
	for route, found := range want {
		if !found {
			t.Errorf("route not registered: %s", route)
		}
	}
}

// TestBookingPlatformAdminRoutes_NoGinConflict does the same for the
// admin-portal-only booking config routes, registered separately in server.go
// against its own /api/admin group (see BookingPlatformAdminRoutes).
func TestBookingPlatformAdminRoutes_NoGinConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("booking platform-admin route registration panicked: %v", r)
		}
	}()

	engine := gin.New()
	dummy := func(c *gin.Context) {}

	// Replicate the real neighbouring /api/admin registrations.
	admin := engine.Group("/api/admin")
	admin.Group("/platform-users").GET("/", dummy)
	admin.Group("/app-configs").GET("/", dummy)
	admin.GET("/dashboard/stats", dummy)

	plat := handler.NewBookingPlatformAdminHandler(nil, nil, nil)
	BookingPlatformAdminRoutes(admin, stubAdminHandler{}, plat)

	want := map[string]bool{
		"GET /api/admin/booking/shops":                 false,
		"PUT /api/admin/booking/shops/:shop_id/access": false,
		"GET /api/admin/booking/cancel-reasons":        false,
		"GET /api/admin/booking/types":                 false,
		"PUT /api/admin/booking/shops/:shop_id/types":  false,
	}
	for _, r := range engine.Routes() {
		if _, ok := want[r.Method+" "+r.Path]; ok {
			want[r.Method+" "+r.Path] = true
		}
	}
	for route, found := range want {
		if !found {
			t.Errorf("route not registered: %s", route)
		}
	}
}

// stubAdminHandler satisfies handlerInterface.AdminHandler just enough to
// register routes: RequirePermission only needs to return a no-op middleware
// at registration time (it's never invoked in this test).
type stubAdminHandler struct {
	handlerInterface.AdminHandler
}

func (stubAdminHandler) RequirePermission(key domain.PermissionKey) gin.HandlerFunc {
	return func(c *gin.Context) {}
}

func (stubAdminHandler) RequireStaff() gin.HandlerFunc {
	return func(c *gin.Context) {}
}

func (stubAdminHandler) RequireStaffForWrites() gin.HandlerFunc {
	return func(c *gin.Context) {}
}

func (stubAdminHandler) RequireOwner(domain.OwnedResource, func(*gin.Context) string) gin.HandlerFunc {
	return func(c *gin.Context) {}
}

// The enquiry-mode admin routes register without a gin path conflict next to
// the real neighbouring /api/admin registrations, and are in the route tree.
func TestEnquiryModeAdminRoutes_NoGinConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("enquiry-mode route registration panicked: %v", r)
		}
	}()

	engine := gin.New()
	dummy := func(c *gin.Context) {}
	admin := engine.Group("/api/admin")
	admin.Group("/departments").GET("/:department_id", dummy)
	admin.Group("/platform-users").GET("/", dummy)
	admin.GET("/dashboard/stats", dummy)
	BookingPlatformAdminRoutes(admin, stubAdminHandler{}, handler.NewBookingPlatformAdminHandler(nil, nil, nil))
	EnquiryModeAdminRoutes(admin, stubAdminHandler{}, handler.NewEnquiryModeAdminHandler(nil))

	want := map[string]bool{"GET /api/admin/enquiry-modes": false, "PUT /api/admin/enquiry-modes": false}
	for _, r := range engine.Routes() {
		if _, ok := want[r.Method+" "+r.Path]; ok {
			want[r.Method+" "+r.Path] = true
		}
	}
	for route, found := range want {
		if !found {
			t.Errorf("route not registered: %s", route)
		}
	}
}
