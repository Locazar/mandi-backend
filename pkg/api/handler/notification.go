package handler

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	usecaseInterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/utils"
)

// NotificationHandler handles all notification-related HTTP endpoints.
type NotificationHandler struct {
	notificationUsecase usecaseInterfaces.NotificationUseCase
}

// NewNotificationHandler creates a new NotificationHandler.
func NewNotificationHandler(notificationUsecase usecaseInterfaces.NotificationUseCase) *NotificationHandler {
	return &NotificationHandler{notificationUsecase: notificationUsecase}
}

// RegisterDeviceToken godoc
//
//	@Summary		Register FCM device token
//	@Security		BearerAuth
//	@ID				RegisterDeviceToken
//	@Tags			Notification
//	@Accept			json
//	@Produce		json
//	@Param			input	body	request.NotificationDeviceToken	true	"Device token payload"
//	@Router			/notifications/register-token [post]
//	@Success		200	{object}	response.Response{}	"Token registered"
//	@Failure		400	{object}	response.Response{}	"Invalid input"
//	@Failure		500	{object}	response.Response{}	"Internal server error"
func (h *NotificationHandler) RegisterDeviceToken(ctx *gin.Context) {
	var req request.NotificationDeviceToken
	if err := ctx.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	if !ownsPushAccount(ctx, req.OwnerID) {
		return
	}
	if err := h.notificationUsecase.RegisterDeviceToken(ctx.Request.Context(), req); err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to register device token", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Device token registered successfully")
}

// UnregisterDeviceToken godoc
//
//	@Summary		Unregister FCM device token
//	@Security		BearerAuth
//	@ID				UnregisterDeviceToken
//	@Tags			Notification
//	@Accept			json
//	@Produce		json
//	@Param			input	body	request.UnregisterDeviceToken	true	"Device token payload"
//	@Router			/notifications/unregister-token [delete]
//	@Success		200	{object}	response.Response{}	"Token unregistered"
//	@Failure		400	{object}	response.Response{}	"Invalid input"
//	@Failure		500	{object}	response.Response{}	"Internal server error"
func (h *NotificationHandler) UnregisterDeviceToken(ctx *gin.Context) {
	var req request.UnregisterDeviceToken
	if err := ctx.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	if !ownsPushAccount(ctx, req.OwnerID) {
		return
	}
	if err := h.notificationUsecase.UnregisterDeviceToken(ctx.Request.Context(), req); err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to unregister device token", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Device token unregistered successfully")
}

// SendPushNotification godoc
//
//	@Summary		Send a direct FCM push notification
//	@Security		BearerAuth
//	@ID				SendPushNotification
//	@Tags			Notification
//	@Accept			json
//	@Produce		json
//	@Param			input	body	request.SendPushRequest	true	"Push notification payload"
//	@Router			/notifications/push [post]
//	@Success		200	{object}	response.Response{}	"Notification sent — response data carries {\"delivered\": bool}, true only if a device was actually reached"
//	@Failure		400	{object}	response.Response{}	"Invalid input"
//	@Failure		500	{object}	response.Response{}	"Internal server error"
func (h *NotificationHandler) SendPushNotification(ctx *gin.Context) {
	var req request.SendPushRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	// Use Background context so notifications aren't cancelled if client disconnects.
	// This allows FCM to complete delivery even after the HTTP response is sent.
	delivered, err := h.notificationUsecase.SendPushNotification(context.Background(), req)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to send push notification", err, nil)
		return
	}
	// delivered=false with no error means "no registered device right now" —
	// still a 200 (the request was handled correctly), but callers sending to
	// many recipients need this bit to report real per-recipient status rather
	// than a blanket "sent".
	response.SuccessResponse(ctx, http.StatusOK, "Push notification sent successfully", gin.H{"delivered": delivered})
}

