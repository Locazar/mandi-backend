package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// Seller endpoints for the service desk: start a walk-in now, change the
// provider, and record the optional visit summary after a service is done.
// They live on their own paths (/walk-ins, /assignments, /visits) so they can
// never collide with /bookings/:id/:action.

type startWalkInRequest struct {
	ServiceIDs []string `json:"service_ids"`
	ResourceID string   `json:"resource_id"`
	Name       string   `json:"name"`
	Phone      string   `json:"phone"`
}

// StartWalkIn creates a walk-in whose service starts immediately. It holds no
// slot, so booked appointments are never moved or blocked.
func (h *BookingSellerHandler) StartWalkIn(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	var req startWalkInRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	b, err := h.booking.StartWalkIn(c.Request.Context(), interfaces.StartWalkInInput{
		ShopID:     shopID,
		ServiceIDs: req.ServiceIDs,
		ResourceID: req.ResourceID,
		Name:       req.Name,
		Phone:      req.Phone,
	})
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to start walk-in", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusCreated, "Walk-in started", b)
}

type assignResourceRequest struct {
	ResourceID string `json:"resource_id" binding:"required"`
}

// AssignResource changes who is providing the service for a booking.
func (h *BookingSellerHandler) AssignResource(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	var req assignResourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	b, err := h.booking.AssignResource(c.Request.Context(), shopID, c.Param("id"), req.ResourceID)
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to change provider", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Provider updated", b)
}

// GetVisit returns the visit record and customer feedback for a booking.
func (h *BookingSellerHandler) GetVisit(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	d, err := h.booking.GetVisit(c.Request.Context(), shopID, c.Param("id"))
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to load visit", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Visit", d)
}

type saveVisitRequest struct {
	Lines           []domain.VisitLine `json:"lines"`
	DiscountMinor   int64              `json:"discount_minor"`
	PaymentMethod   string             `json:"payment_method"`
	PrivateNote     string             `json:"private_note"`
	RebookAfterDays int                `json:"rebook_after_days"`
}

// SaveVisit stores the optional bill, payment method, private note and
// rebook reminder for a completed booking. Every field is optional.
func (h *BookingSellerHandler) SaveVisit(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	var req saveVisitRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	v, err := h.booking.SaveVisit(c.Request.Context(), shopID, c.Param("id"), interfaces.SaveVisitInput{
		Lines:           req.Lines,
		DiscountMinor:   req.DiscountMinor,
		PaymentMethod:   req.PaymentMethod,
		PrivateNote:     req.PrivateNote,
		RebookAfterDays: req.RebookAfterDays,
	})
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to save visit", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Visit saved", v)
}
