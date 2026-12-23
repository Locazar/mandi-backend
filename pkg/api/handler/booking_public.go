package handler

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingphotos"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingqr"
	"github.com/rohit221990/mandi-backend/pkg/service/cloud"
	"github.com/rohit221990/mandi-backend/pkg/service/servicerequest"
	"github.com/rohit221990/mandi-backend/pkg/service/servicetypes"
	"github.com/rohit221990/mandi-backend/pkg/service/shopfeatures"
	"github.com/rohit221990/mandi-backend/pkg/usecase"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"gorm.io/gorm"
)

// BookingPublicHandler serves the customer-facing booking endpoints.
type BookingPublicHandler struct {
	booking interfaces.BookingUseCase
	config  interfaces.BookingConfigUseCase
	admin   interfaces.BookingAdminUseCase
	// icsSecret derives each shop's public calendar-feed token (see
	// booking_calendar_feed.go) — reuses the existing admin-auth signing key
	// rather than provisioning a new secret.
	icsSecret string
	// notifier stores a customer's website push token so booking updates
	// (confirmed / declined) reach their browser.
	notifier interfaces.NotificationUseCase
	// cloudService turns a stored sub-category image key into a public URL
	// (same resolver the seller app's service list uses). Optional.
	cloudService cloud.CloudService
	// photos are the pictures sellers uploaded for their services.
	photos *bookingphotos.Store
	// serviceRequests are customers' booking requests (set with
	// WithServiceRequests; nil = not wired, endpoints answer 503).
	serviceRequests *servicerequest.Store
	// qr resolves a scanned appointment-QR code to its shop (WithBookingQR).
	qr *bookingqr.Store
}

func NewBookingPublicHandler(
	booking interfaces.BookingUseCase,
	config interfaces.BookingConfigUseCase,
	admin interfaces.BookingAdminUseCase,
	icsSecret string,
	notifier interfaces.NotificationUseCase,
	cloudService cloud.CloudService,
	photos *bookingphotos.Store,
) *BookingPublicHandler {
	return &BookingPublicHandler{booking: booking, config: config, admin: admin, icsSecret: icsSecret, notifier: notifier, cloudService: cloudService, photos: photos}
}

// bookingErrStatus maps usecase sentinel errors to HTTP status codes.
func bookingErrStatus(err error) int {
	switch {
	case errors.Is(err, usecase.ErrBookingDisabled), errors.Is(err, usecase.ErrBookingPaused):
		return http.StatusConflict
	case errors.Is(err, usecase.ErrNoShowWindowClosed), errors.Is(err, usecase.ErrNextSlotBusy),
		errors.Is(err, usecase.ErrNoNextSlot), errors.Is(err, usecase.ErrNotLate):
		return http.StatusConflict
	case errors.Is(err, usecase.ErrRescheduleLimit), errors.Is(err, usecase.ErrRescheduleTooLate),
		errors.Is(err, usecase.ErrNoProposal), errors.Is(err, usecase.ErrSameTime):
		return http.StatusConflict
	case errors.Is(err, usecase.ErrOutsideWindow), errors.Is(err, usecase.ErrTooManyActive),
		errors.Is(err, usecase.ErrQueueFull), errors.Is(err, usecase.ErrInvalidTransition):
		return http.StatusBadRequest
	case errors.Is(err, usecase.ErrStaffBusy):
		return http.StatusConflict
	case errors.Is(err, usecase.ErrSlotTaken), errors.Is(err, usecase.ErrTimeBlocked),
		errors.Is(err, usecase.ErrBlockHasBookings), errors.Is(err, usecase.ErrCustomerOverlap),
		errors.Is(err, usecase.ErrStaleBooking):
		return http.StatusConflict
	case errors.Is(err, usecase.ErrCustomerBlocked):
		return http.StatusForbidden
	case errors.Is(err, usecase.ErrNoResource):
		return http.StatusConflict
	case errors.Is(err, usecase.ErrBookingForbidden):
		return http.StatusNotFound // don't leak that a booking exists at another shop
	case errors.Is(err, usecase.ErrInvalidInput), errors.Is(err, usecase.ErrNotCompleted),
		errors.Is(err, usecase.ErrFeedbackClosed):
		return http.StatusBadRequest
	case errors.Is(err, usecase.ErrFeedbackExists):
		return http.StatusConflict
	case errors.Is(err, gorm.ErrRecordNotFound):
		return http.StatusNotFound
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
		"enabled":      cfg.Bool("booking.enabled"),
		"paused":       cfg.String("booking.pausedUntil"),
		"enabledModes": cfg.StringSlice("booking.enabledModes"),
		"approvalMode": cfg.String("booking.approvalMode"),
		"priceDisplay": cfg.Bool("booking.priceDisplay"),
		// Off hides provider names: the staff list below comes back empty too.
		"showProviderNames": cfg.Bool("booking.showProviderNames"),
		"timezone":          cfg.String("booking.timezone"),
		"minLeadMin":        cfg.Int("booking.minLeadMin"),
		"maxAdvanceDays":    cfg.Int("booking.maxAdvanceDays"),
		// Shown on the booking page ("free to cancel until …", "slot held for …").
		"cancelCutoffMin": cfg.Int("cancel.lateCancelMin"),
		"graceMin":        cfg.Int("late.graceMin"),
		"slotStepMin":     cfg.Int("slot.stepMin"),
	})
}