// SendEnquiryReminder sends a one-time push reminder from a seller to the
// customer who created an enquiry. The seller app calls this after showing the
// customer inquiry page; the backend looks up the customer's FCM tokens and
// fires the push.
func (h *NotificationHandler) SendEnquiryReminder(ctx *gin.Context) {
	if isGuestCaller(ctx) {
		response.ErrorResponse(ctx, http.StatusForbidden, "Please log in to send reminders", nil, nil)
		return
	}
	var req request.EnquiryReminderRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}

	body := "The seller is waiting for your response on the enquiry."
	if req.ProductName != "" {
		body = "The seller is waiting for your response on your enquiry for " + req.ProductName + "."
	}

	pushReq := request.SendPushRequest{
		OwnerID:   req.CustomerUserID,
		OwnerType: "user",
		Title:     "Reminder: Your enquiry is waiting",
		Body:      body,
		EventType: "enquiry_reminder",
		Data: map[string]string{
			"enquiry_id": req.EnquiryID,
			"action_url": "/inquiry?id=" + req.EnquiryID,
			"route":      "/inquiry?id=" + req.EnquiryID,
		},
	}

	delivered, err := h.notificationUsecase.SendPushNotification(context.Background(), pushReq)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to send reminder", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Reminder sent", gin.H{"delivered": delivered})
}

// SendDealPickupReminder sends a one-time push to the customer of an accepted
// enquiry, letting them know the deal is ready and they should visit the shop.
// The one-shot guard (pickupReminderSent flag) is managed in Firestore by the
// seller app; the backend simply fires the push.
func (h *NotificationHandler) SendDealPickupReminder(ctx *gin.Context) {
	if isGuestCaller(ctx) {
		response.ErrorResponse(ctx, http.StatusForbidden, "Please log in to send reminders", nil, nil)
		return
	}
	var req request.DealPickupReminderRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}

	body := "Your deal has been confirmed — the seller is ready. Come to the shop and collect your item!"
	if req.ProductName != "" {
		body = "Your deal for " + req.ProductName + " is confirmed! The seller is ready — come to the shop and collect it."
	}

	pushReq := request.SendPushRequest{
		OwnerID:   req.CustomerUserID,
		OwnerType: "user",
		Title:     "Deal Ready — Come Collect It! 🎉",
		Body:      body,
		EventType: "deal_pickup_reminder",
		Data: map[string]string{
			"enquiry_id": req.EnquiryID,
			"action_url": "/inquiry?id=" + req.EnquiryID,
			"route":      "/inquiry?id=" + req.EnquiryID,
		},
	}

	delivered, err := h.notificationUsecase.SendPushNotification(context.Background(), pushReq)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to send pickup reminder", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Pickup reminder sent", gin.H{"delivered": delivered})
}

// SendBroadcastNotification godoc
//
//	@Summary		Broadcast a push notification to a whole audience (topic)
//	@Security		BearerAuth
//	@ID				SendBroadcastNotification
//	@Tags			Notification
//	@Accept			json
//	@Produce		json
//	@Param			input	body	request.SendBroadcastRequest	true	"Broadcast payload"
//	@Router			/notifications/broadcast [post]
//	@Success		200	{object}	response.Response{}	"Broadcast sent"
//	@Failure		400	{object}	response.Response{}	"Invalid input"
//	@Failure		500	{object}	response.Response{}	"Internal server error"
func (h *NotificationHandler) SendBroadcastNotification(ctx *gin.Context) {
	var req request.SendBroadcastRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	// Background context so delivery completes even if the client disconnects.
	if err := h.notificationUsecase.SendBroadcast(context.Background(), req); err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to send broadcast", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Broadcast sent successfully")
}

// SaveNotification godoc
//
//	@Summary		Save a notification record
//	@Security		BearerAuth
//	@ID				SaveNotification
//	@Tags			Notification
//	@Accept			json
//	@Produce		json
//	@Param			input	body	request.Notification	true	"Notification payload"
//	@Router			/notifications [post]
//	@Success		201	{object}	response.Response{}	"Notification saved"
//	@Failure		400	{object}	response.Response{}	"Invalid input"
//	@Failure		500	{object}	response.Response{}	"Internal server error"
func (h *NotificationHandler) SaveNotification(ctx *gin.Context) {
	var req request.Notification
	if err := ctx.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	if err := h.notificationUsecase.SaveNotification(ctx.Request.Context(), req); err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to save notification", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusCreated, "Notification saved successfully")
}

