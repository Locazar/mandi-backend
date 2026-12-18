package routes

import (
	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	"github.com/rohit221990/mandi-backend/pkg/api/middleware"
)

// WalkInCheckinRoutes registers the walk-in QR. Additive: its own prefixes
// (/walk-in-checkins, /seller/walk-in-checkins), so it cannot collide with
// the appointment or table-booking routes.
func WalkInCheckinRoutes(api *gin.RouterGroup, mw middleware.Middleware, h *handler.WalkInCheckinHandler, staff *handler.WalkInStaffHandler) {
	// Public: a customer who scanned the QR needs no account, only a phone number.
	api.POST("/walk-in-checkins/shops/:shop_id", h.Submit)

	sel := api.Group("/seller/walk-in-checkins", mw.AuthenticateAdmin())
	{
		sel.GET("", h.SellerList)
		sel.GET("/link", h.SellerLink)
		sel.POST("/:id/:action", h.SellerAction)
	}

	// Staff board. The manager (seller app) manages the private link; staff
	// open it without an account. Own prefixes, so nothing here can clash.
	mgr := api.Group("/seller/walk-in-staff", mw.AuthenticateAdmin())
	{
		mgr.GET("", staff.Status)
		mgr.POST("", staff.CreateLink)
		mgr.DELETE("", staff.RevokeLink)
	}
	sb := api.Group("/walk-in-staff/:token")
	{
		sb.GET("/board", staff.Board)
		sb.POST("/walk-ins/:id/seat", staff.Seat)
		sb.POST("/bookings/:id/:action", staff.BookingAction)
	}
}
