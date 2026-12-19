package routes

import (
	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	"github.com/rohit221990/mandi-backend/pkg/api/middleware"
)

// ServiceTypeRoutes registers services that are not products. Additive: its
// own prefix (/seller/service-types), so it cannot collide with the existing
// /seller/booking routes.
func ServiceTypeRoutes(api *gin.RouterGroup, mw middleware.Middleware, h *handler.ServiceTypeHandler) {
	sel := api.Group("/seller/service-types", mw.AuthenticateAdmin())
	{
		sel.GET("", h.List)
		sel.POST("/:sub_category_id", h.Add)
		sel.DELETE("/:sub_category_id", h.Remove)
	}
	// The questions and saved answers of the shop's own services (not part of
	// the paid add-without-product feature).
	attrs := api.Group("/seller/service-attributes", mw.AuthenticateAdmin())
	{
		attrs.GET("", h.MyAttributes)
		attrs.PUT("/:sub_category_id", h.SaveMyAttributes)
	}
}
