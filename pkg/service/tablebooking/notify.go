package tablebooking

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"
)

// Notifier delivers a push to one owner ("user" for a customer, "seller" for a
// shop). delivered is false, with no error, when the owner has no reachable
// device; that is not retried.
type Notifier interface {
	Push(ctx context.Context, ownerID, ownerType, eventType, title, body string, data map[string]string) (delivered bool, err error)
}

const (
	maxOutboxAttempts = 5
	outboxBatch       = 50
	// A reminder goes out when the table is within this long, but only for
	// bookings made at least reminderMinLead ahead (otherwise it would arrive
	// right after the confirmation).
	reminderWindow  = 2 * time.Hour
	reminderMinLead = 3 * time.Hour
	summaryHour     = 9
)

// Same values the appointment pushes carry, so the seller app handles a table
// booking exactly like an appointment: the loud booking channel, the booking
// sound, and the unseen-count badge.
const (
	sellerBookingChannelID = "booking_channel_v2" // keep in sync with seller-app kBookingChannelId
	defaultAlertSound      = "booking_alert"
)

var (
	defaultNotifierMu sync.RWMutex
	defaultNotifier   Notifier
)

// SetDefaultNotifier gives every Service in the process a way to push. The
// handler's service and the background sweeps are built separately, so the
// notifier is set once, here, at start-up.
func SetDefaultNotifier(n Notifier) {
	defaultNotifierMu.Lock()
	defaultNotifier = n
	defaultNotifierMu.Unlock()
}

func currentNotifier() Notifier {
	defaultNotifierMu.RLock()
	defer defaultNotifierMu.RUnlock()
	return defaultNotifier
}

// kick sends the notifications for a booking change right away (the way
// appointments do), without holding up the request. The once-a-minute sweep
// stays as the safety net; both claim each event, so nothing is sent twice.
func (s *Service) kick() {
	n := currentNotifier()
	if n == nil {
		return
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("WARN [table-booking]: notify panicked: %v", r)
			}
		}()
		_, _ = s.DispatchOutbox(context.Background(), n)
	}()
}

type push struct {
	ownerID, ownerType, event, title, body, route, link string
}

// sellerRoute opens the seller app's Today screen on the booking's day.
func sellerRoute(date string) string { return "/table-bookings?date=" + date }

func when(b bookingRow) string {
	t, err := time.Parse("2006-01-02 15:04", b.Date+" "+b.Time)
	if err != nil {
		return b.Date + " " + b.Time
	}
	return t.Format("Mon 2 Jan, 3:04 PM")
}

func guests(n int) string {
	if n == 1 {
		return "1 guest"
	}
	return fmt.Sprintf("%d guests", n)
}

func (s *Service) shopName(ctx context.Context, shopID string) string {
	var name string
	s.db.WithContext(ctx).Raw(`SELECT COALESCE(shop_name,'') FROM shop_details WHERE id = ?`, shopID).Scan(&name)
	if name == "" {
		return "the restaurant"
	}
	return name
}

// pushesFor decides who is told what for one outbox event. Walk-ins and
// phone bookings made by the restaurant itself notify nobody.
func (s *Service) pushesFor(ctx context.Context, eventType, from, to string, b bookingRow) []push {
	if b.Source != SourceApp {
		return nil
	}
	shop := s.shopName(ctx, b.ShopID)
	detail := fmt.Sprintf("%s · %s · %s", b.CustomerName, guests(b.PartySize), when(b))
	seller := func(event, title, body string) push {
		return push{ownerID: b.ShopID, ownerType: "seller", event: event, title: title, body: body, route: sellerRoute(b.Date)}
	}
	customer := func(event, title, body string) []push {
		if b.CustomerID == "" {
			return nil
		}
		return []push{{ownerID: b.CustomerID, ownerType: "user", event: event, title: title, body: body, link: "/bookings"}}
	}
	mine := fmt.Sprintf("%s at %s, %s", guests(b.PartySize), shop, when(b))

	switch {
	case from == to && from != "": // modified
		return []push{seller("booking_table_changed", "Booking changed", detail)}
	case to == StatusPendingSeller:
		return []push{seller("booking_table_request", "New booking request", detail+". Please reply within 10 minutes.")}
	case to == StatusConfirmed && from == "":
		return append([]push{seller("booking_table_created", "New table booking", detail)},
			customer("booking_table_confirmed", "Table confirmed", "Your table for "+mine+" is confirmed.")...)
	case to == StatusConfirmed:
		return customer("booking_table_confirmed", "Table confirmed", "Your table for "+mine+" is confirmed.")
	case to == StatusDeclined:
		return customer("booking_table_declined", "Booking declined", shop+" could not take your booking for "+when(b)+". Please try another time.")
	case to == StatusExpired:
		return customer("booking_table_expired", "Booking not confirmed", shop+" did not reply in time, so your request for "+when(b)+" was released. Please try another time.")
	case to == StatusCancelledCustomer:
		return []push{seller("booking_table_cancelled", "Booking cancelled", detail)}
	case to == StatusCancelledSeller:
		return customer("booking_table_cancelled", "Booking cancelled", shop+" had to cancel your booking for "+when(b)+". We are sorry about this.")
	}
	return nil
}

