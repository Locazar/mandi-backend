package routes

import (
	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	handlerInterface "github.com/rohit221990/mandi-backend/pkg/api/handler/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/domain"
)

// EnquiryModeAdminRoutes registers the admin-only switch for availability-only
// enquiries, behind the catalog permission.
func EnquiryModeAdminRoutes(api *gin.RouterGroup, adminHandler handlerInterface.AdminHandler, h *handler.EnquiryModeAdminHandler) {
	grp := api.Group("/enquiry-modes", adminHandler.RequirePermission(domain.PermCanManageCatalog))
	{
		grp.GET("", h.List)
		grp.PUT("", h.Set)
	}
}
