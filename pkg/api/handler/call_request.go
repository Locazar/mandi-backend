package handler

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

type CallRequestHandler struct {
	uc interfaces.CallRequestUseCase
}

func NewCallRequestHandler(uc interfaces.CallRequestUseCase) *CallRequestHandler {
	return &CallRequestHandler{uc: uc}
}

// Submit handles a customer's callback request from the shop profile page.
// POST /api/public/call-requests  (no auth required — OTP verified on the client)
func (h *CallRequestHandler) Submit(ctx *gin.Context) {
	var req struct {
		ShopID        string `json:"shop_id" binding:"required"`
		ShopName      string `json:"shop_name"`
		CustomerName  string `json:"customer_name" binding:"required"`
		CustomerPhone string `json:"customer_phone" binding:"required"`
		PreferredTime string `json:"preferred_time" binding:"omitempty,oneof=now later_today tomorrow"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}

	shopID := strings.TrimSpace(req.ShopID)
	customerName := strings.TrimSpace(req.CustomerName)
	customerPhone := strings.TrimSpace(req.CustomerPhone)
	preferredTime := req.PreferredTime
	if preferredTime == "" {
		preferredTime = "now"
	}

	_, err := h.uc.Submit(ctx.Request.Context(), shopID, strings.TrimSpace(req.ShopName), customerName, customerPhone, preferredTime)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to send notification", err, nil)
		return
	}

	response.SuccessResponse(ctx, http.StatusCreated, "Callback request received. The seller has been notified.")
}
