package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/service/whatsapp"
	usecaseInterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/utils"
)

// CustomerWAHandler exposes the customer WhatsApp template sender to the
// admin-portal.
type CustomerWAHandler struct {
	uc usecaseInterfaces.CustomerWAUseCase
}

func NewCustomerWAHandler(uc usecaseInterfaces.CustomerWAUseCase) *CustomerWAHandler {
	return &CustomerWAHandler{uc: uc}
}

// ListCustomers godoc
//
//	@Summary	List registered customers with valid phone numbers
//	@Security	BearerAuth
//	@Tags		CustomerWA
//	@Param		search	query	string	false	"Name or phone filter"
//	@Param		limit	query	int		false	"Max rows (default 200)"
//	@Param		offset	query	int		false	"Pagination offset"
//	@Router		/admin/customer-whatsapp/customers [get]
//	@Success	200	{object}	response.Response{}
func (h *CustomerWAHandler) ListCustomers(ctx *gin.Context) {
	search := ctx.Query("search")
	limit, _ := strconv.Atoi(ctx.DefaultQuery("limit", "200"))
	offset, _ := strconv.Atoi(ctx.DefaultQuery("offset", "0"))

	customers, total, err := h.uc.ListCustomers(ctx.Request.Context(), search, limit, offset)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to fetch customers", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Customers fetched", gin.H{
		"customers": customers,
		"total":     total,
	})
}

// directPhoneJSON is a CSV-broadcast row: phone + display name.
type directPhoneJSON struct {
	Phone string `json:"phone"`
	Name  string `json:"name"`
}

// sendCustomerWARequest is the JSON body for POST …/whatsapp/send.
type sendCustomerWARequest struct {
	UserIDs      []string          `json:"user_ids"`
	DirectPhones []directPhoneJSON `json:"direct_phones"` // CSV broadcast — bypasses DB lookup
	TestPhone    string            `json:"test_phone"`
	TemplateName string            `json:"template_name" binding:"required"`
	Language     string            `json:"language"`
	HeaderImage  string            `json:"header_image"`
	Params       []string          `json:"params"`
	ResendToday  bool              `json:"resend_today"`
	DryRun       bool              `json:"dry_run"`
}

// SendWhatsApp godoc
//
//	@Summary	Send a WhatsApp template to selected customers
//	@Security	BearerAuth
//	@Tags		CustomerWA
//	@Param		input	body	sendCustomerWARequest	true	"Send request"
//	@Router		/admin/customer-whatsapp/whatsapp/send [post]
//	@Success	200	{object}	response.Response{}
func (h *CustomerWAHandler) SendWhatsApp(ctx *gin.Context) {
	var req sendCustomerWARequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	directPhones := make([]usecaseInterfaces.DirectPhone, len(req.DirectPhones))
	for i, dp := range req.DirectPhones {
		directPhones[i] = usecaseInterfaces.DirectPhone{Phone: dp.Phone, Name: dp.Name}
	}
	result, err := h.uc.SendWhatsApp(ctx.Request.Context(), usecaseInterfaces.CustomerWASendRequest{
		UserIDs:      req.UserIDs,
		DirectPhones: directPhones,
		TestPhone:    req.TestPhone,
		TemplateName: req.TemplateName,
		Language:     req.Language,
		HeaderImage:  req.HeaderImage,
		Params:       req.Params,
		ResendToday:  req.ResendToday,
		DryRun:       req.DryRun,
		SentBy:       utils.GetUserIdFromContext(ctx),
	})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, whatsapp.ErrNotConfigured) {
			status = http.StatusServiceUnavailable
		}
		response.ErrorResponse(ctx, status, "WhatsApp send failed", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "WhatsApp send complete", result)
}

// GetLog godoc
//
//	@Summary	Recent customer WhatsApp sends
//	@Security	BearerAuth
//	@Tags		CustomerWA
//	@Param		limit	query	int	false	"Rows (max 500, default 100)"
//	@Router		/admin/customer-whatsapp/whatsapp/log [get]
//	@Success	200	{object}	response.Response{}
func (h *CustomerWAHandler) GetLog(ctx *gin.Context) {
	limit, _ := strconv.Atoi(ctx.DefaultQuery("limit", "100"))
	rows, err := h.uc.ListLogs(ctx.Request.Context(), limit)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to fetch log", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Log fetched", rows)
}

// GetSentPhones godoc
//
//	@Summary	Numbers already sent a template (for the broadcast "already sent" selection)
//	@Security	BearerAuth
//	@Tags		CustomerWA
//	@Param		template_name	query	string	false	"Only numbers sent this template; empty = any template"
//	@Router		/admin/customer-whatsapp/whatsapp/sent [get]
func (h *CustomerWAHandler) GetSentPhones(ctx *gin.Context) {
	rows, err := h.uc.SentPhones(ctx.Request.Context(), ctx.Query("template_name"))
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to fetch sent numbers", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Sent numbers fetched", rows)
}

// GetTemplates godoc
//
//	@Summary	Approved WhatsApp templates (for the admin-portal picker)
//	@Security	BearerAuth
//	@Tags		CustomerWA
//	@Router		/admin/customer-whatsapp/whatsapp/templates [get]
//	@Success	200	{object}	response.Response{}
func (h *CustomerWAHandler) GetTemplates(ctx *gin.Context) {
	templates, err := h.uc.ListTemplates(ctx.Request.Context())
	if err != nil {
		// When WA isn't fully configured (no business account ID) return an
		// empty list so the frontend falls back to its built-in presets rather
		// than showing a 503 error.
		if errors.Is(err, whatsapp.ErrNotConfigured) || errors.Is(err, whatsapp.ErrNoBusinessAccount) {
			response.SuccessResponse(ctx, http.StatusOK, "Templates fetched", []any{})
			return
		}
		response.ErrorResponse(ctx, http.StatusBadGateway, "Failed to fetch templates", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Templates fetched", templates)
}
