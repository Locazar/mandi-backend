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
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/service/accountdeletion"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingaccess"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingphotos"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingqr"
	"github.com/rohit221990/mandi-backend/pkg/service/cloud"
	"github.com/rohit221990/mandi-backend/pkg/service/servicerequest"
	"github.com/rohit221990/mandi-backend/pkg/service/shopfeatures"
	"github.com/rohit221990/mandi-backend/pkg/service/shoplink"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// BookingSellerHandler serves the seller-facing booking endpoints. The shop is
// resolved from the authenticated admin (seller).
type BookingSellerHandler struct {
	admin   interfaces.BookingAdminUseCase
	config  interfaces.BookingConfigUseCase
	booking interfaces.BookingUseCase
	// icsSecret must match BookingPublicHandler's — see booking_calendar_feed.go.
	icsSecret string
	// cloudService turns stored image keys into public URLs (same resolver
	// the catalog/offers APIs use), so clients never guess the bucket.
	cloudService cloud.CloudService
	// access is the admin's per-shop switch for appointment booking.
	access *bookingaccess.Store
	// photos holds the pictures the seller uploads for each service.
	photos *bookingphotos.Store
	// serviceRequests are customers' booking requests; notifier tells the
	// customer the seller's answer. Set with WithServiceRequests.
	serviceRequests *servicerequest.Store
	notifier        interfaces.NotificationUseCase
	// shopLinks builds the shop's public share link. Set with WithShopLinks.
	shopLinks *shoplink.Store
	// qr is the shop's appointment QR. Set with WithBookingQR.
	qr             *bookingqr.Store
	qrRedirectBase string
	// accounts deletes the seller's account. Set with WithAccountDeletion.
	accounts *accountdeletion.Store
}

// WithShopLinks wires the share-link lookup behind GET /seller/shop/share-link.
func (h *BookingSellerHandler) WithShopLinks(s *shoplink.Store) *BookingSellerHandler {
	h.shopLinks = s
	return h
}

// ShopShareLink returns the link the seller app puts on the shop share card:
// the shop's name-based address (no internal id), plus its booking page.
func (h *BookingSellerHandler) ShopShareLink(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	if h.shopLinks == nil {
		response.ErrorResponse(c, http.StatusServiceUnavailable, "Share link is not available", nil, nil)
		return
	}
	link, err := h.shopLinks.ForShop(c.Request.Context(), shopID)
	if err != nil {
		if errors.Is(err, shoplink.ErrNoShop) {
			response.ErrorResponse(c, http.StatusNotFound, "No shop found for this seller", err, nil)
			return
		}
		response.ErrorResponse(c, http.StatusInternalServerError, "Could not build the share link", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "share link", link)
}

func NewBookingSellerHandler(
	admin interfaces.BookingAdminUseCase,
	config interfaces.BookingConfigUseCase,
	booking interfaces.BookingUseCase,
	icsSecret string,
	cloudService cloud.CloudService,
	access *bookingaccess.Store,
	photos *bookingphotos.Store,
) *BookingSellerHandler {
	return &BookingSellerHandler{
		photos:       photos,
		access:       access,
		admin:        admin,
		config:       config,
		booking:      booking,
		icsSecret:    icsSecret,
		cloudService: cloudService,
	}
}

// GetCalendarFeedURL returns the path+query for this shop's public, token-
// gated iCalendar subscription feed — paste-able into Google/Apple/Outlook
// calendar's "subscribe by URL", or shareable with anyone (read-only; no
// Locazar sign-in needed to view it). The caller (seller-app) prefixes this
// with the API base URL it already knows.
func (h *BookingSellerHandler) GetCalendarFeedURL(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	token := calendarFeedToken(h.icsSecret, shopID)
	path := "/api/booking/public/calendar/" + shopID + "?token=" + token
	response.SuccessResponse(c, http.StatusOK, "Calendar feed URL", gin.H{"path": path})
}

// shopID resolves the authenticated seller's shop, writing an error response and
// returning ok=false if it cannot be determined.
func (h *BookingSellerHandler) shopID(c *gin.Context) (string, bool) {
	adminID := c.GetString("userId")
	if adminID == "" {
		response.ErrorResponse(c, http.StatusUnauthorized, "Unauthenticated", nil, nil)
		return "", false
	}
	shopID, err := h.admin.ShopIDForAdmin(c.Request.Context(), adminID)
	if err != nil || shopID == "" {
		response.ErrorResponse(c, http.StatusNotFound, "No shop found for this seller", err, nil)
		return "", false
	}
	return shopID, true
}

// GetSettings returns the resolved shop config and the seller-editable catalog.
func (h *BookingSellerHandler) GetSettings(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	cfg, err := h.config.Resolve(c.Request.Context(), interfaces.ConfigScope{ShopID: shopID})
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to resolve config", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking settings", gin.H{
		"resolved":      cfg,
		"editable_keys": h.config.SellerEditableKeys(),
	})
}

