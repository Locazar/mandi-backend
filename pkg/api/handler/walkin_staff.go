package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/service/shopfeatures"
	"github.com/rohit221990/mandi-backend/pkg/service/tablebooking"
	"github.com/rohit221990/mandi-backend/pkg/service/walkincheckin"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// WalkInStaffHandler serves the staff board: a private link that lets
// restaurant staff without the seller app see walk-in guests and today's
// bookings and seat them. The manager (the seller app) creates, changes and
// switches off the link. The whole thing is a paid feature (walkin_staff).
type WalkInStaffHandler struct {
	walkins *walkincheckin.Service
	tables  *tablebooking.Service
	admin   interfaces.BookingAdminUseCase
	// boards holds each restaurant's board for a few seconds, so every staff
	// phone on the same restaurant shares one database read.
	boards *shortCache
}

func NewWalkInStaffHandler(w *walkincheckin.Service, t *tablebooking.Service, admin interfaces.BookingAdminUseCase) *WalkInStaffHandler {
	return &WalkInStaffHandler{walkins: w, tables: t, admin: admin, boards: newShortCache(4 * time.Second)}
}

func (h *WalkInStaffHandler) featureOn(c *gin.Context, shop string) bool {
	if shopfeatures.Enabled(c.Request.Context(), shop, shopfeatures.WalkInStaff) {
		return true
	}
	wicErr(c, http.StatusForbidden, "FEATURE_DISABLED", "The staff board is not part of your plan. Contact Locazar to enable it.")
	return false
}

// ── Manager (seller app) ────────────────────────────────────────────────────

func (h *WalkInStaffHandler) sellerShop(c *gin.Context) (string, bool) {
	adminID := c.GetString("userId")
	if adminID == "" {
		wicErr(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Please sign in")
		return "", false
	}
	shop, err := h.admin.ShopIDForAdmin(c.Request.Context(), adminID)
	if err != nil || shop == "" {
		wicErr(c, http.StatusNotFound, "NOT_FOUND", "No shop found for this seller")
		return "", false
	}
	return shop, true
}

// Status: the current link (if any) and what staff have done lately.
func (h *WalkInStaffHandler) Status(c *gin.Context) {
	shop, ok := h.sellerShop(c)
	if !ok {
		return
	}
	enabled := shopfeatures.Enabled(c.Request.Context(), shop, shopfeatures.WalkInStaff)
	if !enabled {
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"enabled": false}})
		return
	}
	link, err := h.walkins.ActiveLink(c.Request.Context(), shop)
	if err != nil {
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Something went wrong. Please try again.")
		return
	}
	log, _ := h.walkins.RecentLog(c.Request.Context(), shop, 50)
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"enabled": true, "link": link, "log": log}})
}

