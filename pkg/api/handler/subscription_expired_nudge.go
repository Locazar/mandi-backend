package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/service/whatsapp"
	usecaseInterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/utils"
)

// SubscriptionExpiredNudgeHandler exposes the already-expired-subscription
// nudge template, settings, and manual sweep trigger to admin-portal.
type SubscriptionExpiredNudgeHandler struct {
	uc usecaseInterfaces.SubscriptionExpiredNudgeUseCase
}

func NewSubscriptionExpiredNudgeHandler(uc usecaseInterfaces.SubscriptionExpiredNudgeUseCase) *SubscriptionExpiredNudgeHandler {
	return &SubscriptionExpiredNudgeHandler{uc: uc}
}

// GetSettings godoc
//
//	@Summary	Get subscription-expired-nudge schedule settings
//	@Security	BearerAuth
//	@Tags		Notification
//	@Router		/admin/subscription-expired-nudges/settings [get]
//	@Success	200	{object}	response.Response{}
func (h *SubscriptionExpiredNudgeHandler) GetSettings(ctx *gin.Context) {
	settings, err := h.uc.GetSettings(ctx.Request.Context())
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to fetch settings", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Settings fetched", settings)
}

// UpdateSettings godoc
//
//	@Summary	Edit subscription-expired-nudge schedule settings
//	@Security	BearerAuth
//	@Tags		Notification
//	@Param		input	body	request.UpdateSubscriptionExpiredNudgeSettings	true	"Settings"
//	@Router		/admin/subscription-expired-nudges/settings [put]
//	@Success	200	{object}	response.Response{}
func (h *SubscriptionExpiredNudgeHandler) UpdateSettings(ctx *gin.Context) {
	var req request.UpdateSubscriptionExpiredNudgeSettings
	if err := ctx.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	settings := domain.SubscriptionExpiredNudgeSettings{
		Enabled:       req.Enabled,
		FireHourIST:   req.FireHourIST,
		FireMinuteIST: req.FireMinuteIST,
	}
	if err := h.uc.SaveSettings(ctx.Request.Context(), settings); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Failed to update settings", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Settings updated")
}

// GetTemplate godoc
//
//	@Summary	Get subscription-expired-nudge template
//	@Security	BearerAuth
//	@Tags		Notification
//	@Router		/admin/subscription-expired-nudges/template [get]
//	@Success	200	{object}	response.Response{}
func (h *SubscriptionExpiredNudgeHandler) GetTemplate(ctx *gin.Context) {
	tmpl, err := h.uc.GetTemplate(ctx.Request.Context())
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to fetch template", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Template fetched", tmpl)
}

// UpdateTemplate godoc
//
//	@Summary	Edit subscription-expired-nudge template
//	@Security	BearerAuth
//	@Tags		Notification
//	@Param		input	body	request.UpdateSubscriptionExpiredNudgeTemplate	true	"Template fields"
//	@Router		/admin/subscription-expired-nudges/template [put]
//	@Success	200	{object}	response.Response{}
func (h *SubscriptionExpiredNudgeHandler) UpdateTemplate(ctx *gin.Context) {
	var req request.UpdateSubscriptionExpiredNudgeTemplate
	if err := ctx.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	tmpl := domain.SubscriptionExpiredNudgeTemplate{
		Title:    req.Title,
		Body:     req.Body,
		ImageURL: req.ImageURL,
		Route:    req.Route,
	}
	if err := h.uc.SaveTemplate(ctx.Request.Context(), tmpl); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Failed to update template", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Template updated")
}

// RunSweep godoc
//
//	@Summary		Manually trigger one subscription-expired-nudge sweep
//	@Description	Same sweep the daily in-process ticker runs. Synchronous. Idempotent.
//	@Security		BearerAuth
//	@Tags			Notification
//	@Router			/admin/subscription-expired-nudges/run-sweep [post]
//	@Success		200	{object}	response.Response{}
func (h *SubscriptionExpiredNudgeHandler) RunSweep(ctx *gin.Context) {
	result, err := h.uc.RunSweep(ctx.Request.Context())
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Sweep failed", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Sweep complete", result)
}

// SendWhatsApp godoc
//
//	@Summary		Send a WhatsApp template to expired-subscription sellers
//	@Description	Sends an approved Meta WhatsApp template to up to 50 selected sellers per call (or to test_phone only). Sellers already messaged today are skipped unless resend_today is true.
//	@Security		BearerAuth
//	@Tags			Notification
//	@Param			input	body	request.SendSubscriptionExpiredWhatsApp	true	"Send request"
//	@Router			/admin/subscription-expired-nudges/whatsapp/send [post]
//	@Success		200	{object}	response.Response{}
func (h *SubscriptionExpiredNudgeHandler) SendWhatsApp(ctx *gin.Context) {
	var req request.SendSubscriptionExpiredWhatsApp
	if err := ctx.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	result, err := h.uc.SendWhatsApp(ctx.Request.Context(), usecaseInterfaces.SubscriptionExpiredWASendRequest{
		UserIDs:      req.UserIDs,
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

// GetWhatsAppLog godoc
//
//	@Summary	Recent WhatsApp template sends to expired-subscription sellers
//	@Security	BearerAuth
//	@Tags		Notification
//	@Param		limit	query	int	false	"Rows (max 500, default 100)"
//	@Router		/admin/subscription-expired-nudges/whatsapp/log [get]
//	@Success	200	{object}	response.Response{}
func (h *SubscriptionExpiredNudgeHandler) GetWhatsAppLog(ctx *gin.Context) {
	limit, _ := strconv.Atoi(ctx.DefaultQuery("limit", "100"))
	rows, err := h.uc.ListWhatsAppLog(ctx.Request.Context(), limit)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to fetch WhatsApp log", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "WhatsApp log fetched", rows)
}

// GetWhatsAppTemplates godoc
//
//	@Summary	Approved WhatsApp message templates (for the admin-portal picker)
//	@Security	BearerAuth
//	@Tags		Notification
//	@Router		/admin/subscription-expired-nudges/whatsapp/templates [get]
//	@Success	200	{object}	response.Response{}
func (h *SubscriptionExpiredNudgeHandler) GetWhatsAppTemplates(ctx *gin.Context) {
	templates, err := h.uc.ListWhatsAppTemplates(ctx.Request.Context())
	if err != nil {
		if errors.Is(err, whatsapp.ErrNotConfigured) || errors.Is(err, whatsapp.ErrNoBusinessAccount) {
			response.SuccessResponse(ctx, http.StatusOK, "WhatsApp templates fetched", []any{})
			return
		}
		response.ErrorResponse(ctx, http.StatusBadGateway, "Failed to fetch WhatsApp templates", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "WhatsApp templates fetched", templates)
}
