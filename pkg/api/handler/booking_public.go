package handler

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/usecase"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// BookingPublicHandler serves the customer-facing booking endpoints.
type BookingPublicHandler struct {
	booking interfaces.BookingUseCase
	config  interfaces.BookingConfigUseCase
	admin   interfaces.BookingAdminUseCase
}

func NewBookingPublicHandler(
	booking interfaces.BookingUseCase,
	config interfaces.BookingConfigUseCase,
	admin interfaces.BookingAdminUseCase,
) *BookingPublicHandler {
	return &BookingPublicHandler{booking: booking, config: config, admin: admin}
}

// bookingErrStatus maps usecase sentinel errors to HTTP status codes.
func bookingErrStatus(err error) int {
	switch {
	case errors.Is(err, usecase.ErrBookingDisabled), errors.Is(err, usecase.ErrBookingPaused):
		return http.StatusConflict
	case errors.Is(err, usecase.ErrOutsideWindow), errors.Is(err, usecase.ErrTooManyActive),
		errors.Is(err, usecase.ErrQueueFull), errors.Is(err, usecase.ErrInvalidTransition):
		return http.StatusBadRequest
	case errors.Is(err, usecase.ErrSlotTaken):
		return http.StatusConflict
	case errors.Is(err, usecase.ErrNoResource):
		return http.StatusConflict
	case errors.Is(err, usecase.ErrBookingForbidden):
		return http.StatusNotFound // don't leak that a booking exists at another shop
	default:
		return http.StatusInternalServerError
	}
}

// GetShopBookingConfig returns the customer-safe resolved config subset.
func (h *BookingPublicHandler) GetShopBookingConfig(c *gin.Context) {
	shopID := c.Param("shop_id")
	cfg, err := h.config.Resolve(c.Request.Context(), interfaces.ConfigScope{ShopID: shopID})
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to resolve config", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking config", gin.H{
		"enabled":        cfg.Bool("booking.enabled"),
		"paused":         cfg.String("booking.pausedUntil"),
		"enabledModes":   cfg.StringSlice("booking.enabledModes"),
		"approvalMode":   cfg.String("booking.approvalMode"),
		"priceDisplay":   cfg.Bool("booking.priceDisplay"),
		"timezone":       cfg.String("booking.timezone"),
		"minLeadMin":     cfg.Int("booking.minLeadMin"),
		"maxAdvanceDays": cfg.Int("booking.maxAdvanceDays"),
	})
}

// ListShopServices returns a shop's active bookable services.
func (h *BookingPublicHandler) ListShopServices(c *gin.Context) {
	shopID := c.Param("shop_id")
	svcs, err := h.admin.ListServices(c.Request.Context(), shopID, true)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to list services", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking services", svcs)
}

// GetAvailability returns SLOT availability for a shop/service/date.
func (h *BookingPublicHandler) GetAvailability(c *gin.Context) {
	shopID := c.Param("shop_id")
	dateStr := c.Query("date")
	date, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid or missing date (YYYY-MM-DD)", err, nil)
		return
	}
	var serviceIDs []string
	if s := c.Query("serviceIds"); s != "" {
		serviceIDs = strings.Split(s, ",")
	}
	if len(serviceIDs) == 0 {
		response.ErrorResponse(c, http.StatusBadRequest, "serviceIds is required", errors.New("missing serviceIds"), nil)
		return
	}
	resourceID := c.Query("resourceId")

	slots, err := h.booking.AvailableSlots(c.Request.Context(), shopID, serviceIDs, resourceID, date)
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to compute availability", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Availability", slots)
}

type createBookingRequest struct {
	ShopID     string   `json:"shop_id" binding:"required"`
	ServiceIDs []string `json:"service_ids" binding:"required"`
	ResourceID string   `json:"resource_id"`
	Start      string   `json:"start" binding:"required"` // RFC3339
	Name       string   `json:"name"`
	Phone      string   `json:"phone"`
	Note       string   `json:"note"`
}

// CreateBooking creates a SLOT booking.
func (h *BookingPublicHandler) CreateBooking(c *gin.Context) {
	var req createBookingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	start, err := time.Parse(time.RFC3339, req.Start)
	if err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid start time (RFC3339)", err, nil)
		return
	}
	in := interfaces.CreateBookingInput{
		ShopID:        req.ShopID,
		ServiceIDs:    req.ServiceIDs,
		ResourceID:    req.ResourceID,
		Start:         start.UTC(),
		CustomerID:    c.GetString("userId"),
		CustomerName:  req.Name,
		CustomerPhone: req.Phone,
		Source:        domain.BookingSourceWeb,
		Note:          req.Note,
	}
	b, err := h.booking.CreateBooking(c.Request.Context(), in)
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to create booking", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusCreated, "Booking created", b)
}

type createTokenRequest struct {
	ShopID    string `json:"shop_id" binding:"required"`
	ServiceID string `json:"service_id" binding:"required"`
	Name      string `json:"name"`
	Phone     string `json:"phone"`
}

// CreateToken creates a TOKEN (queue) booking.
func (h *BookingPublicHandler) CreateToken(c *gin.Context) {
	var req createTokenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	b, err := h.booking.CreateToken(c.Request.Context(), req.ShopID, req.ServiceID,
		c.GetString("userId"), req.Name, req.Phone, domain.BookingSourceWeb)
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to get token", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusCreated, "Token created", b)
}

// GetStatus returns the public booking status by code (no auth).
func (h *BookingPublicHandler) GetStatus(c *gin.Context) {
	code := c.Param("code")
	b, err := h.booking.GetByCode(c.Request.Context(), code)
	if err != nil {
		response.ErrorResponse(c, http.StatusNotFound, "Booking not found", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking status", b)
}

// CancelByCode cancels a booking via its public code (no auth).
func (h *BookingPublicHandler) CancelByCode(c *gin.Context) {
	h.transitionByCode(c, domain.BookingCancelledByCustomer, domain.ActorCustomer)
}

// CheckinByCode marks "I'm here" via the public code (no auth).
func (h *BookingPublicHandler) CheckinByCode(c *gin.Context) {
	h.transitionByCode(c, domain.BookingCheckedIn, domain.ActorCustomer)
}

func (h *BookingPublicHandler) transitionByCode(c *gin.Context, to domain.BookingStatus, actor domain.BookingEventActor) {
	code := c.Param("code")
	b, err := h.booking.GetByCode(c.Request.Context(), code)
	if err != nil {
		response.ErrorResponse(c, http.StatusNotFound, "Booking not found", err, nil)
		return
	}
	updated, err := h.booking.Transition(c.Request.Context(), b.ID, "", to, actor, "via status page")
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to update booking", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking updated", updated)
}
