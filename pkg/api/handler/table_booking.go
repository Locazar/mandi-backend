package handler

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/service/tablebooking"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// TableBookingHandler serves restaurant table booking: the customer booking
// flow, the seller's Today screen and setup, and the admin switch. Errors use
// one format: {"error":{"code","message","details"}}.
type TableBookingHandler struct {
	svc   *tablebooking.Service
	admin interfaces.BookingAdminUseCase
}

// NewTableBookingHandler builds the handler; admin resolves a seller's shop.
func NewTableBookingHandler(svc *tablebooking.Service, admin interfaces.BookingAdminUseCase) *TableBookingHandler {
	return &TableBookingHandler{svc: svc, admin: admin}
}

func tbFail(c *gin.Context, err error) {
	var te *tablebooking.Error
	if !errors.As(err, &te) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"code": "INTERNAL", "message": "Something went wrong. Please try again."}})
		return
	}
	status := http.StatusBadRequest
	switch te.Code {
	case tablebooking.CodeSlotFull, tablebooking.CodeInvalidTransition, tablebooking.CodeConflict, tablebooking.CodeCapacityBelowBooks, tablebooking.CodeAlreadyBooked:
		status = http.StatusConflict
	case tablebooking.CodeFeatureDisabled:
		status = http.StatusForbidden
	case tablebooking.CodeNotFound:
		status = http.StatusNotFound
	case tablebooking.CodeForbidden:
		status = http.StatusForbidden
	}
	body := gin.H{"code": te.Code, "message": te.Message}
	if te.Details != nil {
		body["details"] = te.Details
	}
	c.JSON(status, gin.H{"error": body})
}

func tbBad(c *gin.Context, code, msg string) {
	c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"code": code, "message": msg}})
}

func tbOK(c *gin.Context, data any) { c.JSON(http.StatusOK, gin.H{"data": data}) }

func partyParam(c *gin.Context) (int, bool) {
	p, err := strconv.Atoi(c.DefaultQuery("party", "2"))
	if err != nil {
		tbBad(c, tablebooking.CodeInvalidInput, "party must be a number")
		return 0, false
	}
	return p, true
}

// ── Customer ────────────────────────────────────────────────────────────────

// Config tells the app whether a restaurant takes table bookings and how.
func (h *TableBookingHandler) Config(c *gin.Context) {
	shop := c.Param("shop_id")
	if !h.svc.Allowed(c.Request.Context(), shop) {
		tbOK(c, gin.H{"enabled": false})
		return
	}
	st, err := h.svc.GetSettings(c.Request.Context(), shop)
	if err != nil {
		tbFail(c, err)
		return
	}
	if !st.Accepting() { // paused by the restaurant: same as "not available"
		tbOK(c, gin.H{"enabled": false})
		return
	}
	tbOK(c, gin.H{
		"enabled": true, "booking_mode": st.BookingMode, "timezone": st.Timezone,
		"min_party": tablebooking.MinParty, "max_party": tablebooking.MaxParty,
		"advance_days": tablebooking.MaxAdvanceDays, "min_notice_minutes": tablebooking.MinNoticeMinutes,
		"free_cancel_minutes": tablebooking.FreeCancelMinutes,
		"reviews_enabled":     h.svc.ReviewsEnabled(c.Request.Context(), shop),
	})
}

func (h *TableBookingHandler) requireShop(c *gin.Context) (string, bool) {
	shop := c.Param("shop_id")
	if !h.svc.Allowed(c.Request.Context(), shop) {
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"code": tablebooking.CodeNotAvailable, "message": "Table booking is not available at this restaurant"}})
		return "", false
	}
	if !h.svc.Accepting(c.Request.Context(), shop) {
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"code": tablebooking.CodeNotAvailable, "message": "This restaurant is not taking bookings right now"}})
		return "", false
	}
	return shop, true
}

// Availability lists the slots on a date that fit the party.
func (h *TableBookingHandler) Availability(c *gin.Context) {
	shop, ok := h.requireShop(c)
	if !ok {
		return
	}
	party, ok := partyParam(c)
	if !ok {
		return
	}
	var slots []tablebooking.Slot
	var err error
	if c.Query("all") == "1" {
		slots, err = h.svc.DayTimes(c.Request.Context(), shop, c.Query("date"), party)
	} else {
		slots, err = h.svc.Availability(c.Request.Context(), shop, c.Query("date"), party)
	}
	if err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, gin.H{"date": c.Query("date"), "party": party, "slots": slots})
}