// GetNotificationsBy godoc
//
//	@Summary		Get notifications with filters and pagination
//	@Security		BearerAuth
//	@ID				GetNotificationsBy
//	@Tags			Notification
//	@Produce		json
//	@Param			filter		query	request.GetNotification	false	"Filters"
//	@Param			pagination	query	request.Pagination		false	"Pagination"
//	@Router			/notifications [get]
//	@Success		200	{object}	response.Response{}	"Notifications retrieved"
//	@Failure		400	{object}	response.Response{}	"Invalid query params"
//	@Failure		500	{object}	response.Response{}	"Internal server error"
func (h *NotificationHandler) GetNotificationsBy(ctx *gin.Context) {
	var filter request.GetNotification
	if err := ctx.ShouldBindQuery(&filter); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Invalid query parameters", err, nil)
		return
	}
	// Callers only ever see their own notifications, whatever ids the query
	// names. No app passes other ids today.
	callerID := utils.GetUserIdFromContext(ctx)
	if callerID == "" {
		response.ErrorResponse(ctx, http.StatusUnauthorized, "Please log in to see notifications", nil, nil)
		return
	}
	filter.UserID = callerID
	if filter.AdminID != callerID {
		filter.AdminID = ""
	}
	filter.ShopID = ""
	pagination := request.GetPagination(ctx)
	notifications, err := h.notificationUsecase.GetNotificationsBy(ctx.Request.Context(), filter, pagination)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to fetch notifications", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Notifications retrieved", notifications)
}

// MarkNotificationAsRead godoc
//
//	@Summary		Mark a notification as read
//	@Security		BearerAuth
//	@ID				MarkNotificationAsRead
//	@Tags			Notification
//	@Param			notification_id	path	uint	true	"Notification ID"
//	@Produce		json
//	@Router			/notifications/{notification_id}/read [patch]
//	@Success		200	{object}	response.Response{}	"Marked as read"
//	@Failure		400	{object}	response.Response{}	"Invalid ID"
//	@Failure		500	{object}	response.Response{}	"Internal server error"
func (h *NotificationHandler) MarkNotificationAsRead(ctx *gin.Context) {
	id := ctx.Param("notification_id")
	if id == "" {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Invalid notification ID", errors.New("notification_id is required"), nil)
		return
	}
	if err := h.notificationUsecase.MarkNotificationAsRead(ctx.Request.Context(), id); err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to mark notification as read", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "Notification marked as read")
}

// GenerateFCMToken is a backward-compatible alias for RegisterDeviceToken.
func (h *NotificationHandler) GenerateFCMToken(ctx *gin.Context) {
	h.RegisterDeviceToken(ctx)
}

// ownsPushAccount allows registering or removing a device token only for the
// logged-in account itself, so nobody can receive another person's
// notifications. Guests have no account to receive them. Writes the error
// response and returns false when not allowed.
func ownsPushAccount(ctx *gin.Context, ownerID string) bool {
	callerID := utils.GetUserIdFromContext(ctx)
	if callerID == "" || isGuestCaller(ctx) {
		response.ErrorResponse(ctx, http.StatusUnauthorized, "Please log in to turn on notifications", nil, nil)
		return false
	}
	if ownerID != callerID {
		response.ErrorResponse(ctx, http.StatusForbidden, "You can only turn on notifications for your own account", nil, nil)
		return false
	}
	return true
}

// isGuestCaller reports whether the request carries a no-login guest token.
func isGuestCaller(ctx *gin.Context) bool {
	return domain.PrefixOf(utils.GetUserIdFromContext(ctx)) == domain.PrefixGuest
}
