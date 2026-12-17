package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/service/shopfeatures"
)

// ShopFeaturesHandler is the admin's control over sellable features: which
// features exist, which a subscription plan includes, and the per-shop
// overrides. It uses the feature store installed at start-up.
type ShopFeaturesHandler struct{}

func NewShopFeaturesHandler() *ShopFeaturesHandler { return &ShopFeaturesHandler{} }

func (h *ShopFeaturesHandler) store(c *gin.Context) *shopfeatures.Store {
	st := shopfeatures.Default()
	if st == nil {
		response.ErrorResponse(c, http.StatusServiceUnavailable, "Features are not available right now", nil, nil)
	}
	return st
}

// Catalog lists every feature.
func (h *ShopFeaturesHandler) Catalog(c *gin.Context) {
	response.SuccessResponse(c, http.StatusOK, "Features", shopfeatures.Catalog)
}

// Shops lists shops with each feature's state.
func (h *ShopFeaturesHandler) Shops(c *gin.Context) {
	st := h.store(c)
	if st == nil {
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "25"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	rows, err := st.ListShops(c.Request.Context(), c.Query("q"), limit, offset)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to list shops", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Shops", rows)
}

// SetShopFeature sets (true/false) or clears (null) a feature for one shop.
func (h *ShopFeaturesHandler) SetShopFeature(c *gin.Context) {
	st := h.store(c)
	if st == nil {
		return
	}
	var in struct {
		Enabled *bool `json:"enabled"` // null = follow the plan
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid request", err, nil)
		return
	}
	by := c.GetString("userId")
	if err := st.SetOverride(c.Request.Context(), c.Param("shop_id"), c.Param("key"), in.Enabled, by); err != nil {
		if errors.Is(err, shopfeatures.ErrUnknownFeature) {
			response.ErrorResponse(c, http.StatusBadRequest, "Unknown feature", err, nil)
			return
		}
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to save", err, nil)
		return
	}
	states, _ := st.Effective(c.Request.Context(), c.Param("shop_id"))
	response.SuccessResponse(c, http.StatusOK, "Saved", states[c.Param("key")])
}

// Plans returns the features each subscription plan includes.
func (h *ShopFeaturesHandler) Plans(c *gin.Context) {
	st := h.store(c)
	if st == nil {
		return
	}
	m, err := st.PlanFeatures(c.Request.Context())
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load plans", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Plan features", m)
}

// SetPlanFeatures replaces the features a plan includes.
func (h *ShopFeaturesHandler) SetPlanFeatures(c *gin.Context) {
	st := h.store(c)
	if st == nil {
		return
	}
	var in struct {
		Features []string `json:"features"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid request", err, nil)
		return
	}
	if err := st.SetPlanFeatures(c.Request.Context(), c.Param("plan_id"), in.Features); err != nil {
		switch {
		case errors.Is(err, shopfeatures.ErrUnknownFeature):
			response.ErrorResponse(c, http.StatusBadRequest, "Unknown feature", err, nil)
		case errors.Is(err, gorm.ErrRecordNotFound):
			response.ErrorResponse(c, http.StatusNotFound, "Plan not found", err, nil)
		default:
			response.ErrorResponse(c, http.StatusInternalServerError, "Failed to save", err, nil)
		}
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Saved", in.Features)
}
