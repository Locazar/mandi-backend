package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/service/enquirymode"
	"gorm.io/gorm"
)

// EnquiryModeAdminHandler lets an admin choose, per department, category or
// sub-category, whether customers negotiate a price or only ask availability
// (for example Food & Dining).
type EnquiryModeAdminHandler struct {
	db *gorm.DB
}

func NewEnquiryModeAdminHandler(db *gorm.DB) *EnquiryModeAdminHandler {
	return &EnquiryModeAdminHandler{db: db}
}

// List returns every row that has an explicit setting.
func (h *EnquiryModeAdminHandler) List(c *gin.Context) {
	items, err := enquirymode.List(c.Request.Context(), h.db)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load enquiry modes", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Enquiry modes", items)
}

type setEnquiryModeRequest struct {
	Level string `json:"level" binding:"required"` // department | category | sub_category
	ID    string `json:"id" binding:"required"`
	Mode  string `json:"mode"` // AVAILABILITY_ONLY | NEGOTIATION | INHERIT (or empty)
}

// Set changes one row's mode. Apps pick it up within about a minute (the
// resolver cache), with no app release.
func (h *EnquiryModeAdminHandler) Set(c *gin.Context) {
	var req setEnquiryModeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	switch err := enquirymode.Set(c.Request.Context(), h.db, req.Level, req.ID, req.Mode); {
	case err == nil:
		response.SuccessResponse(c, http.StatusOK, "Enquiry mode saved", nil)
	case errors.Is(err, enquirymode.ErrInvalid):
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid enquiry mode request", err, nil)
	case errors.Is(err, enquirymode.ErrNotFound):
		response.ErrorResponse(c, http.StatusNotFound, "That department, category or sub-category was not found", err, nil)
	default:
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to save enquiry mode", err, nil)
	}
}
