package handler

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingaccess"
	"github.com/rohit221990/mandi-backend/pkg/service/servicerequest"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// Booking requests for a service's booking type (Phase 4): the customer asks
// on the website, the seller accepts or declines in the app, and a request
// nobody answers expires after serviceRequest.expiryHours (admin setting).

const expiryHoursKey = "serviceRequest.expiryHours"

// WithServiceRequests wires booking requests into the public handler.
func (h *BookingPublicHandler) WithServiceRequests(s *servicerequest.Store) *BookingPublicHandler {
	h.serviceRequests = s
	return h
}

// WithServiceRequests wires booking requests (and the customer push) into the
// seller handler.
func (h *BookingSellerHandler) WithServiceRequests(s *servicerequest.Store, notifier interfaces.NotificationUseCase) *BookingSellerHandler {
	h.serviceRequests, h.notifier = s, notifier
	return h
}

// WithServiceRequests wires the admin's read-only view of a shop's bookings.
func (h *BookingPlatformAdminHandler) WithServiceRequests(s *servicerequest.Store, bookings interfaces.BookingAdminUseCase) *BookingPlatformAdminHandler {
	h.serviceRequests, h.bookings = s, bookings
	return h
}

func serviceRequestsUnavailable(c *gin.Context) {
	response.ErrorResponse(c, http.StatusServiceUnavailable, "Large Orders aren't available right now", nil, nil)
}

func serviceRequestErrStatus(err error) int {
	switch {
	case errors.Is(err, servicerequest.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, servicerequest.ErrNotPending):
		return http.StatusConflict
	case errors.Is(err, servicerequest.ErrTooMany):
		return http.StatusTooManyRequests
	case errors.Is(err, servicerequest.ErrTypeNotOffered), errors.Is(err, servicerequest.ErrInvalidDate),
		errors.Is(err, servicerequest.ErrInvalidWindow), errors.Is(err, servicerequest.ErrDetailsRequired):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

// writeServiceRequestErr answers with a customer/seller-readable message for
// known errors, and a generic one (with the error logged) otherwise.
func writeServiceRequestErr(c *gin.Context, fallback string, err error) {
	status := serviceRequestErrStatus(err)
	msg := fallback
	if status != http.StatusInternalServerError {
		msg = strings.ToUpper(err.Error()[:1]) + err.Error()[1:]
		msg = strings.TrimSuffix(msg, ".") + "."
	}
	response.ErrorResponse(c, status, msg, err, nil)
}

// realCustomer returns the signed-in customer's id, or answers 401 for a
// missing or guest (browse-only) session.
func realCustomer(c *gin.Context) (string, bool) {
	id := c.GetString("userId")
	if id == "" || strings.HasPrefix(id, string(domain.PrefixGuest)+"_") {
		response.ErrorResponse(c, http.StatusUnauthorized, "Please sign in to send a large order request", nil, nil)
		return "", false
	}
	return id, true
}

var windowLabels = map[string]string{
	"morning": "morning", "afternoon": "afternoon", "evening": "evening", "any": "any time",
}

// whenLabel is "Sat, 20 Dec, morning".
func whenLabel(r *servicerequest.Request) string {
	d, err := time.Parse("2006-01-02", r.PreferredDate)
	if err != nil {
		return r.PreferredDate
	}
	return d.Format("Mon, 2 Jan") + ", " + windowLabels[r.TimeWindow]
}

func requestWhat(r *servicerequest.Request) string {
	if r.TypeName == "" {
		return r.ServiceName
	}
	return r.ServiceName + ": " + r.TypeName
}

func pushCustomer(n interfaces.NotificationUseCase, r *servicerequest.Request, title, body string) {
	if n == nil || r == nil || r.CustomerID == "" {
		return
	}
	customerID, id, status := r.CustomerID, strconv.FormatInt(r.ID, 10), r.Status
	go func() {
		if _, err := n.SendPushNotification(context.Background(), request.SendPushRequest{
			OwnerID:   customerID,
			OwnerType: "user",
			Title:     title,
			Body:      body,
			EventType: "service_request_" + status,
			Data: map[string]string{
				"event_type":         "service_request_" + status,
				"service_request_id": id,
				"link":               "/bookings",
			},
		}); err != nil {
			log.Printf("[service-request] notify customer request=%s: %v", id, err)
		}
	}()
}

// expireDue marks overdue requests expired and tells those customers. Errors
// are logged, never shown: lists still load.
func expireDue(ctx context.Context, s *servicerequest.Store, n interfaces.NotificationUseCase) {
	expired, err := s.ExpireDue(ctx)
	if err != nil {
		log.Printf("[service-request] expire due: %v", err)
		return
	}
	for i := range expired {
		r := &expired[i]
		shop := r.ShopName
		if shop == "" {
			shop = "The shop"
		}
		pushCustomer(n, r, "Large Order request expired",
			fmt.Sprintf("%s didn't reply to your request for %s in time. You can send it to another shop.", shop, requestWhat(r)))
	}
}

// ── Customer (website) ─────────────────────────────────────────────────────

// ListShopRequestTypes lists what a customer can send a booking request for at
// this shop. Public.
func (h *BookingPublicHandler) ListShopRequestTypes(c *gin.Context) {
	if h.serviceRequests == nil {
		serviceRequestsUnavailable(c)
		return
	}
	out, err := h.serviceRequests.Offered(c.Request.Context(), c.Param("shop_id"))
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load booking types", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking types", out)
}

// ListBulkServices marks which services, across the given shops, take bulk
// order requests: ?shop_ids=a,b,c (at most 60). Public and read-only; powers
// the "Bulk order" buttons on the website's Services feed.
func (h *BookingPublicHandler) ListBulkServices(c *gin.Context) {
	if h.serviceRequests == nil {
		serviceRequestsUnavailable(c)
		return
	}
	seen := map[string]bool{}
	ids := []string{}
	for _, part := range strings.Split(c.Query("shop_ids"), ",") {
		id := strings.TrimSpace(part)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) >= servicerequest.MaxBulkBatch {
			break
		}
	}
	out, err := h.serviceRequests.BulkByShops(c.Request.Context(), ids)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load large order services", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Large Order services", out)
}