// OpenDates lists the dates in the next 30 days that have room for the party.
func (h *TableBookingHandler) OpenDates(c *gin.Context) {
	shop, ok := h.requireShop(c)
	if !ok {
		return
	}
	party, ok := partyParam(c)
	if !ok {
		return
	}
	var dates []string
	var err error
	if c.Query("all") == "1" {
		dates, err = h.svc.DayList(c.Request.Context(), shop)
	} else {
		dates, err = h.svc.OpenDates(c.Request.Context(), shop, party)
	}
	if err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, gin.H{"dates": dates})
}

type createBookingBody struct {
	ShopID         string `json:"shop_id"`
	SlotID         int64  `json:"slot_id"`
	PartySize      int    `json:"party_size"`
	Name           string `json:"name"`
	Phone          string `json:"phone"`
	SpecialRequest string `json:"special_request"`
	Occasion       string `json:"occasion"`
	IdempotencyKey string `json:"idempotency_key"`
}

// Create books a table. The idempotency key comes from the Idempotency-Key
// header or the body; a repeat returns the original booking.
func (h *TableBookingHandler) Create(c *gin.Context) {
	var in createBookingBody
	if err := c.ShouldBindJSON(&in); err != nil {
		tbBad(c, tablebooking.CodeInvalidInput, "Invalid request")
		return
	}
	if !h.svc.Allowed(c.Request.Context(), in.ShopID) {
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"code": tablebooking.CodeNotAvailable, "message": "Table booking is not available at this restaurant"}})
		return
	}
	name, phone, err := cleanContact(in.Name, in.Phone)
	if err != nil {
		tbBad(c, tablebooking.CodeInvalidInput, err.Error())
		return
	}
	special := strings.TrimSpace(in.SpecialRequest)
	if len(special) > 500 {
		tbBad(c, tablebooking.CodeInvalidInput, "Special request is too long (500 characters at most)")
		return
	}
	occasion := strings.TrimSpace(in.Occasion)
	if len(occasion) > 40 {
		tbBad(c, tablebooking.CodeInvalidInput, "Occasion is too long")
		return
	}
	key := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if key == "" {
		key = strings.TrimSpace(in.IdempotencyKey)
	}
	cust := c.GetString("userId")
	b, replay, err := h.svc.Create(c.Request.Context(), tablebooking.CreateInput{
		ShopID: in.ShopID, CustomerID: cust, CustomerName: name, CustomerPhone: phone,
		SlotID: in.SlotID, PartySize: in.PartySize, SpecialRequest: special, Occasion: occasion,
		Source: tablebooking.SourceApp, IdempotencyKey: key, ActorID: cust,
	})
	if err != nil {
		tbFail(c, err)
		return
	}
	status := http.StatusCreated
	if replay {
		status = http.StatusOK
	}
	c.JSON(status, gin.H{"data": b})
}

// MyBookings lists the signed-in customer's bookings.
func (h *TableBookingHandler) MyBookings(c *gin.Context) {
	list, err := h.svc.MyBookings(c.Request.Context(), c.GetString("userId"), c.DefaultQuery("status", "upcoming"))
	if err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, gin.H{"bookings": list})
}

func bookingID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"code": tablebooking.CodeNotFound, "message": "Booking not found"}})
		return 0, false
	}
	return id, true
}

