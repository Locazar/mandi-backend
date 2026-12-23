package handler

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingqr"
	"github.com/rohit221990/mandi-backend/pkg/service/shoplink"
	qrcode "github.com/skip2/go-qrcode"
)

// bookingQRShortURL builds the branded short link with the same precedence as
// QRCodeHandler.redirectBase: override, else the compiled-in default.
func bookingQRShortURL(override, code string) string {
	base := strings.TrimRight(strings.TrimSpace(override), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(defaultQRRedirectBase), "/")
	}
	if base == "" {
		base = "https://locazar.com/r"
	}
	return base + "/" + code
}

// shopQRLinkBase is where the shop QR points. The released customer apps read
// the shop from a scanned link only when it is a bare shop id or ends in
// /shop/<shopId>; they do not resolve /r/<code> short links. So the shop QR
// encodes this plain link (the website redirects an id to the shop's own page,
// which is also what a phone camera follows). The shop id is not a secret: it is
// already in every shared shop link. Walk-in and booking QRs keep the branded
// short link, because they are opened by a phone camera, not the in-app scanner.
const shopQRLinkBase = "https://locazar.in/shop"

// qrLink is the link a seller's QR encodes for kind.
func qrLink(kind, shopID, redirectOverride, code string) string {
	if kind == bookingqr.KindShop && strings.TrimSpace(shopID) != "" {
		return shopQRLinkBase + "/" + url.PathEscape(strings.TrimSpace(shopID))
	}
	return bookingQRShortURL(redirectOverride, code)
}

// WithBookingQR wires the appointment-QR store and the branded short-link
// origin (QR_REDIRECT_BASE_URL; blank = compiled-in default).
func (h *BookingSellerHandler) WithBookingQR(s *bookingqr.Store, redirectBase string) *BookingSellerHandler {
	h.qr = s
	h.qrRedirectBase = redirectBase
	return h
}

// WithBookingQR wires the public code -> shop lookup.
func (h *BookingPublicHandler) WithBookingQR(s *bookingqr.Store) *BookingPublicHandler {
	h.qr = s
	return h
}

// GetBookingQR returns (creating on first use) the seller's appointment QR.
func (h *BookingSellerHandler) GetBookingQR(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	if h.qr == nil {
		response.ErrorResponse(c, http.StatusServiceUnavailable, "Appointment QR is not available", nil, nil)
		return
	}
	qr, err := h.qr.GetOrCreate(c.Request.Context(), shopID)
	if err != nil {
		if errors.Is(err, shoplink.ErrNoShop) {
			response.ErrorResponse(c, http.StatusNotFound, "No shop found for this seller", err, nil)
			return
		}
		response.ErrorResponse(c, http.StatusInternalServerError, "Could not prepare the appointment QR", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "appointment qr", gin.H{
		"code":      qr.Code,
		"short_url": bookingQRShortURL(h.qrRedirectBase, qr.Code),
		"shop_id":   qr.ShopID,
		"shop_name": qr.ShopName,
	})
}

// GetShopQR returns (creating on first use) one of the seller's mapped QR
// codes. ?kind= is booking, shop or walkin (default shop). Not tied to
// appointments: any shop can have a shop QR.
func (h *BookingSellerHandler) GetShopQR(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	kind := strings.TrimSpace(c.DefaultQuery("kind", bookingqr.KindShop))
	if !bookingqr.ValidKind(kind) {
		response.ErrorResponse(c, http.StatusBadRequest, "Unknown QR kind", nil, nil)
		return
	}
	if h.qr == nil {
		response.ErrorResponse(c, http.StatusServiceUnavailable, "QR is not available", nil, nil)
		return
	}
	qr, err := h.qr.GetOrCreateKind(c.Request.Context(), shopID, kind)
	if err != nil {
		if errors.Is(err, shoplink.ErrNoShop) {
			response.ErrorResponse(c, http.StatusNotFound, "No shop found for this seller", err, nil)
			return
		}
		response.ErrorResponse(c, http.StatusInternalServerError, "Could not prepare the QR", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "shop qr", gin.H{
		"code":      qr.Code,
		"short_url": qrLink(kind, shopID, h.qrRedirectBase, qr.Code),
		"shop_id":   qr.ShopID,
		"shop_name": qr.ShopName,
		"kind":      kind,
	})
}

// ResolveBookingQR maps a scanned short code to its shop (public, no auth).
func (h *BookingPublicHandler) ResolveBookingQR(c *gin.Context) {
	if h.qr == nil {
		response.ErrorResponse(c, http.StatusServiceUnavailable, "Appointment QR is not available", nil, nil)
		return
	}
	res, err := h.qr.Lookup(c.Request.Context(), c.Param("code"))
	if err != nil {
		if errors.Is(err, bookingqr.ErrNotFound) {
			response.ErrorResponse(c, http.StatusNotFound, "QR code not found", err, nil)
			return
		}
		response.ErrorResponse(c, http.StatusInternalServerError, "Could not look up the QR code", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "appointment qr", res)
}

// GetShopQRImage renders the seller's mapped QR as a PNG (?kind=shop|walkin|
// booking, ?size=128..1024, default 512). It encodes the same link GetShopQR
// returns (see qrLink). Same auth and code as GetShopQR.
func (h *BookingSellerHandler) GetShopQRImage(c *gin.Context) {
	shopID, ok := h.shopID(c)
	if !ok {
		return
	}
	kind := strings.TrimSpace(c.DefaultQuery("kind", bookingqr.KindShop))
	if !bookingqr.ValidKind(kind) {
		response.ErrorResponse(c, http.StatusBadRequest, "Unknown QR kind", nil, nil)
		return
	}
	if h.qr == nil {
		response.ErrorResponse(c, http.StatusServiceUnavailable, "QR is not available", nil, nil)
		return
	}
	size := 512
	if q := c.Query("size"); q != "" {
		if n, err := strconv.Atoi(q); err == nil {
			size = n
		}
	}
	if size < 128 {
		size = 128
	}
	if size > 1024 {
		size = 1024
	}
	qr, err := h.qr.GetOrCreateKind(c.Request.Context(), shopID, kind)
	if err != nil {
		if errors.Is(err, shoplink.ErrNoShop) {
			response.ErrorResponse(c, http.StatusNotFound, "No shop found for this seller", err, nil)
			return
		}
		response.ErrorResponse(c, http.StatusInternalServerError, "Could not prepare the QR", err, nil)
		return
	}
	png, err := qrcode.Encode(qrLink(kind, shopID, h.qrRedirectBase, qr.Code), qrcode.Medium, size)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Could not draw the QR", err, nil)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "image/png", png)
}