type createServiceRequestBody struct {
	ShopID        string `json:"shop_id" binding:"required"`
	RequestTypeID string `json:"request_type_id" binding:"required"`
	Name          string `json:"name"`
	Phone         string `json:"phone"`
	PreferredDate string `json:"preferred_date" binding:"required"` // YYYY-MM-DD
	TimeWindow    string `json:"time_window"`
	Details       string `json:"details"`
	Address       string `json:"address"`
	Guests        *int   `json:"guests"`
	// Budget in whole rupees.
	Budget *int64 `json:"budget"`
	// The customer agreed that their name, mobile and details are shared with
	// the shop. Required.
	Consent bool `json:"consent"`
}

// CreateServiceRequest sends a booking request to a shop.
func (h *BookingPublicHandler) CreateServiceRequest(c *gin.Context) {
	if h.serviceRequests == nil {
		serviceRequestsUnavailable(c)
		return
	}
	customerID, ok := realCustomer(c)
	if !ok {
		return
	}
	var req createServiceRequestBody
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Please fill in the large order request", err, nil)
		return
	}
	req.ShopID = resolveShopRef(c, req.ShopID)
	if !req.Consent {
		response.ErrorResponse(c, http.StatusBadRequest,
			"Please agree to share your details with the shop so they can contact you", nil, nil)
		return
	}
	name, phone, cerr := cleanContact(req.Name, req.Phone)
	if cerr != nil {
		response.ErrorResponse(c, http.StatusBadRequest, cerr.Error(), cerr, nil)
		return
	}
	ctx := c.Request.Context()
	loc, expiry := time.FixedZone("IST", 5*3600+1800), 48
	if cfg, err := h.config.Resolve(ctx, interfaces.ConfigScope{ShopID: req.ShopID}); err == nil {
		if l, lerr := time.LoadLocation(cfg.String("booking.timezone")); lerr == nil {
			loc = l
		}
		if n := cfg.Int(expiryHoursKey); n > 0 {
			expiry = n
		}
	}
	date, err := time.Parse("2006-01-02", strings.TrimSpace(req.PreferredDate))
	if err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Choose a date", err, nil)
		return
	}
	var budget *int64
	if req.Budget != nil && *req.Budget > 0 && *req.Budget < 1_000_000_000 {
		v := *req.Budget * 100
		budget = &v
	}
	r, created, err := h.serviceRequests.Create(ctx, servicerequest.CreateInput{
		ShopID:        strings.TrimSpace(req.ShopID),
		RequestTypeID: strings.TrimSpace(req.RequestTypeID),
		CustomerID:    customerID,
		CustomerName:  name,
		CustomerPhone: phone,
		PreferredDate: date,
		Today:         time.Now().In(loc),
		TimeWindow:    req.TimeWindow,
		Details:       req.Details,
		Address:       req.Address,
		Guests:        req.Guests,
		BudgetMinor:   budget,
		ExpiryHours:   expiry,
	})
	if err != nil {
		writeServiceRequestErr(c, "Couldn't send your request. Please try again.", err)
		return
	}
	if created {
		h.notifySellerOfRequest(r)
	}
	status := http.StatusCreated
	if !created {
		status = http.StatusOK
	}
	response.SuccessResponse(c, status, "Large Order request sent", r)
}

