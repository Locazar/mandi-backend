package routes

import (
	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	"github.com/rohit221990/mandi-backend/pkg/api/middleware"
)

// BookingRoutes registers the booking & appointment API.
//
//   - publicAPI  = engine.Group("/api")        — customer endpoints (optional auth)
//   - rootEngine = the bare engine             — public-by-code status endpoints
//
// The booking system is additive and isolated; nothing here alters existing
// routes. All operational rules come from the config system (BOOKING_PLAN.md §1).
func BookingRoutes(
	api *gin.RouterGroup,
	mw middleware.Middleware,
	publicH *handler.BookingPublicHandler,
	sellerH *handler.BookingSellerHandler,
) {
	// ── Customer / public ────────────────────────────────────────────────
	// Everything lives under a dedicated /api/booking namespace so it can never
	// collide with the existing /api/shops/:admin_id group (gin forbids two
	// different param names on the same path segment).
	bk := api.Group("/booking")
	{
		bk.GET("/shops/:shop_id/config", publicH.GetShopBookingConfig)
		bk.GET("/shops/:shop_id/services", publicH.ListShopServices)
		bk.GET("/shops/:shop_id/availability", publicH.GetAvailability)

		// Batch: which services across these shops are bookable right now
		// (seller enabled the service + booking is on). Powers home "Book".
		bk.GET("/bookable", publicH.ListBookable)

		// Create endpoints accept an optional customer token (AuthenticateUser
		// also admits admins); customer_id is read from context when present.
		bk.POST("/create", mw.AuthenticateUser(), publicH.CreateBooking)
		bk.POST("/token", mw.AuthenticateUser(), publicH.CreateToken)

		// Public status page by code — no auth (unguessable base62 code).
		pub := bk.Group("/public/b")
		{
			pub.GET("/:code", publicH.GetStatus)
			pub.POST("/:code/cancel", publicH.CancelByCode)
			pub.POST("/:code/checkin", publicH.CheckinByCode)
		}
	}

	// ── Seller ───────────────────────────────────────────────────────────
	seller := api.Group("/seller/booking", mw.AuthenticateAdmin())
	{
		seller.GET("/settings", sellerH.GetSettings)
		seller.PUT("/settings", sellerH.PutSettings)

		seller.GET("/subcategories", sellerH.ListSubCategories)
		seller.GET("/services", sellerH.ListServices)
		seller.POST("/services", sellerH.EnableService)

		seller.GET("/resources", sellerH.ListResources)
		seller.POST("/resources", sellerH.UpsertResource)

		seller.POST("/availability", sellerH.SetAvailabilityRule)

		seller.GET("/bookings", sellerH.ListBookings)
		seller.POST("/bookings", sellerH.CreateWalkIn)
		seller.POST("/bookings/:id/:action", sellerH.BookingAction)
	}
}
