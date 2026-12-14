package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// GetFeedback returns what the public feedback page needs (no auth; the
// unguessable booking code is the authorization, as for the status page).
func (h *BookingPublicHandler) GetFeedback(c *gin.Context) {
	p, err := h.booking.GetFeedbackPage(c.Request.Context(), c.Param("code"))
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Booking not found", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Feedback", p)
}

type submitFeedbackRequest struct {
	Rating  int      `json:"rating" binding:"required"`
	Tags    []string `json:"tags"`
	Comment string   `json:"comment"`
}

// SubmitFeedback stores the customer's rating for a completed visit. One
// submission per booking.
func (h *BookingPublicHandler) SubmitFeedback(c *gin.Context) {
	var req submitFeedbackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Please choose a rating", err, nil)
		return
	}
	f, err := h.booking.SubmitFeedback(c.Request.Context(), c.Param("code"), interfaces.SubmitFeedbackInput{
		Rating:  req.Rating,
		Tags:    req.Tags,
		Comment: req.Comment,
	})
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to send feedback", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusCreated, "Thanks for your feedback", gin.H{"rating": f.Rating})
}