// notifySellerOfRequest pushes "New bulk order request" to the seller; tapping
// it opens the bulk order requests list.
func (h *BookingPublicHandler) notifySellerOfRequest(r *servicerequest.Request) {
	if h.notifier == nil || r == nil {
		return
	}
	shopID, id := r.ShopID, strconv.FormatInt(r.ID, 10)
	body := fmt.Sprintf("%s · %s · %s. Tap to accept or decline.", r.CustomerName, requestWhat(r), whenLabel(r))
	go func() {
		if _, err := h.notifier.SendPushNotification(context.Background(), request.SendPushRequest{
			OwnerID:   shopID,
			OwnerType: "seller",
			Title:     "New large order request",
			Body:      body,
			EventType: "service_request_new",
			Data: map[string]string{
				"event_type":         "service_request_new",
				"route":              "/bulk-orders",
				"service_request_id": id,
			},
		}); err != nil {
			log.Printf("[service-request] notify seller shop=%s request=%s: %v", shopID, id, err)
		}
	}()
}

// ListMyServiceRequests lists the signed-in customer's booking requests.
func (h *BookingPublicHandler) ListMyServiceRequests(c *gin.Context) {
	if h.serviceRequests == nil {
		serviceRequestsUnavailable(c)
		return
	}
	customerID, ok := realCustomer(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	expireDue(ctx, h.serviceRequests, h.notifier)
	out, err := h.serviceRequests.ListForCustomer(ctx, customerID, 50)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load your requests", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking requests", out)
}

// CancelMyServiceRequest withdraws the customer's pending request.
func (h *BookingPublicHandler) CancelMyServiceRequest(c *gin.Context) {
	if h.serviceRequests == nil {
		serviceRequestsUnavailable(c)
		return
	}
	customerID, ok := realCustomer(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.ErrorResponse(c, http.StatusNotFound, "Request not found", err, nil)
		return
	}
	r, err := h.serviceRequests.Cancel(c.Request.Context(), customerID, id)
	if err != nil {
		writeServiceRequestErr(c, "Couldn't cancel the request. Please try again.", err)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Request cancelled", r)
}

// ── Seller (app) ───────────────────────────────────────────────────────────

// ListServiceRequests lists the shop's booking requests (status=open for
// waiting ones only) and how many are waiting.
func (h *BookingSellerHandler) ListServiceRequests(c *gin.Context) {
	if h.serviceRequests == nil {
		serviceRequestsUnavailable(c)
		return
	}
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	expireDue(ctx, h.serviceRequests, h.notifier)
	list, err := h.serviceRequests.ListForShop(ctx, servicerequest.ListFilter{ShopID: shopID, Status: c.Query("status")})
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load booking requests", err, nil)
		return
	}
	pending, err := h.serviceRequests.PendingCount(ctx, shopID)
	if err != nil {
		log.Printf("[service-request] pending count shop=%s: %v", shopID, err)
	}
	response.SuccessResponse(c, http.StatusOK, "Booking requests", gin.H{"requests": list, "pending": pending})
}

