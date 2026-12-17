package routes

import (
	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	handlerInterface "github.com/rohit221990/mandi-backend/pkg/api/handler/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/api/middleware"
	"github.com/rohit221990/mandi-backend/pkg/domain"
)

// TableBookingRoutes registers restaurant table booking. It is additive:
// everything sits under its own /table-booking prefixes, so it cannot collide
// with the appointment routes (/booking, /seller/booking).
func TableBookingRoutes(api *gin.RouterGroup, mw middleware.Middleware, h *handler.TableBookingHandler) {
	// Customer. Browsing is public; booking needs a signed-in customer.
	tb := api.Group("/table-booking")
	{
		tb.GET("/shops/:shop_id/config", h.Config)
		tb.GET("/shops/:shop_id/availability", h.Availability)
		tb.GET("/shops/:shop_id/dates", h.OpenDates)
		tb.GET("/shops/:shop_id/reviews", h.ShopReviews)

		auth := tb.Group("", mw.AuthenticateUser())
		auth.POST("/bookings", h.Create)
		auth.GET("/me/bookings", h.MyBookings)
		auth.PATCH("/bookings/:id", h.Modify)
		auth.POST("/bookings/:id/cancel", h.Cancel)
		auth.POST("/bookings/:id/review", h.CreateReview)
	}

	// Seller (restaurant owner). The shop comes from the signed-in seller.
	sel := api.Group("/seller/table-booking", mw.AuthenticateAdmin())
	{
		sel.GET("/access", h.SellerAccess)
		sel.GET("/features", h.SellerFeatures)
		sel.GET("/settings", h.SellerGetSettings)
		sel.PUT("/settings", h.SellerPutSettings)
		sel.GET("/templates", h.SellerGetTemplates)
		sel.PUT("/templates", h.SellerPutTemplates)
		sel.GET("/slots", h.SellerSlots)
		sel.GET("/bookings", h.SellerBookings)
		sel.POST("/bookings/:id/:action", h.SellerAction)
		sel.POST("/walk-ins", h.SellerWalkIn)
		sel.POST("/overrides", h.SellerOverride)
		sel.GET("/reports", h.SellerReport)
		sel.GET("/reviews", h.SellerReviews)
		sel.POST("/reviews/:id/reply", h.SellerReplyReview)
	}
}

// TableBookingAdminRoutes registers the admin-portal switch that enables table
// booking per shop, gated like the appointment switch.
func TableBookingAdminRoutes(api *gin.RouterGroup, adminHandler handlerInterface.AdminHandler, h *handler.TableBookingHandler) {
	grp := api.Group("/table-booking", adminHandler.RequirePermission(domain.PermCanManageSettings))
	{
		grp.GET("/shops", h.AdminListShops)
		grp.PUT("/shops/:shop_id/access", h.AdminSetAccess)
	}
}

// ShopFeatureAdminRoutes registers the admin's feature controls: the catalog,
// per-plan features and per-shop overrides.
func ShopFeatureAdminRoutes(api *gin.RouterGroup, adminHandler handlerInterface.AdminHandler, h *handler.ShopFeaturesHandler) {
	grp := api.Group("/shop-features", adminHandler.RequirePermission(domain.PermCanManageSettings))
	{
		grp.GET("/catalog", h.Catalog)
		grp.GET("/shops", h.Shops)
		grp.PUT("/shops/:shop_id/:key", h.SetShopFeature)
		grp.GET("/plans", h.Plans)
		grp.PUT("/plans/:plan_id", h.SetPlanFeatures)
	}
}