// publicStaff is a staff member as customers see it: no internal fields.
type publicStaff struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Role       string   `json:"role"`
	ServiceIDs []string `json:"service_ids"`
}

// ListShopStaff returns the shop's active staff members and the services each
// offers, so a customer can pick who they want (or "any available"). Chairs and
// other equipment are not people and are left out. A staff member with no
// services listed offers every service.
func (h *BookingPublicHandler) ListShopStaff(c *gin.Context) {
	// A shop with booking off, or with provider names switched off, shows no
	// staff: the customer apps then skip "Who would you like?" and any
	// provider name on a booking.
	if cfg, err := h.config.Resolve(c.Request.Context(), interfaces.ConfigScope{ShopID: c.Param("shop_id")}); err != nil || !cfg.Bool("booking.enabled") || !cfg.Bool("booking.showProviderNames") {
		response.SuccessResponse(c, http.StatusOK, "Booking staff", []publicStaff{})
		return
	}
	res, err := h.admin.ListResources(c.Request.Context(), c.Param("shop_id"), true)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to list staff", err, nil)
		return
	}
	out := make([]publicStaff, 0, len(res))
	for _, r := range res {
		if r.Type != domain.ResourceStaff {
			continue
		}
		ids := make([]string, 0, len(r.ServiceIDs))
		ids = append(ids, r.ServiceIDs...)
		out = append(out, publicStaff{ID: r.ID, Name: r.Name, Role: "", ServiceIDs: ids})
	}
	response.SuccessResponse(c, http.StatusOK, "Booking staff", out)
}

// ListShopServices returns a shop's active bookable services.
func (h *BookingPublicHandler) ListShopServices(c *gin.Context) {
	shopID := c.Param("shop_id")
	if v, ok := shopServices.get(shopID); ok {
		if cached, ok := v.([]publicBookingService); ok {
			response.SuccessResponse(c, http.StatusOK, "Booking services", cached)
			return
		}
	}
	svcs, err := h.admin.ListServices(c.Request.Context(), shopID, true)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to list services", err, nil)
		return
	}
	// Each service also carries its sub-category's image so the shop page can
	// show a photo even when the shop has no matching product. Best-effort: if
	// the images can't be read the list is returned without them.
	images := map[string]string{}
	if subs, err := h.admin.ListBookableSubCategories(c.Request.Context(), shopID); err == nil {
		for _, s := range subs {
			url := s.ImageURL
			if h.cloudService != nil {
				url = cloud.ResolveURL(h.cloudService, url)
			}
			images[s.SubCategoryID] = url
		}
	}
	// The pictures the seller uploaded for each service (best-effort).
	ids := make([]string, 0, len(svcs))
	for _, s := range svcs {
		ids = append(ids, s.ID)
	}
	uploaded := map[string][]bookingphotos.Photo{}
	if shopfeatures.Enabled(c.Request.Context(), shopID, shopfeatures.ServicePhotos) {
		uploaded, _ = h.photos.List(c.Request.Context(), ids)
	}
	// What the seller filled in for each service (best-effort, like the photos).
	answers := map[string][]servicetypes.Value{}
	if st := servicetypes.Default(); st != nil {
		if a, err := st.ServiceValues(c.Request.Context(), ids); err == nil {
			answers = a
		}
	}
	out := make([]publicBookingService, 0, len(svcs))
	for _, s := range svcs {
		photos := []string{}
		for _, p := range uploaded[s.ID] {
			if u := cloud.ResolveURL(h.cloudService, p.ObjectKey); u != "" {
				photos = append(photos, u)
			}
		}
		attrs := answers[s.ID]
		if attrs == nil {
			attrs = []servicetypes.Value{}
		}
		out = append(out, publicBookingService{BookingService: s, ImageURL: images[s.SubCategoryID], Photos: photos, Attributes: attrs})
	}
	if len(out) > 0 {
		shopServices.put(shopID, out)
	}
	response.SuccessResponse(c, http.StatusOK, "Booking services", out)
}

