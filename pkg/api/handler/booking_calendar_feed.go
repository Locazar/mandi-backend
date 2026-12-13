package handler

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/domain"
)

// calendarFeedToken derives a stable, unguessable token for a shop's public
// iCalendar feed from the app's existing admin-auth secret — no new secret to
// provision, and it's revocable (for every shop at once) by rotating that key.
// Not a bearer credential: it only ever grants read access to one shop's
// SLOT-mode booking schedule, nothing else.
func calendarFeedToken(secret, shopID string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(shopID))
	return hex.EncodeToString(mac.Sum(nil))[:32]
}

func validCalendarFeedToken(secret, shopID, token string) bool {
	want := calendarFeedToken(secret, shopID)
	return hmac.Equal([]byte(want), []byte(token))
}

// icsCalendarFeedEnd is how far ahead the feed looks — far enough that a
// calendar app's next periodic refresh still has the shop's upcoming
// schedule, without the file growing unbounded.
const (
	icsFeedPastWindow   = -14 * 24 * time.Hour
	icsFeedFutureWindow = 90 * 24 * time.Hour
)

// bookingsToICS renders a shop's SLOT-mode bookings as an RFC 5545 calendar.
// TOKEN (queue) bookings have no fixed start/end and are skipped — they don't
// correspond to a calendar event. Cancelled/declined/no-show bookings are
// skipped too, so the feed reflects the real schedule, not every attempt.
func bookingsToICS(shopName string, bookings []domain.Booking) string {
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\r\n")
	b.WriteString("VERSION:2.0\r\n")
	b.WriteString("PRODID:-//Locazar//Booking//EN\r\n")
	b.WriteString("CALSCALE:GREGORIAN\r\n")
	b.WriteString("X-WR-CALNAME:" + icsEscape(shopName+" — Appointments") + "\r\n")
	b.WriteString("REFRESH-INTERVAL;VALUE=DURATION:PT1H\r\n")
	b.WriteString("X-PUBLISHED-TTL:PT1H\r\n")

	for _, bk := range bookings {
		if bk.StartAt == nil || bk.EndAt == nil {
			continue // TOKEN/queue booking — no fixed time to place on a calendar
		}
		switch bk.Status {
		case domain.BookingCancelledByCustomer, domain.BookingCancelledBySeller,
			domain.BookingDeclined, domain.BookingNoShow, domain.BookingAutoReleased:
			continue
		}
		name := bk.CustomerName
		if name == "" {
			name = "Guest"
		}
		summary := fmt.Sprintf("%s (%s)", name, statusLabel(bk.Status))
		b.WriteString("BEGIN:VEVENT\r\n")
		b.WriteString("UID:" + bk.ID + "@locazar.com\r\n")
		b.WriteString("DTSTAMP:" + icsTime(time.Now()) + "\r\n")
		b.WriteString("DTSTART:" + icsTime(*bk.StartAt) + "\r\n")
		b.WriteString("DTEND:" + icsTime(*bk.EndAt) + "\r\n")
		b.WriteString("SUMMARY:" + icsEscape(summary) + "\r\n")
		if bk.Note != "" {
			b.WriteString("DESCRIPTION:" + icsEscape(bk.Note) + "\r\n")
		}
		if bk.Address != "" {
			b.WriteString("LOCATION:" + icsEscape(bk.Address) + "\r\n")
		}
		b.WriteString("STATUS:" + icsStatus(bk.Status) + "\r\n")
		b.WriteString("END:VEVENT\r\n")
	}
	b.WriteString("END:VCALENDAR\r\n")
	return b.String()
}

func icsTime(t time.Time) string {
	return t.UTC().Format("20060102T150405Z")
}

func icsEscape(s string) string {
	r := strings.NewReplacer("\\", "\\\\", ";", "\\;", ",", "\\,", "\n", "\\n")
	return r.Replace(s)
}

func icsStatus(s domain.BookingStatus) string {
	if s == domain.BookingCompleted {
		return "CONFIRMED"
	}
	return "TENTATIVE"
}

func statusLabel(s domain.BookingStatus) string {
	switch s {
	case domain.BookingRequested:
		return "Requested"
	case domain.BookingConfirmed:
		return "Confirmed"
	case domain.BookingCheckedIn:
		return "Checked in"
	case domain.BookingInService:
		return "In service"
	case domain.BookingCompleted:
		return "Completed"
	default:
		return string(s)
	}
}

// GetCalendarFeed serves a shop's public, token-gated .ics subscription feed
// (spec: "share the calendar with anyone" — any calendar app can subscribe by
// URL; no Google/Apple sign-in and no Locazar auth is involved). A wrong or
// missing token 404s rather than revealing whether the shop exists.
func (h *BookingPublicHandler) GetCalendarFeed(c *gin.Context) {
	shopID := c.Param("shop_id")
	token := c.Query("token")
	if shopID == "" || token == "" || !validCalendarFeedToken(h.icsSecret, shopID, token) {
		c.Status(http.StatusNotFound)
		return
	}
	now := time.Now().UTC()
	bookings, err := h.admin.ListShopBookings(c.Request.Context(), shopID, now.Add(icsFeedPastWindow), now.Add(icsFeedFutureWindow))
	if err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	c.Header("Content-Type", "text/calendar; charset=utf-8")
	c.Header("Content-Disposition", `inline; filename="appointments.ics"`)
	c.String(http.StatusOK, bookingsToICS("Locazar — Appointments", bookings))
}