type putSettingsRequest struct {
	Values map[string]any `json:"values" binding:"required"`
}

// PutSettings validates and persists shop-level config overrides.
func (h *BookingSellerHandler) PutSettings(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok || !h.requireAccess(c, shopID) {
		return
	}
	var req putSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	if err := h.config.SetOverride(c.Request.Context(), domain.ConfigLevelShop, shopID, req.Values, c.GetString("userId")); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid settings", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Settings saved")
}

// ListSubCategories returns the shop's sub-categories with their appointment
// toggle state — the data source for the per-sub-category enable list.
func (h *BookingSellerHandler) ListSubCategories(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	subs, err := h.admin.ListBookableSubCategories(c.Request.Context(), shopID)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to list sub-categories", err, nil)
		return
	}
	// image_url is stored as a bare object key ("sub-categories/x.jpg");
	// return a full public URL like the catalog API does.
	if h.cloudService != nil {
		for i := range subs {
			subs[i].ImageURL = cloud.ResolveURL(h.cloudService, subs[i].ImageURL)
		}
	}
	response.SuccessResponse(c, http.StatusOK, "Sub-categories", subs)
}

// shopServiceSubIDs returns the shop's sub-categories in the Services
// department — the same rule the seller app uses for its Services tab.
func (h *BookingSellerHandler) shopServiceSubIDs(ctx context.Context, shopID string) ([]string, error) {
	subs, err := h.admin.ListBookableSubCategories(ctx, shopID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(subs))
	for _, s := range subs {
		if strings.EqualFold(strings.TrimSpace(s.DepartmentName), "services") {
			ids = append(ids, s.SubCategoryID)
		}
	}
	return ids, nil
}

// ListRequestTypes returns, for each of the shop's services that has booking
// types, those types and which ones the shop accepts.
func (h *BookingSellerHandler) ListRequestTypes(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	subIDs, err := h.shopServiceSubIDs(ctx, shopID)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load your services", err, nil)
		return
	}
	out, err := h.access.RequestTypes(ctx, shopID, subIDs)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load booking types", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking types", out)
}

type putRequestTypesRequest struct {
	// Required but may be empty (accept none); nil means the field was missing.
	TypeIDs *[]string `json:"type_ids"`
}