// publicBookingService is a bookable service plus its image URL.
type publicBookingService struct {
	domain.BookingService
	ImageURL string `json:"image_url"`
	// Photos are the pictures the seller uploaded for this service.
	Photos []string `json:"photos"`
	// Attributes are the details the seller filled in (for example "Serves:
	// Women"), in the order the admin set.
	Attributes []servicetypes.Value `json:"attributes"`
}

// bookableRef marks one active, bookable service for the customer home feed.
type bookableRef struct {
	ShopID        string `json:"shop_id"`
	SubCategoryID string `json:"sub_category_id"`
	ServiceID     string `json:"service_id"`
	Mode          string `json:"mode"`
	Name          string `json:"name"`
}

// ListBookable returns the active services for the given shops that are
// actually bookable right now — i.e. the seller has enabled the service AND
// turned booking on for the shop AND it isn't paused for today. Fully batched:
// one query for the services, one override fetch for all shops' config (via
// ResolveMany) — no N+1 over the feed. Public: reveals only what's bookable.
// Pause logic mirrors CreateBooking so the home "Book" buttons never point at a
// shop that would then reject with ErrBookingPaused.
func (h *BookingPublicHandler) ListBookable(c *gin.Context) {
	raw := c.Query("shop_ids")
	if strings.TrimSpace(raw) == "" {
		response.SuccessResponse(c, http.StatusOK, "Bookable services", []bookableRef{})
		return
	}

	// Trim each id, drop blanks and duplicates, cap the batch.
	seen := make(map[string]bool)
	shopIDs := make([]string, 0)
	for _, part := range strings.Split(raw, ",") {
		id := strings.TrimSpace(part)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		shopIDs = append(shopIDs, id)
		if len(shopIDs) >= 60 { // keep the batch bounded
			break
		}
	}
	if len(shopIDs) == 0 {
		response.SuccessResponse(c, http.StatusOK, "Bookable services", []bookableRef{})
		return
	}

	services, err := h.admin.ListActiveServicesByShops(c.Request.Context(), shopIDs)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to list bookable services", err, nil)
		return
	}

	byShop := make(map[string][]domain.BookingService, len(shopIDs))
	for _, s := range services {
		byShop[s.ShopID] = append(byShop[s.ShopID], s)
	}

	// Resolve config for all shops that have services in ONE override fetch.
	scopes := make([]interfaces.ConfigScope, 0, len(byShop))
	for _, shopID := range shopIDs {
		if len(byShop[shopID]) > 0 {
			scopes = append(scopes, interfaces.ConfigScope{ShopID: shopID})
		}
	}
	configs, err := h.config.ResolveMany(c.Request.Context(), scopes)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to resolve booking config", err, nil)
		return
	}

	now := time.Now()
	out := make([]bookableRef, 0, len(services))
	// Iterate shopIDs (not a map) so the output order is deterministic.
	for _, shopID := range shopIDs {
		svcs := byShop[shopID]
		if len(svcs) == 0 {
			continue
		}
		cfg, ok := configs[interfaces.ConfigScope{ShopID: shopID}]
		if !ok || !cfg.Bool("booking.enabled") {
			continue // seller hasn't turned booking on for this shop
		}
		// Skip shops paused for today (same check as CreateBooking).
		if pu := cfg.String("booking.pausedUntil"); pu != "" {
			if until, perr := time.Parse(time.RFC3339, pu); perr == nil && until.After(now) {
				continue
			}
		}
		for _, s := range svcs {
			out = append(out, bookableRef{
				ShopID:        s.ShopID,
				SubCategoryID: s.SubCategoryID,
				ServiceID:     s.ID,
				Mode:          string(s.Mode),
				Name:          s.Name,
			})
		}
	}
	response.SuccessResponse(c, http.StatusOK, "Bookable services", out)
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
	// ConfirmOverlap is the customer's yes to a time that overlaps another
	// booking of theirs (after the first attempt answered 409 with a warning).
	ConfirmOverlap bool `json:"confirm_overlap"`
}

// bookingErrData is the extra payload some booking errors carry: the next free
// times after "slot just taken", or the customer's own clashing bookings.
func bookingErrData(err error) any {
	var taken *usecase.SlotTakenError
	if errors.As(err, &taken) {
		return gin.H{"alternatives": taken.Alternatives}
	}
	var overlap *usecase.CustomerOverlapError
	if errors.As(err, &overlap) {
		type clash struct {
			ShopID string     `json:"shop_id"`
			Start  *time.Time `json:"start"`
			End    *time.Time `json:"end"`
		}
		out := make([]clash, 0, len(overlap.Existing))
		for _, b := range overlap.Existing {
			out = append(out, clash{ShopID: b.ShopID, Start: b.StartAt, End: b.EndAt})
		}
		return gin.H{"overlapping": out, "can_confirm": true}
	}
	return nil
}

