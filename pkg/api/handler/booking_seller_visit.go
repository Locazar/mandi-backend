package handler

import (
	"net/http"
	"time"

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
	// Queue true puts the walk-in in the waiting list instead of starting them.
	Queue bool `json:"queue"`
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
		Queue:      req.Queue,
	})
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to start walk-in", err, nil)
		return
	}
	if req.Queue {
		response.SuccessResponse(c, http.StatusCreated, "Walk-in added to the queue", b)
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

// GetCustomerHistory returns the customer's visit count, "customer since" date
// and latest completed visits for a booking at the caller's shop.
func (h *BookingSellerHandler) GetCustomerHistory(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	d, err := h.booking.CustomerHistory(c.Request.Context(), shopID, c.Param("id"))
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to load customer history", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Customer history", d)
}

type createBlockRequest struct {
	Start      string `json:"start" binding:"required"` // RFC3339
	End        string `json:"end" binding:"required"`   // RFC3339
	Reason     string `json:"reason"`
	ResourceID string `json:"resource_id"`
}

// CreateBlock takes a stretch of time off the calendar. It is refused with
// 409 while live bookings fall inside it.
func (h *BookingSellerHandler) CreateBlock(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	var req createBlockRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	start, err := time.Parse(time.RFC3339, req.Start)
	if err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid start time (RFC3339)", err, nil)
		return
	}
	end, err := time.Parse(time.RFC3339, req.End)
	if err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid end time (RFC3339)", err, nil)
		return
	}
	b, err := h.booking.CreateBlock(c.Request.Context(), shopID, interfaces.CreateBlockInput{
		Start: start, End: end, Reason: req.Reason, ResourceID: req.ResourceID,
	})
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to block time", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusCreated, "Time blocked", b)
}

// ListBlocks returns the blocks overlapping the inclusive day range
// ?from=YYYY-MM-DD&to=YYYY-MM-DD (shop time zone).
func (h *BookingSellerHandler) ListBlocks(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	loc := time.UTC
	if cfg, err := h.config.Resolve(c.Request.Context(), interfaces.ConfigScope{ShopID: shopID}); err == nil {
		if l, lerr := time.LoadLocation(cfg.String("booking.timezone")); lerr == nil {
			loc = l
		}
	}
	from, err := time.ParseInLocation("2006-01-02", c.Query("from"), loc)
	if err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid from date (YYYY-MM-DD)", err, nil)
		return
	}
	to, err := time.ParseInLocation("2006-01-02", c.Query("to"), loc)
	if err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid to date (YYYY-MM-DD)", err, nil)
		return
	}
	end := to.AddDate(0, 0, 1)
	if !end.After(from) || end.Sub(from) > maxBookingRangeDays*24*time.Hour {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid date range", nil, nil)
		return
	}
	blocks, err := h.booking.ListBlocks(c.Request.Context(), shopID, from, end)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to list blocks", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Blocks", blocks)
}

// DeleteBlock lifts a block.
func (h *BookingSellerHandler) DeleteBlock(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	if err := h.booking.DeleteBlock(c.Request.Context(), shopID, c.Param("id")); err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to remove block", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Block removed", nil)
}

type proposeTimeRequest struct {
	Start string `json:"start" binding:"required"` // RFC3339
}

// ProposeTime offers the customer another time for a booking or request.
func (h *BookingSellerHandler) ProposeTime(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	var req proposeTimeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	start, err := time.Parse(time.RFC3339, req.Start)
	if err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid start time (RFC3339)", err, nil)
		return
	}
	b, err := h.booking.ProposeTime(c.Request.Context(), c.Param("id"), shopID, start.UTC())
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to propose a new time", err, bookingErrData(err))
		return
	}
	response.SuccessResponse(c, http.StatusOK, "New time proposed", b)
}

// GetResponseScore shows how reliably the shop answers booking requests.
func (h *BookingSellerHandler) GetResponseScore(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	score, err := h.booking.ResponseScore(c.Request.Context(), shopID)
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to load response score", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Response score", score)
}

// GetLateOptions describes the choices for a customer who arrived late.
func (h *BookingSellerHandler) GetLateOptions(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	o, err := h.booking.LateOptions(c.Request.Context(), c.Param("id"), shopID)
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to load late options", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Late options", o)
}

type lateActionRequest struct {
	Action string `json:"action" binding:"required"` // SHORTEN | FULL | NEXT_SLOT
}

// ApplyLateAction carries out the owner's choice for a late customer.
func (h *BookingSellerHandler) ApplyLateAction(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	var req lateActionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	b, err := h.booking.ApplyLateAction(c.Request.Context(), c.Param("id"), shopID, req.Action)
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to apply the choice", err, bookingErrData(err))
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking updated", b)
}

type lateDecisionRequest struct {
	Decision string `json:"decision" binding:"required"` // ALLOW | RESCHEDULE
}

// DecideRunningLate answers a customer's "I'm running late".
func (h *BookingSellerHandler) DecideRunningLate(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	var req lateDecisionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	b, err := h.booking.DecideRunningLate(c.Request.Context(), c.Param("id"), shopID, req.Decision)
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to answer", err, bookingErrData(err))
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking updated", b)
}

// UndoNoShow reverses a wrongly marked no-show (within the undo window).
func (h *BookingSellerHandler) UndoNoShow(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	b, err := h.booking.UndoNoShow(c.Request.Context(), c.Param("id"), shopID)
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to undo the no-show", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "No-show undone", b)
}

// WaitMore holds off the "mark as no-show?" prompt for a few more minutes.
func (h *BookingSellerHandler) WaitMore(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	b, err := h.booking.WaitMore(c.Request.Context(), c.Param("id"), shopID)
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to wait", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Waiting", b)
}