// pushData is the data map a push carries: the keys the seller and customer
// apps already read for appointments, plus the table booking route.
func pushData(m push, b *bookingRow) map[string]string {
	d := map[string]string{
		"event_type":   m.event,
		"type":         "table_booking",
		"booking_id":   fmt.Sprint(b.ID),
		"document_id":  fmt.Sprint(b.ID),
		"booking_code": b.Code,
		"code":         b.Code,
		"shop_id":      b.ShopID,
	}
	if m.ownerType == "seller" {
		d["android_channel_id"] = sellerBookingChannelID
		d["sound"] = defaultAlertSound
		if m.route != "" {
			d["route"] = m.route
		}
	} else if m.link != "" {
		d["link"] = m.link
	}
	return d
}

// DispatchOutbox sends the notifications for new booking events. A row is
// claimed by bumping its attempt count; a failed send is retried on the next
// tick, up to maxOutboxAttempts. Delivery is at-least-once.
func (s *Service) DispatchOutbox(ctx context.Context, n Notifier) (int, error) {
	type row struct {
		ID        int64
		EventType string
		Payload   []byte
		Attempts  int
	}
	var rows []row
	if err := s.db.WithContext(ctx).Raw(`
		SELECT id, event_type, payload, attempts FROM table_outbox_events
		WHERE published_at IS NULL AND attempts < ? AND aggregate_type = 'booking'
		ORDER BY id LIMIT ?`, maxOutboxAttempts, outboxBatch).Scan(&rows).Error; err != nil {
		return 0, err
	}
	sent := 0
	for _, r := range rows {
		claim := s.db.WithContext(ctx).Exec(`
			UPDATE table_outbox_events SET attempts = attempts + 1
			WHERE id = ? AND published_at IS NULL AND attempts = ?`, r.ID, r.Attempts)
		if claim.Error != nil || claim.RowsAffected == 0 {
			continue // another replica has it
		}
		var p struct {
			From string `json:"from"`
			To   string `json:"to"`
		}
		_ = json.Unmarshal(r.Payload, &p)
		var aggID int64
		s.db.WithContext(ctx).Raw(`SELECT aggregate_id FROM table_outbox_events WHERE id = ?`, r.ID).Scan(&aggID)
		b, err := s.loadBooking(s.db.WithContext(ctx), aggID)
		failed := err != nil
		if err == nil {
			for _, m := range s.pushesFor(ctx, r.EventType, p.From, p.To, *b) {
				_, perr := n.Push(ctx, m.ownerID, m.ownerType, m.event, m.title, m.body, pushData(m, b))
				if perr != nil {
					log.Printf("WARN [table-booking]: push for event %d failed: %v", r.ID, perr)
					failed = true
				}
			}
		}
		if failed && r.Attempts+1 < maxOutboxAttempts {
			continue // retried next tick
		}
		s.db.WithContext(ctx).Exec(`UPDATE table_outbox_events SET published_at = NOW() WHERE id = ?`, r.ID)
		if !failed {
			sent++
		}
	}
	return sent, nil
}