// CreateLink makes (and replaces with) a new staff link. hours is how long it
// works; pin is optional.
func (h *WalkInStaffHandler) CreateLink(c *gin.Context) {
	shop, ok := h.sellerShop(c)
	if !ok || !h.featureOn(c, shop) {
		return
	}
	var in struct {
		Hours int    `json:"hours"`
		PIN   string `json:"pin"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		wicErr(c, http.StatusBadRequest, "INVALID_INPUT", "Invalid request")
		return
	}
	link, err := h.walkins.CreateLink(c.Request.Context(), shop, c.GetString("userId"),
		time.Duration(in.Hours)*time.Hour, in.PIN)
	switch {
	case err == nil:
		c.JSON(http.StatusCreated, gin.H{"data": link})
	case errors.Is(err, walkincheckin.ErrBadLink()):
		wicErr(c, http.StatusBadRequest, "INVALID_INPUT", "Choose how long the link works (1 hour to 90 days) and a PIN of 4 to 6 digits, or none.")
	default:
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Something went wrong. Please try again.")
	}
}

// RevokeLink switches the staff link off.
func (h *WalkInStaffHandler) RevokeLink(c *gin.Context) {
	shop, ok := h.sellerShop(c)
	if !ok {
		return
	}
	if err := h.walkins.RevokeLink(c.Request.Context(), shop); err != nil {
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Something went wrong. Please try again.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"revoked": true}})
}

// ── Staff (private link) ────────────────────────────────────────────────────

// auth resolves the link in the URL (and the PIN header) to a shop. Every
// staff request goes through it, and through the feature check.
func (h *WalkInStaffHandler) auth(c *gin.Context) (shop string, linkID int64, ok bool) {
	shop, linkID, err := h.walkins.Auth(c.Request.Context(), c.Param("token"), staffPin(c))
	switch {
	case err == nil:
		if !h.featureOn(c, shop) {
			return "", 0, false
		}
		return shop, linkID, true
	case errors.Is(err, walkincheckin.ErrLinkInvalid):
		wicErr(c, http.StatusNotFound, "LINK_INVALID", "This link is not valid. Ask your manager for a new one.")
	case errors.Is(err, walkincheckin.ErrLinkExpired):
		wicErr(c, http.StatusGone, "LINK_EXPIRED", "This link has expired. Ask your manager for a new one.")
	case errors.Is(err, walkincheckin.ErrPinRequired):
		wicErr(c, http.StatusUnauthorized, "PIN_REQUIRED", "Enter the PIN your manager gave you.")
	case errors.Is(err, walkincheckin.ErrPinWrong):
		wicErr(c, http.StatusUnauthorized, "PIN_WRONG", "That PIN is not right.")
	case errors.Is(err, walkincheckin.ErrLocked):
		wicErr(c, http.StatusTooManyRequests, "LOCKED", "Too many wrong PINs. Try again in a few minutes.")
	default:
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Something went wrong. Please try again.")
	}
	return "", 0, false
}

// staffPin reads the PIN from "Authorization: Pin 1234". A custom header would
// need the server's CORS list changed for every endpoint; Authorization is
// already allowed.
func staffPin(c *gin.Context) string {
	const p = "Pin "
	if h := c.GetHeader("Authorization"); strings.HasPrefix(h, p) {
		return strings.TrimSpace(h[len(p):])
	}
	return ""
}

// Board is everything staff see: guests waiting and today's table bookings.
func (h *WalkInStaffHandler) Board(c *gin.Context) {
	shop, _, ok := h.auth(c)
	if !ok {
		return
	}
	if v, hit := h.boards.get(shop); hit {
		c.JSON(http.StatusOK, gin.H{"data": v})
		return
	}
	ctx := c.Request.Context()
	name, _, _ := h.walkins.ShopName(ctx, shop)
	waiting, _, err := h.walkins.List(ctx, shop, "waiting")
	if err != nil {
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Something went wrong. Please try again.")
		return
	}
	bookings := []tablebooking.Booking{}
	if h.tables.Allowed(ctx, shop) {
		if list, err := h.tables.ListForDay(ctx, shop, h.tables.LocalDate(ctx, shop)); err == nil && list != nil {
			bookings = list
		}
	}
	link, _ := h.walkins.ActiveLink(ctx, shop)
	var expires any
	if link != nil {
		expires = link.ExpiresAt
	}
	data := gin.H{"shop_name": name, "walkins": waiting, "bookings": bookings, "expires_at": expires}
	h.boards.put(shop, data)
	c.JSON(http.StatusOK, gin.H{"data": data})
}

func staffName(raw string) (string, bool) {
	n := strings.Join(strings.Fields(raw), " ")
	return n, n != "" && len([]rune(n)) <= walkincheckin.MaxName
}

// Seat seats a waiting walk-in guest at a free table now. Only one staff
// member can: the next gets "already seated by <name>".
func (h *WalkInStaffHandler) Seat(c *gin.Context) {
	shop, _, ok := h.auth(c)
	if !ok {
		return
	}
	var in struct {
		StaffName string `json:"staff_name"`
		Party     int    `json:"party_size"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		wicErr(c, http.StatusBadRequest, "INVALID_INPUT", "Invalid request")
		return
	}
	staff, okName := staffName(in.StaffName)
	id, errID := strconv.ParseInt(c.Param("id"), 10, 64)
	if !okName || errID != nil {
		wicErr(c, http.StatusBadRequest, "INVALID_INPUT", "Enter your name first")
		return
	}
	ctx := c.Request.Context()
	if !h.tables.Allowed(ctx, shop) {
		wicErr(c, http.StatusNotFound, tablebooking.CodeNotAvailable, "Table booking is not available at this restaurant")
		return
	}
	guest, err := h.walkins.Claim(ctx, shop, id, staff)
	switch {
	case errors.Is(err, walkincheckin.ErrNotFound):
		wicErr(c, http.StatusNotFound, "NOT_FOUND", "Guest not found")
		return
	case errors.Is(err, walkincheckin.ErrHandled):
		by := guest.ServedBy
		if by == "" {
			by = "someone"
		}
		wicErr(c, http.StatusConflict, "ALREADY_HANDLED", "Already handled by "+by)
		return
	case err != nil:
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Something went wrong. Please try again.")
		return
	}
	party := in.Party
	if party == 0 && guest.PartySize != nil {
		party = *guest.PartySize
	}
	if party < 1 || party > walkincheckin.MaxParty {
		h.walkins.Release(ctx, shop, id)
		wicErr(c, http.StatusBadRequest, "INVALID_INPUT", "Enter how many guests")
		return
	}
	slot, err := h.tables.WalkInSlot(ctx, shop, party)
	if err != nil {
		h.walkins.Release(ctx, shop, id)
		tbFail(c, err)
		return
	}
	name := guest.Name
	if name == "" {
		name = "Walk-in"
	}
	b, _, err := h.tables.Create(ctx, tablebooking.CreateInput{
		ShopID: shop, CustomerName: name, CustomerPhone: guest.Phone, SlotID: slot,
		PartySize: party, Source: tablebooking.SourceWalkIn, ActorID: "staff:" + staff,
	})
	if err != nil {
		h.walkins.Release(ctx, shop, id)
		tbFail(c, err)
		return
	}
	h.walkins.SetSeated(ctx, shop, id, b.ID, party)
	// Walk-ins start as "arrived"; this guest is being seated right now.
	if seated, terr := h.tables.Transition(ctx, b.ID, tablebooking.StatusSeated, tablebooking.ActorSeller, "staff:"+staff, "", "", shop); terr == nil && seated != nil {
		b = seated
	}
	h.boards.drop(shop)
	h.walkins.Log(ctx, shop, staff, "seat", strconv.FormatInt(id, 10))
	c.JSON(http.StatusOK, gin.H{"data": b})
}

