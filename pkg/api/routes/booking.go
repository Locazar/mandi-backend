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
	shops := api.Group("/shops")
	{
		shops.GET("/:id/booking-config", publicH.GetShopBookingConfig)
		shops.GET("/:id/booking-services", publicH.ListShopServices)
		shops.GET("/:id/availability", publicH.GetAvailability)
	}

	// Create endpoints accept an optional customer token (AuthenticateUser also
	// admits admins); customer_id is read from context when present.
	api.POST("/bookings", mw.AuthenticateUser(), publicH.CreateBooking)
	api.POST("/bookings/token", mw.AuthenticateUser(), publicH.CreateToken)

	// Public status page by code — no auth (unguessable base62 code).
	pub := api.Group("/public/b")
	{
		pub.GET("/:code", publicH.GetStatus)
		pub.POST("/:code/cancel", publicH.CancelByCode)
		pub.POST("/:code/checkin", publicH.CheckinByCode)
	}

	// ── Seller ───────────────────────────────────────────────────────────
	seller := api.Group("/seller/booking", mw.AuthenticateAdmin())
	{
		seller.GET("/settings", sellerH.GetSettings)
		seller.PUT("/settings", sellerH.PutSettings)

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
