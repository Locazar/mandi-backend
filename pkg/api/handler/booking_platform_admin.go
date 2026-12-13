package handler

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// BookingPlatformAdminHandler lets the admin portal manage PLATFORM-level
// booking config — today just the shared default cancel reasons every seller
// sees, kept separate from the seller-facing BookingSellerHandler because it
// is gated by canManageSettings, not shop ownership.
type BookingPlatformAdminHandler struct {
	config interfaces.BookingConfigUseCase
}

func NewBookingPlatformAdminHandler(config interfaces.BookingConfigUseCase) *BookingPlatformAdminHandler {
	return &BookingPlatformAdminHandler{config: config}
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