// staffActions are the only booking changes staff can make; cancelling,
// declining and no-shows stay with the manager.
var staffActions = map[string]string{
	"arrived": tablebooking.StatusArrived, "seated": tablebooking.StatusSeated, "completed": tablebooking.StatusCompleted,
}

// BookingAction marks one of today's bookings arrived, seated or completed.
func (h *WalkInStaffHandler) BookingAction(c *gin.Context) {
	shop, _, ok := h.auth(c)
	if !ok {
		return
	}
	to, known := staffActions[c.Param("action")]
	var in struct {
		StaffName string `json:"staff_name"`
	}
	_ = c.ShouldBindJSON(&in)
	staff, okName := staffName(in.StaffName)
	id, errID := strconv.ParseInt(c.Param("id"), 10, 64)
	if !known || !okName || errID != nil {
		wicErr(c, http.StatusBadRequest, "INVALID_INPUT", "Enter your name first")
		return
	}
	ctx := c.Request.Context()
	if !h.tables.Allowed(ctx, shop) {
		wicErr(c, http.StatusNotFound, tablebooking.CodeNotAvailable, "Table booking is not available at this restaurant")
		return
	}
	b, err := h.tables.Transition(ctx, id, to, tablebooking.ActorSeller, "staff:"+staff, "", "", shop)
	if err != nil {
		tbFail(c, err)
		return
	}
	h.boards.drop(shop)
	h.walkins.Log(ctx, shop, staff, c.Param("action"), strconv.FormatInt(id, 10))
	c.JSON(http.StatusOK, gin.H{"data": b})
}
