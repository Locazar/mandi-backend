package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingaccess"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// BookingPlatformAdminHandler lets the admin portal manage PLATFORM-level
// booking config — today just the shared default cancel reasons every seller
// sees, kept separate from the seller-facing BookingSellerHandler because it
// is gated by canManageSettings, not shop ownership.
type BookingPlatformAdminHandler struct {
	config interfaces.BookingConfigUseCase
	access *bookingaccess.Store
}

func NewBookingPlatformAdminHandler(config interfaces.BookingConfigUseCase, access *bookingaccess.Store) *BookingPlatformAdminHandler {
	return &BookingPlatformAdminHandler{config: config, access: access}
}

// ListShops lists shops with whether appointment booking is enabled for each.
// Query: search, status (allowed | not_allowed), page, limit.
func (h *BookingPlatformAdminHandler) ListShops(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "25"))
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 25
	}
	rows, total, err := h.access.List(c.Request.Context(), bookingaccess.ListFilter{
		Search: c.Query("search"),
		Status: c.Query("status"),
		Limit:  limit,
		Offset: (page - 1) * limit,
	})
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to list shops", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking access", gin.H{
		"shops": rows, "total": total, "page": page, "limit": limit,
	})
}

type setShopAccessRequest struct {
	Allowed *bool `json:"allowed" binding:"required"`
}

// SetShopAccess switches appointment booking on or off for one shop.
func (h *BookingPlatformAdminHandler) SetShopAccess(c *gin.Context) {
	shopID := strings.TrimSpace(c.Param("shop_id"))
	var req setShopAccessRequest
	if shopID == "" || c.ShouldBindJSON(&req) != nil || req.Allowed == nil {
		response.ErrorResponse(c, http.StatusBadRequest, "shop_id and allowed are required", nil, nil)
		return
	}
	ok, err := h.access.ShopExists(c.Request.Context(), shopID)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to check the shop", err, nil)
		return
	}
	if !ok {
		response.ErrorResponse(c, http.StatusNotFound, "Shop not found", nil, nil)
		return
	}
	if err := h.access.Set(c.Request.Context(), shopID, *req.Allowed, c.GetString("userId")); err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to save", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking access saved", gin.H{"shop_id": shopID, "allowed": *req.Allowed})
}

// GetCancelReasons returns the current platform-wide default cancel reasons.
func (h *BookingPlatformAdminHandler) GetCancelReasons(c *gin.Context) {
	cfg, err := h.config.Resolve(c.Request.Context(), interfaces.ConfigScope{})
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to resolve config", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Cancel reasons", gin.H{
		"reasons": cfg.StringSlice("booking.cancelReasons"),
	})
}

type putCancelReasonsRequest struct {
	Reasons []string `json:"reasons" binding:"required"`
}

// PutCancelReasons replaces the platform-wide default cancel reasons.
func (h *BookingPlatformAdminHandler) PutCancelReasons(c *gin.Context) {
	var req putCancelReasonsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	reasons := make([]any, 0, len(req.Reasons))
	for _, r := range req.Reasons {
		if r = strings.TrimSpace(r); r != "" {
			reasons = append(reasons, r)
		}
	}
	updatedBy := c.GetString("userId")
	err := h.config.SetOverride(c.Request.Context(), domain.ConfigLevelPlatform, "",
		map[string]any{"booking.cancelReasons": reasons}, updatedBy)
	if err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Failed to save cancel reasons", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Cancel reasons saved", gin.H{"reasons": reasons})
}

// ListTypes is the catalogue of appointment types an admin can give a shop.
func (h *BookingPlatformAdminHandler) ListTypes(c *gin.Context) {
	types, err := h.access.AllTypes(c.Request.Context())
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load appointment types", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Appointment types", types)
}

type setShopTypesRequest struct {
	Types []string `json:"types"`
}

// SetShopTypes replaces the appointment types a shop has. Several are allowed;
// with more than one the seller gets a picker when opening Appointments.
func (h *BookingPlatformAdminHandler) SetShopTypes(c *gin.Context) {
	shopID := strings.TrimSpace(c.Param("shop_id"))
	var req setShopTypesRequest
	if shopID == "" || c.ShouldBindJSON(&req) != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "shop_id and types are required", nil, nil)
		return
	}
	ok, err := h.access.ShopExists(c.Request.Context(), shopID)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to check the shop", err, nil)
		return
	}
	if !ok {
		response.ErrorResponse(c, http.StatusNotFound, "Shop not found", nil, nil)
		return
	}
	switch err := h.access.SetShopTypes(c.Request.Context(), shopID, req.Types, c.GetString("userId")); {
	case err == nil:
		response.SuccessResponse(c, http.StatusOK, "Appointment types saved", gin.H{"shop_id": shopID, "types": req.Types})
	case errors.Is(err, bookingaccess.ErrInvalidType):
		response.ErrorResponse(c, http.StatusBadRequest, "Unknown appointment type", err, nil)
	default:
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to save", err, nil)
	}
}