// PutRequestTypes replaces the booking types the shop accepts for one service.
func (h *BookingSellerHandler) PutRequestTypes(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok || !h.requireAccess(c, shopID) {
		return
	}
	var req putRequestTypesRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.TypeIDs == nil {
		response.ErrorResponse(c, http.StatusBadRequest, "type_ids is required", err, nil)
		return
	}
	ctx := c.Request.Context()
	subID, ok := h.ownService(c, shopID)
	if !ok {
		return
	}
	if err := h.access.SetAcceptedRequestTypes(ctx, shopID, subID, *req.TypeIDs); err != nil {
		if errors.Is(err, bookingaccess.ErrUnknownRequestType) {
			response.ErrorResponse(c, http.StatusBadRequest, "One of the booking types doesn't belong to this service", nil, nil)
			return
		}
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to save booking types", err, nil)
		return
	}
	out, err := h.access.RequestTypes(ctx, shopID, []string{subID})
	if err != nil || len(out) == 0 {
		// Saved; the client can reload. Don't report the save as failed.
		if err != nil {
			log.Printf("booking request types: reload after save for shop %s: %v", shopID, err)
		}
		response.SuccessResponse(c, http.StatusOK, "Booking types saved", nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking types saved", out[0])
}

// ownService reads :sub_category_id and checks it is one of the shop's
// services; otherwise it writes the error response and returns false.
func (h *BookingSellerHandler) ownService(c *gin.Context, shopID string) (string, bool) {
	subID := strings.TrimSpace(c.Param("sub_category_id"))
	subIDs, err := h.shopServiceSubIDs(c.Request.Context(), shopID)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load your services", err, nil)
		return "", false
	}
	for _, id := range subIDs {
		if id == subID {
			return subID, true
		}
	}
	response.ErrorResponse(c, http.StatusBadRequest, "This service isn't one of your shop's services", nil, nil)
	return "", false
}

// respondServiceTypes answers with the service's booking types after a change
// that has already been saved; a failed reload is logged, not reported.
func (h *BookingSellerHandler) respondServiceTypes(c *gin.Context, shopID, subID, msg string) {
	out, err := h.access.RequestTypes(c.Request.Context(), shopID, []string{subID})
	if err != nil || len(out) == 0 {
		if err != nil {
			log.Printf("booking request types: reload after change for shop %s: %v", shopID, err)
		}
		response.SuccessResponse(c, http.StatusOK, msg, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, msg, out[0])
}

// serviceParam reads :sub_category_id and checks it is a service (an active
// Services sub-category); otherwise it writes the error and returns false.
// Unlike ownService it does not need the shop to list the service yet: the
// seller sets bulk orders up in the service's form, before saving it.
func (h *BookingSellerHandler) serviceParam(c *gin.Context) (string, bool) {
	subID := strings.TrimSpace(c.Param("sub_category_id"))
	ok, err := h.access.IsService(c.Request.Context(), subID)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load the service", err, nil)
		return "", false
	}
	if !ok {
		response.ErrorResponse(c, http.StatusBadRequest, "Large Orders are only for services", nil, nil)
		return "", false
	}
	return subID, true
}

// BulkStatus tells the seller app whether the shop has bulk orders on for any
// service, so it can show the booking icon.
func (h *BookingSellerHandler) BulkStatus(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	on, err := h.access.BulkEnabledAny(c.Request.Context(), shopID)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load large orders", err, nil)
		return
	}
	// "enabled" is the per-service switch (unchanged); "products" says some
	// product of the shop takes bulk orders.
	response.SuccessResponse(c, http.StatusOK, "Large Orders", gin.H{
		"enabled":  on,
		"products": h.access.ProductBulkAny(c.Request.Context(), shopID),
	})
}

// GetBulk returns one service's bulk order setup.
func (h *BookingSellerHandler) GetBulk(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	subID, ok := h.serviceParam(c)
	if !ok {
		return
	}
	out, err := h.access.Bulk(c.Request.Context(), shopID, subID)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load large orders", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Large Orders", out)
}

type putBulkRequest struct {
	Enabled *bool `json:"enabled"`
	// Required but may be empty; nil means the field was missing.
	TypeIDs *[]string `json:"type_ids"`
}

