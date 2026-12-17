package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/service/walkincheckin"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// WalkInCheckinHandler serves the walk-in QR: the public form a customer
// submits after scanning, and the seller's walk-in list. Errors use the same
// {"error":{"code","message"}} shape as table booking.
type WalkInCheckinHandler struct {
	svc   *walkincheckin.Service
	admin interfaces.BookingAdminUseCase
}

func NewWalkInCheckinHandler(svc *walkincheckin.Service, admin interfaces.BookingAdminUseCase) *WalkInCheckinHandler {
	return &WalkInCheckinHandler{svc: svc, admin: admin}
}

func wicErr(c *gin.Context, status int, code, msg string) {
	c.JSON(status, gin.H{"error": gin.H{"code": code, "message": msg}})
}

// Submit is the public form: only the phone number is required.
func (h *WalkInCheckinHandler) Submit(c *gin.Context) {
	var in struct {
		Name     string `json:"name"`
		Phone    string `json:"phone"`
		Query    string `json:"query"`
		Occasion string `json:"occasion"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		wicErr(c, http.StatusBadRequest, "INVALID_INPUT", "Invalid request")
		return
	}
	phone, ok := normalizeIndianMobile(in.Phone)
	if !ok {
		wicErr(c, http.StatusBadRequest, "INVALID_PHONE", errPhoneInvalid.Error())
		return
	}
	got, err := h.svc.Submit(c.Request.Context(), c.Param("shop_id"), in.Name, phone, in.Query, in.Occasion)
	switch {
	case err == nil:
		// Only what the customer needs back; never the seller's list.
		c.JSON(http.StatusCreated, gin.H{"data": gin.H{"id": got.ID, "name": got.Name}})
	case errors.Is(err, walkincheckin.ErrNoShop):
		wicErr(c, http.StatusNotFound, "NOT_FOUND", "This shop was not found")
	case errors.Is(err, walkincheckin.ErrBusy):
		wicErr(c, http.StatusTooManyRequests, "BUSY", "Too many people are checking in right now. Please tell the staff.")
	default:
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Something went wrong. Please try again.")
	}
}

func (h *WalkInCheckinHandler) sellerShop(c *gin.Context) (string, bool) {
	adminID := c.GetString("userId")
	if adminID == "" {
		wicErr(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Please sign in")
		return "", false
	}
	shop, err := h.admin.ShopIDForAdmin(c.Request.Context(), adminID)
	if err != nil || shop == "" {
		wicErr(c, http.StatusNotFound, "NOT_FOUND", "No shop found for this seller")
		return "", false
	}
	return shop, true
}

// SellerList is the walk-in list: ?status=waiting (default) or done.
func (h *WalkInCheckinHandler) SellerList(c *gin.Context) {
	shop, ok := h.sellerShop(c)
	if !ok {
		return
	}
	which := strings.ToLower(c.DefaultQuery("status", "waiting"))
	if which != "waiting" && which != "done" {
		wicErr(c, http.StatusBadRequest, "INVALID_INPUT", "status must be waiting or done")
		return
	}
	items, waiting, err := h.svc.List(c.Request.Context(), shop, which)
	if err != nil {
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Something went wrong. Please try again.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"items": items, "waiting": waiting}})
}

// SellerAction marks a check-in attended, dismissed or waiting again.
func (h *WalkInCheckinHandler) SellerAction(c *gin.Context) {
	shop, ok := h.sellerShop(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		wicErr(c, http.StatusBadRequest, "INVALID_INPUT", "Invalid check-in")
		return
	}
	got, err := h.svc.Act(c.Request.Context(), shop, id, c.Param("action"))
	switch {
	case err == nil:
		c.JSON(http.StatusOK, gin.H{"data": got})
	case errors.Is(err, walkincheckin.ErrNotFound):
		wicErr(c, http.StatusNotFound, "NOT_FOUND", "Check-in not found")
	case errors.Is(err, walkincheckin.ErrBadInput):
		wicErr(c, http.StatusBadRequest, "INVALID_INPUT", "Unknown action")
	default:
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Something went wrong. Please try again.")
	}
}