// CreateBooking creates a SLOT booking. An Idempotency-Key header makes a
// retried request return the first booking instead of creating another.
func (h *BookingPublicHandler) CreateBooking(c *gin.Context) {
	var req createBookingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	req.ShopID = resolveShopRef(c, req.ShopID)
	start, err := time.Parse(time.RFC3339, req.Start)
	if err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid start time (RFC3339)", err, nil)
		return
	}
	// A customer booking online must give a name and a real mobile number.
	name, phone, cerr := cleanContact(req.Name, req.Phone)
	if cerr != nil {
		response.ErrorResponse(c, http.StatusBadRequest, cerr.Error(), cerr, nil)
		return
	}
	req.Name, req.Phone = name, phone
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

		IdempotencyKey: c.GetHeader("Idempotency-Key"),
		ConfirmOverlap: req.ConfirmOverlap,
	}
	b, err := h.booking.CreateBooking(c.Request.Context(), in)
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to create booking", err, bookingErrData(err))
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
	req.ShopID = resolveShopRef(c, req.ShopID)
	name, phone, cerr := cleanContact(req.Name, req.Phone)
	if cerr != nil {
		response.ErrorResponse(c, http.StatusBadRequest, cerr.Error(), cerr, nil)
		return
	}
	b, err := h.booking.CreateToken(c.Request.Context(), req.ShopID, req.ServiceID,
		c.GetString("userId"), name, phone, domain.BookingSourceWeb)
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
	updated, err := h.booking.Transition(c.Request.Context(), b.ID, "", to, actor, "via status page", "")
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to update booking", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking updated", updated)
}

type registerWebPushRequest struct {
	Token string `json:"token" binding:"required"`
}

// RegisterWebPush links the signed-in customer's browser push token to their
// account (owner_type "user", platform "web"), so booking confirmations and
// declines reach the website as notifications. The owner is taken from the
// auth token — never from the request body.
func (h *BookingPublicHandler) RegisterWebPush(c *gin.Context) {
	userID := c.GetString("userId")
	if userID == "" {
		response.ErrorResponse(c, http.StatusUnauthorized, "Sign in required", nil, nil)
		return
	}
	var req registerWebPushRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	if h.notifier == nil {
		response.ErrorResponse(c, http.StatusServiceUnavailable, "Notifications unavailable", nil, nil)
		return
	}
	if err := h.notifier.RegisterDeviceToken(c.Request.Context(), request.NotificationDeviceToken{
		OwnerID:   userID,
		OwnerType: "user",
		Token:     req.Token,
		Platform:  "web",
	}); err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Failed to register for notifications", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Registered for booking notifications")
}

type rescheduleRequest struct {
	Start string `json:"start" binding:"required"` // RFC3339
}

// RescheduleByCode moves the customer's own booking to a new time.
func (h *BookingPublicHandler) RescheduleByCode(c *gin.Context) {
	var req rescheduleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	start, err := time.Parse(time.RFC3339, req.Start)
	if err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Invalid start time (RFC3339)", err, nil)
		return
	}
	b, err := h.booking.RescheduleByCode(c.Request.Context(), c.Param("code"), start.UTC())
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to reschedule booking", err, bookingErrData(err))
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Booking rescheduled", b)
}

// AcceptProposal accepts the new time the shop offered.
func (h *BookingPublicHandler) AcceptProposal(c *gin.Context) {
	b, err := h.booking.AcceptProposal(c.Request.Context(), c.Param("code"))
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to accept the new time", err, bookingErrData(err))
		return
	}
	response.SuccessResponse(c, http.StatusOK, "New time accepted", b)
}

// DeclineProposal turns down the new time the shop offered.
func (h *BookingPublicHandler) DeclineProposal(c *gin.Context) {
	b, err := h.booking.DeclineProposal(c.Request.Context(), c.Param("code"))
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to decline the new time", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "New time declined", b)
}

type runningLateRequest struct {
	Minutes int `json:"minutes" binding:"required"`
}

// ReportRunningLate lets the customer tell the shop they will be late.
func (h *BookingPublicHandler) ReportRunningLate(c *gin.Context) {
	var req runningLateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorResponse(c, http.StatusBadRequest, "Validation failed", err, nil)
		return
	}
	b, err := h.booking.ReportRunningLate(c.Request.Context(), c.Param("code"), req.Minutes)
	if err != nil {
		response.ErrorResponse(c, bookingErrStatus(err), "Failed to tell the shop", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "The shop has been told", b)
}