// PutBulk switches bulk orders on or off for a service and saves the types
// the seller takes.
func (h *BookingSellerHandler) PutBulk(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	var req putBulkRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Enabled == nil || req.TypeIDs == nil {
		response.ErrorResponse(c, http.StatusBadRequest, "enabled and type_ids are required", err, nil)
		return
	}
	subID, ok := h.serviceParam(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if *req.Enabled && len(*req.TypeIDs) == 0 {
		response.ErrorResponse(c, http.StatusBadRequest, "Choose at least one large order type", nil, nil)
		return
	}
	if err := h.access.SetBulk(ctx, shopID, subID, *req.Enabled, *req.TypeIDs); err != nil {
		if errors.Is(err, bookingaccess.ErrUnknownRequestType) {
			response.ErrorResponse(c, http.StatusBadRequest, "One of the large order types doesn't belong to this service", nil, nil)
			return
		}
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to save large orders", err, nil)
		return
	}
	out, err := h.access.Bulk(ctx, shopID, subID)
	if err != nil {
		// Saved; don't report the save as failed.
		log.Printf("large orders: reload after save for shop %s: %v", shopID, err)
		response.SuccessResponse(c, http.StatusOK, "Large Orders saved", nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Large Orders saved", out)
}

type addOwnOptionRequest struct {
	Name string `json:"name"`
}

// AddOwnRequestOption adds one of the seller's own bulk order types to a
// service ("Wedding clothes" for a laundry). It is accepted straight away.
// Bulk orders need no admin approval, so neither does this.
func (h *BookingSellerHandler) AddOwnRequestOption(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	var req addOwnOptionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Enter a name for the option", err, nil)
		return
	}
	subID, ok := h.serviceParam(c)
	if !ok {
		return
	}
	if err := h.access.AddOwnOption(c.Request.Context(), shopID, subID, req.Name); err != nil {
		switch {
		case errors.Is(err, bookingaccess.ErrTypeNameRequired):
			response.ErrorResponse(c, http.StatusBadRequest, "Enter a name for the option", nil, nil)
		case errors.Is(err, bookingaccess.ErrOwnOptionExists):
			response.ErrorResponse(c, http.StatusConflict, "This option is already in the list", nil, nil)
		case errors.Is(err, bookingaccess.ErrOwnOptionsFull):
			response.ErrorResponse(c, http.StatusBadRequest, "You can add up to 30 options for one service", nil, nil)
		default:
			response.ErrorResponse(c, http.StatusInternalServerError, "Failed to add the option", err, nil)
		}
		return
	}
	h.respondServiceTypes(c, shopID, subID, "Option added")
}

// RemoveOwnRequestOption removes one of the seller's own bulk order types.
func (h *BookingSellerHandler) RemoveOwnRequestOption(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	subID, ok := h.serviceParam(c)
	if !ok {
		return
	}
	id := strings.TrimSpace(c.Param("type_id"))
	if err := h.access.RemoveOwnOption(c.Request.Context(), shopID, subID, id); err != nil {
		if errors.Is(err, bookingaccess.ErrOwnOptionNotFound) {
			response.ErrorResponse(c, http.StatusNotFound, "This option was already removed", nil, nil)
			return
		}
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to remove the option", err, nil)
		return
	}
	h.respondServiceTypes(c, shopID, subID, "Option removed")
}

// ListServices lists all of the shop's bookable services (active + inactive).
func (h *BookingSellerHandler) ListServices(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	svcs, err := h.admin.ListServices(c.Request.Context(), shopID, false)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to list services", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Services", svcs)
}

type enableServiceRequest struct {
	SubCategoryID   string `json:"sub_category_id" binding:"required"`
	Name            string `json:"name"`
	Mode            string `json:"mode" binding:"required"`
	MenuDurationMin int    `json:"menu_duration_min"`
	PriceMinor      int64  `json:"price_minor"`
	Location        string `json:"location"`
	Active          bool   `json:"active"`
	// SlotStepMin: minutes between bookable start times; omit to leave as is.
	SlotStepMin *int `json:"slot_step_min"`
	// AppointmentType: one of the shop's appointment types; omit to leave as is.
	AppointmentType *string `json:"appointment_type"`
}

// EnableService toggles a sub-category into appointment scheduling.
func (h *BookingSellerHandler) EnableService(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok || !h.requireAccess(c, shopID) {
		return
	}
	var req enableServiceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	if req.AppointmentType != nil {
		key := strings.ToUpper(strings.TrimSpace(*req.AppointmentType))
		if key != "" && !h.access.HasType(c.Request.Context(), shopID, key) {
			response.ErrorResponse(c, http.StatusBadRequest, "That appointment type isn't enabled for your shop", nil, nil)
			return
		}
		req.AppointmentType = &key
	}
	svc, err := h.admin.EnableService(c.Request.Context(), interfaces.EnableServiceInput{
		ShopID:          shopID,
		SubCategoryID:   req.SubCategoryID,
		Name:            req.Name,
		Mode:            domain.BookingMode(req.Mode),
		MenuDurationMin: req.MenuDurationMin,
		PriceMinor:      req.PriceMinor,
		Location:        domain.ServiceLocation(req.Location),
		Active:          req.Active,
		SlotStepMin:     req.SlotStepMin,
		AppointmentType: req.AppointmentType,
	})
	if err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Failed to save service", err, nil)
		return
	}
	invalidateShopServices(shopID)
	response.SuccessResponse(c, http.StatusOK, "Service saved", svc)
}

