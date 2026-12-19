package routes

import (
	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	"github.com/rohit221990/mandi-backend/pkg/api/middleware"
)

// SubCategoryAttributeRoutes serves the seller app's specification fields in
// one cached request. Own prefix (/seller/sub-categories), so it cannot clash
// with the admin catalog routes.
func SubCategoryAttributeRoutes(api *gin.RouterGroup, mw middleware.Middleware) {
	api.Group("/seller/sub-categories", mw.AuthenticateAdmin()).
		GET("/:sub_category_id/attributes", handler.SellerSubCategoryAttributes)
}