type decideServiceRequestBody struct {
	Note string `json:"note"`
}

// AcceptServiceRequest and DeclineServiceRequest answer a waiting request.
func (h *BookingSellerHandler) AcceptServiceRequest(c *gin.Context) { h.decideServiceRequest(c, true) }
func (h *BookingSellerHandler) DeclineServiceRequest(c *gin.Context) {
	h.decideServiceRequest(c, false)
}

func (h *BookingSellerHandler) decideServiceRequest(c *gin.Context, accept bool) {
	if h.serviceRequests == nil {
		serviceRequestsUnavailable(c)
		return
	}
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.ErrorResponse(c, http.StatusNotFound, "Request not found", err, nil)
		return
	}
	var body decideServiceRequestBody
	_ = c.ShouldBindJSON(&body) // the note is optional; an empty body is fine
	r, err := h.serviceRequests.Decide(c.Request.Context(), shopID, id, accept, body.Note)
	if err != nil {
		writeServiceRequestErr(c, "Couldn't save your answer. Please try again.", err)
		return
	}
	shop := r.ShopName
	if shop == "" {
		shop = "The shop"
	}
	if accept {
		pushCustomer(h.notifier, r, "Large Order request accepted",
			fmt.Sprintf("%s accepted your request for %s. They'll call you on %s.", shop, requestWhat(r), r.CustomerPhone))
	} else {
		body := fmt.Sprintf("%s can't take your request for %s.", shop, requestWhat(r))
		if n := strings.TrimSpace(r.SellerNote); n != "" {
			body += " " + n
		}
		pushCustomer(h.notifier, r, "Large Order request declined", body)
	}
	response.SuccessResponse(c, http.StatusOK, "Answer saved", r)
}

// ── Admin portal ───────────────────────────────────────────────────────────

// ListRequestTypeServices lists every Services sub-category with its booking
// type counts, for the Booking Types page.
func (h *BookingPlatformAdminHandler) ListRequestTypeServices(c *gin.Context) {
	out, err := h.access.ServiceSubs(c.Request.Context())
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load services", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Services", out)
}

// ListAdminRequestTypes lists one sub-category's booking types, hidden included.
func (h *BookingPlatformAdminHandler) ListAdminRequestTypes(c *gin.Context) {
	sub := strings.TrimSpace(c.Query("sub_category_id"))
	if sub == "" {
		response.ErrorResponse(c, http.StatusBadRequest, "sub_category_id is required", nil, nil)
		return
	}
	out, err := h.access.AdminTypes(c.Request.Context(), sub)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load booking types", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking types", out)
}

func adminTypeErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, bookingaccess.ErrTypeNameRequired), errors.Is(err, bookingaccess.ErrSubNotFound):
		response.ErrorResponse(c, http.StatusBadRequest, err.Error(), err, nil)
	case errors.Is(err, bookingaccess.ErrTypeNameTaken):
		response.ErrorResponse(c, http.StatusConflict, err.Error(), err, nil)
	case errors.Is(err, bookingaccess.ErrTypeNotFound):
		response.ErrorResponse(c, http.StatusNotFound, err.Error(), err, nil)
	default:
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to save the booking type", err, nil)
	}
}

type createAdminTypeBody struct {
	SubCategoryID string `json:"sub_category_id" binding:"required"`
	Name          string `json:"name" binding:"required"`
}

// CreateAdminRequestType adds a booking type to a sub-category.
func (h *BookingPlatformAdminHandler) CreateAdminRequestType(c *gin.Context) {
	var body createAdminTypeBody
	if err := c.ShouldBindJSON(&body); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Enter a name for the booking type", err, nil)
		return
	}
	t, err := h.access.CreateType(c.Request.Context(), strings.TrimSpace(body.SubCategoryID), body.Name)
	if err != nil {
		adminTypeErr(c, err)
		return
	}
	response.SuccessResponse(c, http.StatusCreated, "Booking type added", t)
}

type updateAdminTypeBody struct {
	Name   *string `json:"name"`
	Active *bool   `json:"active"`
}