// ListResources lists the shop's resources.
func (h *BookingSellerHandler) ListResources(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	res, err := h.admin.ListResources(c.Request.Context(), shopID, false)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to list resources", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Resources", res)
}

type upsertResourceRequest struct {
	ID         string   `json:"id"`
	Type       string   `json:"type" binding:"required"`
	Name       string   `json:"name" binding:"required"`
	ServiceIDs []string `json:"service_ids"`
	Capacity   int      `json:"capacity"`
	Active     *bool    `json:"active"`
}

// UpsertResource creates or updates a resource.
func (h *BookingSellerHandler) UpsertResource(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	var req upsertResourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	active := true
	if req.Active != nil {
		active = *req.Active
	}
	capacity := req.Capacity
	if capacity <= 0 {
		capacity = 1
	}
	res := &domain.BookingResource{
		ID:         req.ID,
		ShopID:     shopID,
		Type:       domain.ResourceType(req.Type),
		Name:       req.Name,
		ServiceIDs: req.ServiceIDs,
		Capacity:   capacity,
		Active:     active,
	}
	if err := h.admin.UpsertResource(c.Request.Context(), res); err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to save resource", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Resource saved", res)
}

type availabilityRuleRequest struct {
	Scope     string `json:"scope" binding:"required"` // SHOP | RESOURCE
	RefID     string `json:"ref_id"`
	Weekday   int    `json:"weekday"`
	OpenTime  string `json:"open_time" binding:"required"`
	CloseTime string `json:"close_time" binding:"required"`
}

// SetAvailabilityRule adds a weekly working-hours rule.
func (h *BookingSellerHandler) SetAvailabilityRule(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	var req availabilityRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	refID := req.RefID
	if req.Scope == "SHOP" {
		refID = shopID
	}
	rule := &domain.AvailabilityRule{
		Scope:     req.Scope,
		RefID:     refID,
		Weekday:   req.Weekday,
		OpenTime:  req.OpenTime,
		CloseTime: req.CloseTime,
	}
	if err := h.admin.UpsertAvailabilityRule(c.Request.Context(), shopID, rule); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Failed to save availability", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Availability saved", rule)
}

// ListBookings returns the shop's bookings for a date (default today).
func (h *BookingSellerHandler) ListBookings(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	// Resolve the shop's timezone so the default "today" boundary matches the
	// shop's local day, not UTC.
	loc := time.UTC
	if cfg, err := h.config.Resolve(c.Request.Context(), interfaces.ConfigScope{ShopID: shopID}); err == nil {
		if l, lerr := time.LoadLocation(cfg.String("booking.timezone")); lerr == nil {
			loc = l
		}
	}
	dateStr := c.Query("date")
	var day time.Time
	if dateStr == "" {
		now := time.Now().In(loc)
		day = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	} else {
		d, err := time.ParseInLocation("2006-01-02", dateStr, loc)
		if err != nil {
			response.ErrorResponse(c, http.StatusBadRequest, "Invalid date (YYYY-MM-DD)", err, nil)
			return
		}
		day = d
	}
	bookings, err := h.admin.ListShopBookings(c.Request.Context(), shopID, day, day.AddDate(0, 0, 1))
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to list bookings", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Bookings", bookings)
}