// Modify changes the party size and/or slot of the customer's booking.
func (h *TableBookingHandler) Modify(c *gin.Context) {
	id, ok := bookingID(c)
	if !ok {
		return
	}
	var in struct {
		SlotID    int64 `json:"slot_id"`
		PartySize int   `json:"party_size"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		tbBad(c, tablebooking.CodeInvalidInput, "Invalid request")
		return
	}
	b, err := h.svc.Modify(c.Request.Context(), id, c.GetString("userId"), in.SlotID, in.PartySize)
	if err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, b)
}

// Cancel cancels the customer's booking (free up to an hour before).
func (h *TableBookingHandler) Cancel(c *gin.Context) {
	id, ok := bookingID(c)
	if !ok {
		return
	}
	cust := c.GetString("userId")
	b, err := h.svc.Transition(c.Request.Context(), id, tablebooking.StatusCancelledCustomer,
		tablebooking.ActorCustomer, cust, "", cust, "")
	if err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, b)
}

// ── Seller ──────────────────────────────────────────────────────────────────

func (h *TableBookingHandler) sellerShop(c *gin.Context) (string, bool) {
	adminID := c.GetString("userId")
	if adminID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"code": "UNAUTHENTICATED", "message": "Please sign in"}})
		return "", false
	}
	shop, err := h.admin.ShopIDForAdmin(c.Request.Context(), adminID)
	if err != nil || shop == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"code": tablebooking.CodeNotFound, "message": "No shop found for this seller"}})
		return "", false
	}
	return shop, true
}

// sellerAllowed is sellerShop plus the admin's switch.
func (h *TableBookingHandler) sellerAllowed(c *gin.Context) (string, bool) {
	shop, ok := h.sellerShop(c)
	if !ok {
		return "", false
	}
	if !h.svc.Allowed(c.Request.Context(), shop) {
		c.JSON(http.StatusForbidden, gin.H{"error": gin.H{"code": tablebooking.CodeForbidden, "message": "Table booking is not enabled for your shop"}})
		return "", false
	}
	return shop, true
}

func (h *TableBookingHandler) SellerAccess(c *gin.Context) {
	shop, ok := h.sellerShop(c)
	if !ok {
		return
	}
	tbOK(c, gin.H{"allowed": h.svc.Allowed(c.Request.Context(), shop)})
}

func (h *TableBookingHandler) SellerGetSettings(c *gin.Context) {
	shop, ok := h.sellerAllowed(c)
	if !ok {
		return
	}
	st, err := h.svc.GetSettings(c.Request.Context(), shop)
	if err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, st)
}

func (h *TableBookingHandler) SellerPutSettings(c *gin.Context) {
	shop, ok := h.sellerAllowed(c)
	if !ok {
		return
	}
	var in tablebooking.Settings
	if err := c.ShouldBindJSON(&in); err != nil {
		tbBad(c, tablebooking.CodeInvalidInput, "Invalid request")
		return
	}
	in.ShopID = shop
	if err := h.svc.PutSettings(c.Request.Context(), in, c.GetString("userId")); err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, in)
}

func (h *TableBookingHandler) SellerGetTemplates(c *gin.Context) {
	shop, ok := h.sellerAllowed(c)
	if !ok {
		return
	}
	t, err := h.svc.ListTemplates(c.Request.Context(), shop)
	if err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, gin.H{"templates": t})
}

func (h *TableBookingHandler) SellerPutTemplates(c *gin.Context) {
	shop, ok := h.sellerAllowed(c)
	if !ok {
		return
	}
	var in struct {
		Templates []tablebooking.Template `json:"templates"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		tbBad(c, tablebooking.CodeInvalidInput, "Invalid request")
		return
	}
	if err := h.svc.PutTemplates(c.Request.Context(), shop, in.Templates, c.GetString("userId")); err != nil {
		tbFail(c, err)
		return
	}
	t, _ := h.svc.ListTemplates(c.Request.Context(), shop)
	// Guests already booked outside the new hours keep their table; say how many.
	outside, _ := h.svc.BookingsOutsideWindows(c.Request.Context(), shop)
	tbOK(c, gin.H{"templates": t, "bookings_outside_windows": outside})
}

// SellerSlots lists every slot on a date (all statuses).
func (h *TableBookingHandler) SellerSlots(c *gin.Context) {
	shop, ok := h.sellerAllowed(c)
	if !ok {
		return
	}
	s, err := h.svc.SlotsForDay(c.Request.Context(), shop, c.Query("date"))
	if err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, gin.H{"slots": s})
}

