package handler

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	repoInterfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	notificationSvc "github.com/rohit221990/mandi-backend/pkg/service/notification"
	"github.com/rohit221990/mandi-backend/pkg/service/token"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"github.com/spf13/viper"
)

type CallRequestHandler struct {
	uc           interfaces.CallRequestUseCase
	tokenService token.TokenService
	userRepo     repoInterfaces.UserRepository
	list         func(ctx context.Context, limit int) ([]notificationSvc.CallRequestRecord, error)

	// requireOTP rejects requests without a verified phone
	// (CALL_REQUEST_REQUIRE_OTP=true). Off by default: switch it on only once
	// the web app that sends the customer's token is live.
	requireOTP bool
}

func NewCallRequestHandler(uc interfaces.CallRequestUseCase, ts token.TokenService, userRepo repoInterfaces.UserRepository) *CallRequestHandler {
	v := viper.GetString("CALL_REQUEST_REQUIRE_OTP")
	if v == "" {
		v = os.Getenv("CALL_REQUEST_REQUIRE_OTP")
	}
	return &CallRequestHandler{
		uc:           uc,
		tokenService: ts,
		userRepo:     userRepo,
		list:         notificationSvc.ListCallRequests,
		requireOTP:   strings.EqualFold(strings.TrimSpace(v), "true"),
	}
}

// phoneVerified reports whether the request carries the token of a customer
// who logged in by OTP with this same phone number, and why not when it does not.
func (h *CallRequestHandler) phoneVerified(ctx *gin.Context, phone string) (ok bool, why string, err error) {
	fields := strings.Fields(ctx.GetHeader("Authorization"))
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
		return false, "no login token sent", nil
	}
	claims, err := h.tokenService.VerifyToken(token.VerifyTokenRequest{TokenString: fields[1], UsedFor: token.User})
	if err != nil || claims.UserID == "" {
		return false, "login token invalid or expired", nil
	}
	user, err := h.userRepo.FindUserByUserID(ctx.Request.Context(), claims.UserID)
	if err != nil {
		return false, "", err
	}
	if !samePhone(user.Phone, phone) {
		return false, "phone does not match the logged-in customer", nil
	}
	return true, "", nil
}

// List returns the newest call requests for the admin portal.
// GET /api/admin/call-requests?limit=300 (platform staff only)
func (h *CallRequestHandler) List(ctx *gin.Context) {
	limit, err := strconv.Atoi(ctx.DefaultQuery("limit", "300"))
	if err != nil || limit < 1 || limit > 1000 {
		limit = 300
	}
	reqCtx, cancel := context.WithTimeout(ctx.Request.Context(), 20*time.Second)
	defer cancel()
	records, err := h.list(reqCtx, limit)
	if err != nil {
		log.Printf("ERROR [call_request] list failed: %v", err)
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to load call requests", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Call requests fetched", records)
}

// Submit handles a customer's callback request from the shop profile page.
// POST /api/public/call-requests — the customer's Bearer token is optional
// unless CALL_REQUEST_REQUIRE_OTP is on; it proves the phone was OTP verified.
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

	verified, why, err := h.phoneVerified(ctx, customerPhone)
	if err != nil {
		// A database hiccup must not lose the request: it still gets the push.
		log.Printf("WARN [call_request] could not check the customer's phone for shop %s: %v", shopID, err)
	} else if !verified {
		log.Printf("WARN [call_request] unverified request for shop %q: %s (refused=%v)", shopID, why, h.requireOTP)
	}
	if err == nil && !verified && h.requireOTP {
		response.ErrorResponse(ctx, http.StatusUnauthorized, "Please verify your phone number and try again.", errors.New("phone not verified"), nil)
		return
	}

	_, err = h.uc.Submit(ctx.Request.Context(), shopID, strings.TrimSpace(req.ShopName), customerName, customerPhone, preferredTime, verified)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to send notification", err, nil)
		return
	}

	response.SuccessResponse(ctx, http.StatusCreated, "Callback request received. The seller has been notified.")
}