// maxBookingRangeDays caps ListBookingsRange so one call can't scan the
// shop's whole history.
const maxBookingRangeDays = 62

// ListBookingsRange returns the shop's bookings from `from` to `to`
// (both YYYY-MM-DD, inclusive, shop-local days) in one call — the seller
// app's "all upcoming dates" view. Additive: ListBookings is unchanged.
func (h *BookingSellerHandler) ListBookingsRange(c *gin.Context) {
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
	end := to.AddDate(0, 0, 1) // inclusive `to`
	if !end.After(from) || end.Sub(from) > maxBookingRangeDays*24*time.Hour {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid date range", nil, nil)
		return
	}
	bookings, err := h.admin.ListShopBookings(c.Request.Context(), shopID, from, end)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to list bookings", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Bookings", bookings)
}

type createWalkInRequest struct {
	ServiceIDs []string `json:"service_ids" binding:"required"`
	ResourceID string   `json:"resource_id"`
	Start      string   `json:"start" binding:"required"`
	Name       string   `json:"name"`
	Phone      string   `json:"phone"`
}

// CreateWalkIn creates a walk-in/phone booking on behalf of a customer.
func (h *BookingSellerHandler) CreateWalkIn(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	var req createWalkInRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	start, err := time.Parse(time.RFC3339, req.Start)
	if err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid start time (RFC3339)", err, nil)
		return
	}
	b, err := h.booking.CreateBooking(c.Request.Context(), interfaces.CreateBookingInput{
		ShopID:        shopID,
		ServiceIDs:    req.ServiceIDs,
		ResourceID:    req.ResourceID,
		Start:         start.UTC(),
		CustomerName:  req.Name,
		CustomerPhone: req.Phone,
		Source:        domain.BookingSourceWalkIn,
	})
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to create walk-in", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusCreated, "Walk-in created", b)
}

// sellerActionStatus maps a seller action path segment to a target status.
var sellerActionStatus = map[string]domain.BookingStatus{
	"accept":  domain.BookingConfirmed,
	"decline": domain.BookingDeclined,
	"checkin": domain.BookingCheckedIn,
	"start":   domain.BookingInService,
	"done":    domain.BookingCompleted,
	"no-show": domain.BookingNoShow,
	"cancel":  domain.BookingCancelledBySeller,
	// Service stopped midway; the note (reason) is required.
	"incomplete": domain.BookingIncomplete,
}

// bookingActionRequest is an optional body for BookingAction — only
// cancel/decline meaningfully use Note; every other action ignores it.
type bookingActionRequest struct {
	Note string `json:"note"`
}

// BookingAction applies a seller action (accept/decline/start/done/no-show/...).
func (h *BookingSellerHandler) BookingAction(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	id := c.Param("id")
	action := c.Param("action")
	to, known := sellerActionStatus[action]
	if !known {
		response.ErrorResponse(c, http.StatusBadRequest, "Unknown action", nil, nil)
		return
	}
	// Body is optional — most actions (accept/start/done/...) send none.
	var req bookingActionRequest
	_ = c.ShouldBindJSON(&req)
	// requireShopID scopes the transition to the caller's shop (no cross-tenant).
	b, err := h.booking.Transition(c.Request.Context(), id, shopID, to, domain.ActorSeller, action, req.Note)
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to update booking", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking updated", b)
}

// GetAccess tells the seller app whether the admin has enabled appointment
// booking for this shop, so it can show or hide the whole feature.
func (h *BookingSellerHandler) GetAccess(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	// The shop's latest request to have booking switched on (nil if it never
	// asked), so the seller app can show "Requested" without a second call.
	// A read failure just leaves it out — the access answer still goes back.
	req, err := h.access.LatestRequest(c.Request.Context(), shopID)
	if err != nil {
		log.Printf("[booking] GetAccess: latest request for shop %s: %v", shopID, err)
		req = nil
	}
	response.SuccessResponse(c, http.StatusOK, "Booking access", gin.H{
		"allowed": h.access.Allowed(c.Request.Context(), shopID),
		"request": req,
	})
}