// SellerBookings is the Today screen.
func (h *TableBookingHandler) SellerBookings(c *gin.Context) {
	shop, ok := h.sellerAllowed(c)
	if !ok {
		return
	}
	date := c.Query("date")
	if date == "" {
		date = time.Now().Format("2006-01-02")
	}
	list, err := h.svc.ListForDay(c.Request.Context(), shop, date)
	if err != nil {
		tbFail(c, err)
		return
	}
	penalty, _ := h.svc.SellerCancelPenalty(c.Request.Context(), shop)
	var billed int64
	for _, b := range list {
		if b.BillAmountMinor != nil {
			billed += *b.BillAmountMinor
		}
	}
	tbOK(c, gin.H{"date": date, "bookings": list, "cancellation_penalty": penalty, "billed_minor": billed})
}

var sellerActions = map[string]string{
	"accept": tablebooking.StatusConfirmed, "decline": tablebooking.StatusDeclined,
	"arrived": tablebooking.StatusArrived, "seated": tablebooking.StatusSeated,
	"completed": tablebooking.StatusCompleted, "no_show": tablebooking.StatusNoShow,
	"cancel": tablebooking.StatusCancelledSeller,
}

// SellerAction applies accept / decline / arrived / seated / completed /
// no_show / cancel to a booking of the seller's own restaurant.
func (h *TableBookingHandler) SellerAction(c *gin.Context) {
	shop, ok := h.sellerAllowed(c)
	if !ok {
		return
	}
	id, ok := bookingID(c)
	if !ok {
		return
	}
	if c.Param("action") == "bill" {
		var bill struct {
			Amount float64 `json:"amount"` // rupees, e.g. 1250.50
		}
		if err := c.ShouldBindJSON(&bill); err != nil {
			tbBad(c, tablebooking.CodeInvalidInput, "Enter the bill amount")
			return
		}
		minor := int64(math.Round(bill.Amount * 100))
		b, err := h.svc.SetBill(c.Request.Context(), id, shop, minor, c.GetString("userId"))
		if err != nil {
			tbFail(c, err)
			return
		}
		tbOK(c, b)
		return
	}
	to, known := sellerActions[c.Param("action")]
	if !known {
		tbBad(c, tablebooking.CodeInvalidInput, "Unknown action")
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	_ = c.ShouldBindJSON(&in)
	b, err := h.svc.Transition(c.Request.Context(), id, to, tablebooking.ActorSeller,
		c.GetString("userId"), strings.TrimSpace(in.Reason), "", shop)
	if err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, b)
}

// SellerWalkIn seats a guest who just walked in, taking covers from a slot.
func (h *TableBookingHandler) SellerWalkIn(c *gin.Context) {
	shop, ok := h.sellerAllowed(c)
	if !ok {
		return
	}
	var in struct {
		SlotID    int64  `json:"slot_id"`
		PartySize int    `json:"party_size"`
		Name      string `json:"name"`
		Phone     string `json:"phone"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		tbBad(c, tablebooking.CodeInvalidInput, "Invalid request")
		return
	}
	name := strings.Join(strings.Fields(in.Name), " ")
	if name == "" {
		name = "Walk-in"
	}
	phone := ""
	if strings.TrimSpace(in.Phone) != "" {
		p, ok := normalizeIndianMobile(in.Phone)
		if !ok {
			tbBad(c, tablebooking.CodeInvalidInput, errPhoneInvalid.Error())
			return
		}
		phone = p
	}
	b, _, err := h.svc.Create(c.Request.Context(), tablebooking.CreateInput{
		ShopID: shop, CustomerName: name, CustomerPhone: phone, SlotID: in.SlotID,
		PartySize: in.PartySize, Source: tablebooking.SourceWalkIn, ActorID: c.GetString("userId"),
	})
	if err != nil {
		tbFail(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"data": b})
}

// SellerOverride pauses/resumes a slot, blocks/unblocks a date or changes a
// slot's capacity.
func (h *TableBookingHandler) SellerOverride(c *gin.Context) {
	shop, ok := h.sellerAllowed(c)
	if !ok {
		return
	}
	var in tablebooking.Override
	if err := c.ShouldBindJSON(&in); err != nil {
		tbBad(c, tablebooking.CodeInvalidInput, "Invalid request")
		return
	}
	if err := h.svc.ApplyOverride(c.Request.Context(), shop, in, c.GetString("userId")); err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, gin.H{"ok": true})
}

// SellerReport summarises bookings by day.
func (h *TableBookingHandler) SellerReport(c *gin.Context) {
	shop, ok := h.sellerAllowed(c)
	if !ok {
		return
	}
	to := c.DefaultQuery("to", time.Now().Format("2006-01-02"))
	from := c.DefaultQuery("from", time.Now().AddDate(0, 0, -29).Format("2006-01-02"))
	rows, err := h.svc.Report(c.Request.Context(), shop, from, to)
	if err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, gin.H{"from": from, "to": to, "days": rows})
}

// ── Admin ───────────────────────────────────────────────────────────────────

func (h *TableBookingHandler) AdminListShops(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	rows, err := h.svc.ListAccess(c.Request.Context(), c.Query("q"), c.Query("status") == "allowed", limit, offset)
	if err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, gin.H{"shops": rows})
}

func (h *TableBookingHandler) AdminSetAccess(c *gin.Context) {
	var in struct {
		Allowed bool `json:"allowed"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		tbBad(c, tablebooking.CodeInvalidInput, "Invalid request")
		return
	}
	if err := h.svc.SetAllowed(c.Request.Context(), c.Param("shop_id"), in.Allowed, c.GetString("userId")); err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, gin.H{"shop_id": c.Param("shop_id"), "allowed": in.Allowed})
}

