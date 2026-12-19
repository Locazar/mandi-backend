package handler

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/service/subattrs"
)

// SellerSubCategoryAttributes returns a sub-category's attributes with every
// dropdown's options in one response, from the subattrs cache. It replaces
// the app's one-request-per-dropdown loading; the admin endpoints are
// unchanged.
func SellerSubCategoryAttributes(c *gin.Context) {
	store := subattrs.Default()
	if store == nil {
		wicErr(c, http.StatusServiceUnavailable, "UNAVAILABLE", "Please try again in a moment")
		return
	}
	id := strings.TrimSpace(c.Param("sub_category_id"))
	if id == "" {
		wicErr(c, http.StatusBadRequest, "BAD_REQUEST", "Please choose a sub-category")
		return
	}
	attrs, err := store.Get(c.Request.Context(), id)
	if err != nil {
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Could not load the specification fields. Please try again.")
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Sub-category attributes", attrs)
}
