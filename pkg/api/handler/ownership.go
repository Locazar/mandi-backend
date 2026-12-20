package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/domain"
)

// RequireOwner lets a request through only when the caller may change the
// record it targets: platform staff always may; anyone else only when they
// own the record's shop (see AdminRepository.ResourceOwners).
//
// idFrom reads the record id from the request. When it finds none, the
// request passes unchanged so the handler's own validation answers exactly as
// it did before this check existed.
func (a *adminHandler) RequireOwner(kind domain.OwnedResource, idFrom func(*gin.Context) string) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		id := strings.TrimSpace(idFrom(ctx))
		if id == "" {
			ctx.Next()
			return
		}

		callerID := ctx.GetString("userId")
		if callerID == "" {
			callerID = a.adminUseCase.DecodeTokenData(ctx.GetHeader("Authorization"))
		}
		if callerID == "" {
			response.ErrorResponse(ctx, http.StatusUnauthorized, "Invalid or expired session", nil, nil)
			ctx.Abort()
			return
		}

		// Customers and guests have no admin row; that's not an error here,
		// it just means they are not staff.
		if caller, err := a.adminUseCase.GetAdminByID(ctx, callerID); err == nil && caller.ID != "" && caller.Role.IsPlatformStaff() {
			ctx.Next()
			return
		}

		owners, exists, err := a.adminUseCase.ResourceOwners(ctx, kind, id)
		if err != nil {
			response.ErrorResponse(ctx, http.StatusInternalServerError, "Could not check access. Please try again.", err, nil)
			ctx.Abort()
			return
		}
		if !exists {
			response.ErrorResponse(ctx, http.StatusNotFound, ownedNotFoundMessage(kind), nil, nil)
			ctx.Abort()
			return
		}
		for _, owner := range owners {
			if owner == callerID {
				ctx.Next()
				return
			}
		}
		appErr := domain.ForbiddenError(ownedForbiddenMessage(kind))
		response.ErrorResponse(ctx, appErr.StatusCode, appErr.Message, appErr, nil)
		ctx.Abort()
	}
}

func ownedNotFoundMessage(kind domain.OwnedResource) string {
	switch kind {
	case domain.OwnedShop:
		return "Shop not found"
	case domain.OwnedProductItem:
		return "Product not found"
	case domain.OwnedPromotion:
		return "Promotion not found"
	}
	return "Not found"
}

func ownedForbiddenMessage(kind domain.OwnedResource) string {
	switch kind {
	case domain.OwnedShop:
		return "You can only make changes for your own shop"
	case domain.OwnedProductItem:
		return "You can only change products in your own shop"
	case domain.OwnedPromotion:
		return "You can only change your own shop's promotions"
	}
	return "You can only change your own records"
}

// IDFromParam reads a record id from a path parameter.
func IDFromParam(name string) func(*gin.Context) string {
	return func(ctx *gin.Context) string { return ctx.Param(name) }
}

// IDFromForm reads a record id from a form or multipart field. Parsing here
// is cached by gin, so the handler reads the same form and files afterwards.
func IDFromForm(name string) func(*gin.Context) string {
	return func(ctx *gin.Context) string { return ctx.PostForm(name) }
}

// IDFromJSONBody reads a top-level field from a JSON body and puts the body
// back so the handler can bind it as usual.
func IDFromJSONBody(field string) func(*gin.Context) string {
	return func(ctx *gin.Context) string {
		if ctx.Request.Body == nil {
			return ""
		}
		raw, err := io.ReadAll(ctx.Request.Body)
		ctx.Request.Body = io.NopCloser(bytes.NewReader(raw))
		if err != nil {
			return ""
		}
		// Decoding matches what the handler's binding sees (encoding/json,
		// last duplicate key wins), so the id checked is the id used.
		var body map[string]interface{}
		if json.Unmarshal(raw, &body) != nil {
			return ""
		}
		switch v := body[field].(type) {
		case string:
			return v
		case float64:
			return fmt.Sprintf("%.0f", v)
		}
		return ""
	}
}
