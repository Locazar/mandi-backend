package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/service/accountdeletion"
)

// DeleteAccountConfirmation is the word the seller must type to delete.
const DeleteAccountConfirmation = "DELETE"

type deleteAccountRequest struct {
	Confirm string `json:"confirm"`
}

// WithAccountDeletion enables DeleteAccount.
func (h *BookingSellerHandler) WithAccountDeletion(s *accountdeletion.Store) *BookingSellerHandler {
	h.accounts = s
	return h
}

// DeleteAccount permanently deletes the signed-in seller's account and takes
// their shop offline. The body must be {"confirm":"DELETE"}, so a stray call
// can never delete an account.
func (h *BookingSellerHandler) DeleteAccount(c *gin.Context) {
	adminID := c.GetString("userId")
	if adminID == "" {
		response.ErrorResponse(c, http.StatusUnauthorized, "Unauthenticated", nil, nil)
		return
	}
	var req deleteAccountRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Confirm != DeleteAccountConfirmation {
		response.ErrorResponse(c, http.StatusBadRequest, "Type DELETE to confirm account deletion", err, nil)
		return
	}
	if h.accounts == nil {
		response.ErrorResponse(c, http.StatusServiceUnavailable, "Account deletion is not available", nil, nil)
		return
	}
	switch err := h.accounts.Delete(c.Request.Context(), adminID); {
	case err == nil:
		response.SuccessResponse(c, http.StatusOK, "Your account has been deleted", nil)
	case errors.Is(err, accountdeletion.ErrNotSeller):
		response.ErrorResponse(c, http.StatusForbidden, "Staff accounts can't be deleted from the app", err, nil)
	case errors.Is(err, accountdeletion.ErrNoAccount):
		response.ErrorResponse(c, http.StatusNotFound, "Account not found", err, nil)
	default:
		response.ErrorResponse(c, http.StatusInternalServerError, "Could not delete the account. Please try again.", err, nil)
	}
}