type requestAccessBody struct {
	Note string `json:"note"`
}

// RequestAccess lets a seller ask Locazar to switch on booking management for
// their shop. Asking again while a request is pending returns that request.
func (h *BookingSellerHandler) RequestAccess(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	var body requestAccessBody
	_ = c.ShouldBindJSON(&body) // the note is optional
	req, created, err := h.access.CreateRequest(c.Request.Context(), shopID, body.Note)
	switch {
	case errors.Is(err, bookingaccess.ErrAlreadyAllowed):
		response.ErrorResponse(c, http.StatusConflict, "Booking is already enabled for your shop.", err, nil)
		return
	case err != nil:
		response.ErrorResponse(c, http.StatusInternalServerError, "Couldn't send your request. Please try again.", err, nil)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	response.SuccessResponse(c, status, "Request sent", gin.H{"request": req, "created": created})
}

// requireAccess refuses changes for a shop the admin hasn't enabled booking
// for. Reading stays open so a shop switched off can still see its bookings.
func (h *BookingSellerHandler) requireAccess(c *gin.Context, shopID string) bool {
	if h.access.Allowed(c.Request.Context(), shopID) {
		return true
	}
	response.ErrorResponse(c, http.StatusForbidden,
		"Appointments aren't enabled for your shop yet. Please contact Locazar support.", nil, nil)
	return false
}

// GetTypes lists the appointment types the admin gave this shop and which one
// the seller made their default.
func (h *BookingSellerHandler) GetTypes(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	types, def, err := h.access.ShopTypes(c.Request.Context(), shopID)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to load appointment types", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Appointment types", gin.H{
		"allowed": h.access.Allowed(c.Request.Context(), shopID),
		"types":   types,
		"default": def,
	})
}

type setDefaultTypeRequest struct {
	// Type is the key to make the default; empty clears the default.
	Type string `json:"type"`
}

// SetDefaultType saves (or, with an empty type, clears) the seller's default
// appointment type, so Appointments opens straight into it.
func (h *BookingSellerHandler) SetDefaultType(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	var req setDefaultTypeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	switch err := h.access.SetDefaultType(c.Request.Context(), shopID, req.Type); {
	case err == nil:
		response.SuccessResponse(c, http.StatusOK, "Default saved", gin.H{"default": strings.ToUpper(strings.TrimSpace(req.Type))})
	case errors.Is(err, bookingaccess.ErrInvalidType):
		response.ErrorResponse(c, http.StatusBadRequest, "That appointment type isn't enabled for your shop", err, nil)
	default:
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to save the default", err, nil)
	}
}

// ── Service photos ──────────────────────────────────────────────────────────

const maxServicePhotoBytes = 8 << 20

var servicePhotoTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true}

type servicePhotoJSON struct {
	ID  int64  `json:"id"`
	URL string `json:"url"`
}

func (h *BookingSellerHandler) photoList(ctx context.Context, serviceID string) []servicePhotoJSON {
	out := []servicePhotoJSON{}
	m, err := h.photos.List(ctx, []string{serviceID})
	if err != nil {
		return out
	}
	for _, p := range m[serviceID] {
		out = append(out, servicePhotoJSON{ID: p.ID, URL: cloud.ResolveURL(h.cloudService, p.ObjectKey)})
	}
	return out
}

