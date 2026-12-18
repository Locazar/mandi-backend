package routes

import (
	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	handlerInterface "github.com/rohit221990/mandi-backend/pkg/api/handler/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/api/middleware"
	"github.com/rohit221990/mandi-backend/pkg/domain"
)

// ServiceTypeRoutes registers services that are not products. Additive: its
// own prefix (/seller/service-types), so it cannot collide with the existing
// /seller/booking routes.
func ServiceTypeRoutes(api *gin.RouterGroup, mw middleware.Middleware, h *handler.ServiceTypeHandler) {
	sel := api.Group("/seller/service-types", mw.AuthenticateAdmin())
	{
		sel.GET("", h.List)
		sel.POST("/:sub_category_id", h.Add)
	}
}

// ServiceTypeAdminRoutes registers the admin portal's control over which
// sub-categories are services. Mounted under /api/admin.
func ServiceTypeAdminRoutes(api *gin.RouterGroup, adminHandler handlerInterface.AdminHandler, h *handler.ServiceTypeHandler) {
	grp := api.Group("/service-types", adminHandler.RequirePermission(domain.PermCanManageCatalog))
	{
		grp.GET("", h.AdminList)
		grp.PUT("/:sub_category_id", h.AdminSetKind)
	}
}