// SendReminders tells customers their table is coming up. Each booking is
// claimed once, so it is never reminded twice.
func (s *Service) SendReminders(ctx context.Context, n Notifier) (int, error) {
	now := s.now()
	var rows []bookingRow
	if err := s.db.WithContext(ctx).Raw(bookingSelect+`
		WHERE b.status = 'CONFIRMED' AND b.reminder_sent_at IS NULL AND b.source = ? AND b.customer_id <> ''
		  AND `+startsAtSQL+` > ? AND `+startsAtSQL+` <= ?
		  AND b.created_at < `+startsAtSQL+` - ?::interval
		LIMIT 200`, SourceApp, now, now.Add(reminderWindow),
		fmt.Sprintf("%d minutes", int(reminderMinLead.Minutes()))).Scan(&rows).Error; err != nil {
		return 0, err
	}
	sent := 0
	for _, b := range rows {
		claim := s.db.WithContext(ctx).Exec(
			`UPDATE table_bookings SET reminder_sent_at = NOW() WHERE id = ? AND reminder_sent_at IS NULL`, b.ID)
		if claim.Error != nil || claim.RowsAffected == 0 {
			continue
		}
		body := fmt.Sprintf("Your table for %s at %s is at %s. Need to cancel? Please do it from My bookings.",
			guests(b.PartySize), s.shopName(ctx, b.ShopID), when(b))
		if _, err := n.Push(ctx, b.CustomerID, "user", "booking_table_reminder", "Table reminder", body,
			pushData(push{ownerType: "user", event: "booking_table_reminder", link: "/bookings"}, &b)); err != nil {
			log.Printf("WARN [table-booking]: reminder for booking %d failed: %v", b.ID, err)
			continue
		}
		sent++
	}
	return sent, nil
}

// SendDailySummaries tells each restaurant, from 9:00 local time, how many
// bookings and guests it has today. Once per shop per day.
func (s *Service) SendDailySummaries(ctx context.Context, n Notifier) (int, error) {
	type agg struct {
		ShopID string
		Day    string
		Count  int
		Guests int
	}
	var rows []agg
	if err := s.db.WithContext(ctx).Raw(`
		SELECT b.shop_id, i.slot_date::text AS day, COUNT(*) AS count, COALESCE(SUM(b.party_size),0) AS guests
		FROM table_bookings b JOIN table_slot_inventory i ON i.id = b.slot_id
		WHERE b.status IN ('PENDING_SELLER','CONFIRMED')
		  AND i.slot_date BETWEEN (?::date - 1) AND (?::date + 1)
		GROUP BY b.shop_id, i.slot_date`, s.now(), s.now()).Scan(&rows).Error; err != nil {
		return 0, err
	}
	sent := 0
	for _, r := range rows {
		local := s.now().In(s.loc(ctx, r.ShopID))
		if local.Format("2006-01-02") != r.Day || local.Hour() < summaryHour {
			continue
		}
		claim := s.db.WithContext(ctx).Exec(
			`INSERT INTO table_daily_summary (shop_id, day) VALUES (?, ?::date) ON CONFLICT DO NOTHING`, r.ShopID, r.Day)
		if claim.Error != nil || claim.RowsAffected == 0 {
			continue
		}
		body := fmt.Sprintf("%d booking%s today, %s in total.", r.Count, map[bool]string{true: "", false: "s"}[r.Count == 1], guests(r.Guests))
		if _, err := n.Push(ctx, r.ShopID, "seller", "table_summary", "Today's tables", body, map[string]string{
			"event_type": "table_summary", "type": "table_booking_summary", "shop_id": r.ShopID,
			"route": sellerRoute(r.Day), "android_channel_id": sellerBookingChannelID, "sound": defaultAlertSound,
		}); err != nil {
			log.Printf("WARN [table-booking]: summary for shop %s failed: %v", r.ShopID, err)
			continue
		}
		sent++
	}
	return sent, nil
}

// RunNotify runs the notification steps; each failure is logged and does not
// stop the others.
func (s *Service) RunNotify(ctx context.Context, n Notifier) {
	if n == nil {
		return
	}
	if _, err := s.DispatchOutbox(ctx, n); err != nil {
		log.Printf("WARN [table-booking]: outbox dispatch failed: %v", err)
	}
	if _, err := s.SendReminders(ctx, n); err != nil {
		log.Printf("WARN [table-booking]: reminders failed: %v", err)
	}
	if _, err := s.SendDailySummaries(ctx, n); err != nil {
		log.Printf("WARN [table-booking]: daily summaries failed: %v", err)
	}
}