// ── Reviews ─────────────────────────────────────────────────────────────────

// CreateReview records the signed-in customer's review of a completed booking.
func (h *TableBookingHandler) CreateReview(c *gin.Context) {
	id, ok := bookingID(c)
	if !ok {
		return
	}
	var in struct {
		Rating  int    `json:"rating"`
		Comment string `json:"comment"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		tbBad(c, tablebooking.CodeInvalidInput, "Invalid request")
		return
	}
	r, err := h.svc.CreateReview(c.Request.Context(), id, c.GetString("userId"), in.Rating, in.Comment)
	if err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, r)
}

func reviewPaging(c *gin.Context) (int, int) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	return limit, offset
}

// ShopReviews is public: the rating summary and the reviews of a restaurant.
func (h *TableBookingHandler) ShopReviews(c *gin.Context) {
	limit, offset := reviewPaging(c)
	sum, list, err := h.svc.ShopReviews(c.Request.Context(), c.Param("shop_id"), limit, offset)
	if err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, gin.H{"enabled": h.svc.ReviewsEnabled(c.Request.Context(), c.Param("shop_id")), "summary": sum, "reviews": list})
}

// SellerReviews lists the reviews of the seller's own restaurant.
func (h *TableBookingHandler) SellerReviews(c *gin.Context) {
	shop, ok := h.sellerAllowed(c)
	if !ok {
		return
	}
	if !h.svc.ReviewsEnabled(c.Request.Context(), shop) {
		tbFail(c, &tablebooking.Error{Code: tablebooking.CodeFeatureDisabled,
			Message: "Guest reviews is not part of your plan. Contact Locazar to enable it."})
		return
	}
	limit, offset := reviewPaging(c)
	sum, list, err := h.svc.ShopReviews(c.Request.Context(), shop, limit, offset)
	if err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, gin.H{"summary": sum, "reviews": list})
}

// SellerReplyReview sets the restaurant's reply to one of its reviews.
func (h *TableBookingHandler) SellerReplyReview(c *gin.Context) {
	shop, ok := h.sellerAllowed(c)
	if !ok {
		return
	}
	id, ok := bookingID(c)
	if !ok {
		return
	}
	var in struct {
		Reply string `json:"reply"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		tbBad(c, tablebooking.CodeInvalidInput, "Invalid request")
		return
	}
	r, err := h.svc.ReplyToReview(c.Request.Context(), id, shop, in.Reply)
	if err != nil {
		tbFail(c, err)
		return
	}
	tbOK(c, r)
}

// SellerFeatures says which sellable features the seller's shop has, so the
// app can show only those. The server enforces them regardless.
func (h *TableBookingHandler) SellerFeatures(c *gin.Context) {
	shop, ok := h.sellerShop(c)
	if !ok {
		return
	}
	tbOK(c, gin.H{"features": h.svc.Features(c.Request.Context(), shop)})
}