// UpdateAdminRequestType renames, hides or shows a booking type.
func (h *BookingPlatformAdminHandler) UpdateAdminRequestType(c *gin.Context) {
	var body updateAdminTypeBody
	if err := c.ShouldBindJSON(&body); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	if err := h.access.UpdateType(c.Request.Context(), c.Param("id"), body.Name, body.Active); err != nil {
		adminTypeErr(c, err)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking type saved", nil)
}

type reorderAdminTypesBody struct {
	SubCategoryID string   `json:"sub_category_id" binding:"required"`
	IDs           []string `json:"ids" binding:"required"`
}

// ReorderAdminRequestTypes sets the order customers and sellers see.
func (h *BookingPlatformAdminHandler) ReorderAdminRequestTypes(c *gin.Context) {
	var body reorderAdminTypesBody
	if err := c.ShouldBindJSON(&body); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	if err := h.access.ReorderTypes(c.Request.Context(), body.SubCategoryID, body.IDs); err != nil {
		if errors.Is(err, bookingaccess.ErrTypeNotFound) {
			response.ErrorResponse(c, http.StatusBadRequest, "The list has changed. Reload and try again.", err, nil)
			return
		}
		adminTypeErr(c, err)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Order saved", nil)
}

// GetServiceRequestSettings returns the admin's booking request settings.
func (h *BookingPlatformAdminHandler) GetServiceRequestSettings(c *gin.Context) {
	cfg, err := h.config.Resolve(c.Request.Context(), interfaces.ConfigScope{})
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load settings", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Settings", gin.H{"expiry_hours": cfg.Int(expiryHoursKey)})
}

type putServiceRequestSettingsBody struct {
	ExpiryHours int `json:"expiry_hours" binding:"required"`
}

// PutServiceRequestSettings sets how long a request waits for the seller.
func (h *BookingPlatformAdminHandler) PutServiceRequestSettings(c *gin.Context) {
	var body putServiceRequestSettingsBody
	if err := c.ShouldBindJSON(&body); err != nil || body.ExpiryHours < 1 || body.ExpiryHours > 720 {
		response.ErrorResponse(c, http.StatusBadRequest, "Enter between 1 and 720 hours", err, nil)
		return
	}
	if err := h.config.SetOverride(c.Request.Context(), domain.ConfigLevelPlatform, "",
		map[string]any{expiryHoursKey: body.ExpiryHours}, c.GetString("userId")); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Failed to save settings", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Settings saved", gin.H{"expiry_hours": body.ExpiryHours})
}

// ListShopBookingsAdmin is the admin's read-only view of one shop's bookings:
// appointments in [from, to] (shop-local dates) and its booking requests.
func (h *BookingPlatformAdminHandler) ListShopBookingsAdmin(c *gin.Context) {
	if h.bookings == nil || h.serviceRequests == nil {
		serviceRequestsUnavailable(c)
		return
	}
	ctx := c.Request.Context()
	shopID := c.Param("shop_id")
	loc := time.FixedZone("IST", 5*3600+1800)
	if cfg, err := h.config.Resolve(ctx, interfaces.ConfigScope{ShopID: shopID}); err == nil {
		if l, lerr := time.LoadLocation(cfg.String("booking.timezone")); lerr == nil {
			loc = l
		}
	}
	from, err1 := time.ParseInLocation("2006-01-02", c.Query("from"), loc)
	to, err2 := time.ParseInLocation("2006-01-02", c.Query("to"), loc)
	if err1 != nil || err2 != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid dates (YYYY-MM-DD)", nil, nil)
		return
	}
	end := to.AddDate(0, 0, 1)
	if !end.After(from) || end.Sub(from) > maxBookingRangeDays*24*time.Hour {
		response.ErrorResponse(c, http.StatusBadRequest, "Choose a range of up to 62 days", nil, nil)
		return
	}
	bookings, err := h.bookings.ListShopBookings(ctx, shopID, from, end)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load bookings", err, nil)
		return
	}
	expireDue(ctx, h.serviceRequests, h.notifier)
	reqs, err := h.serviceRequests.ListForShop(ctx, servicerequest.ListFilter{ShopID: shopID, Limit: 100})
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load booking requests", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Shop bookings", gin.H{"appointments": bookings, "requests": reqs})
}