// ListServicePhotos lists the photos of one of the seller's services.
func (h *BookingSellerHandler) ListServicePhotos(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	serviceID := c.Param("id")
	if !h.ownsService(c, shopID, serviceID) {
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Service photos", h.photoList(c.Request.Context(), serviceID))
}

// AddServicePhoto uploads one picture (form field "image") for a service.
func (h *BookingSellerHandler) AddServicePhoto(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok || !h.requireAccess(c, shopID) {
		return
	}
	serviceID := c.Param("id")
	if !h.ownsService(c, shopID, serviceID) {
		return
	}
	if !shopfeatures.Enabled(c.Request.Context(), shopID, shopfeatures.ServicePhotos) {
		response.ErrorResponse(c, http.StatusForbidden,
			"Service photos is not part of your plan. Contact Locazar to enable it.", nil, nil)
		return
	}
	fh, err := c.FormFile("image")
	if err != nil || fh == nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Choose a photo to upload", err, nil)
		return
	}
	if fh.Size <= 0 || fh.Size > maxServicePhotoBytes {
		response.ErrorResponse(c, http.StatusBadRequest, "The photo must be smaller than 8 MB", nil, nil)
		return
	}
	f, err := fh.Open()
	if err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Could not read the photo", err, nil)
		return
	}
	head := make([]byte, 512)
	n, _ := f.Read(head)
	f.Close()
	ctype := http.DetectContentType(head[:n])
	if !servicePhotoTypes[ctype] {
		response.ErrorResponse(c, http.StatusBadRequest, "Use a JPG, PNG or WebP photo", nil, nil)
		return
	}
	// Check there is room before storing the file.
	if m, err := h.photos.List(c.Request.Context(), []string{serviceID}); err == nil && len(m[serviceID]) >= bookingphotos.MaxPerService {
		response.ErrorResponse(c, http.StatusConflict, fmt.Sprintf("A service can have up to %d photos", bookingphotos.MaxPerService), nil, nil)
		return
	}
	key, err := h.cloudService.SaveFile(c.Request.Context(), fh, cloud.SaveOptions{
		Namespace: "booking-services", Visibility: cloud.VisibilityPublic, ContentType: ctype,
	})
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to upload the photo", err, nil)
		return
	}
	p, err := h.photos.Add(c.Request.Context(), shopID, serviceID, key)
	if err != nil {
		_ = h.cloudService.DeleteObject(c.Request.Context(), key) // do not leave an orphan file
		switch {
		case errors.Is(err, bookingphotos.ErrLimit):
			response.ErrorResponse(c, http.StatusConflict, fmt.Sprintf("A service can have up to %d photos", bookingphotos.MaxPerService), nil, nil)
		case errors.Is(err, bookingphotos.ErrNotFound):
			response.ErrorResponse(c, http.StatusNotFound, "Service not found", nil, nil)
		default:
			response.ErrorResponse(c, http.StatusInternalServerError, "Failed to save the photo", err, nil)
		}
		return
	}
	invalidateShopServices(shopID)
	response.SuccessResponse(c, http.StatusCreated, "Photo added", servicePhotoJSON{ID: p.ID, URL: cloud.ResolveURL(h.cloudService, key)})
}

// DeleteServicePhoto removes one photo of a service.
func (h *BookingSellerHandler) DeleteServicePhoto(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("photo_id"), 10, 64)
	if err != nil || id <= 0 {
		response.ErrorResponse(c, http.StatusNotFound, "Photo not found", nil, nil)
		return
	}
	key, err := h.photos.Delete(c.Request.Context(), shopID, c.Param("id"), id)
	if err != nil {
		if errors.Is(err, bookingphotos.ErrNotFound) {
			response.ErrorResponse(c, http.StatusNotFound, "Photo not found", nil, nil)
			return
		}
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to delete the photo", err, nil)
		return
	}
	_ = h.cloudService.DeleteObject(c.Request.Context(), key)
	invalidateShopServices(shopID)
	response.SuccessResponse(c, http.StatusOK, "Photo removed", nil)
}

// ownsService answers 404 unless the service belongs to the seller's shop.
func (h *BookingSellerHandler) ownsService(c *gin.Context, shopID, serviceID string) bool {
	svcs, err := h.admin.ListServices(c.Request.Context(), shopID, false)
	if err == nil {
		for _, s := range svcs {
			if s.ID == serviceID {
				return true
			}
		}
	}
	response.ErrorResponse(c, http.StatusNotFound, "Service not found", err, nil)
	return false
}
