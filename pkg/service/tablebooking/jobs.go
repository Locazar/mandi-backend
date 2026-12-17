package tablebooking

import (
	"context"
	"fmt"
	"log"
	"time"
)

// ExpirePending moves manual-mode bookings the restaurant did not answer
// within 10 minutes to EXPIRED and returns their covers. Returns how many.
func (s *Service) ExpirePending(ctx context.Context) (int, error) {
	var ids []int64
	err := s.db.WithContext(ctx).Raw(`
		SELECT id FROM table_bookings
		WHERE status = 'PENDING_SELLER' AND created_at < ?
		ORDER BY id LIMIT 500`, s.now().Add(-ManualExpiryMinutes*time.Minute)).Scan(&ids).Error
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		if _, err := s.Transition(ctx, id, StatusExpired, ActorSystem, "", "no response in time", "", ""); err != nil {
			if e, ok := err.(*Error); ok && e.Code == CodeInvalidTransition {
				continue // the seller answered in the meantime
			}
			log.Printf("WARN table-booking expire %d: %v", id, err)
			continue
		}
		n++
	}
	return n, nil
}

// AutoNoShow marks CONFIRMED bookings NO_SHOW once the restaurant's grace
// period (default 15 minutes, never more than 20) has passed since the slot
// time, unless the seller marked them ARRIVED or SEATED. The covers go back to
// the slot at once, so the next guest never waits long for a table that nobody
// is coming to. Returns how many.
func (s *Service) AutoNoShow(ctx context.Context) (int, error) {
	var ids []int64
	err := s.db.WithContext(ctx).Raw(`
		SELECT b.id
		FROM table_bookings b
		JOIN table_slot_inventory i ON i.id = b.slot_id
		LEFT JOIN table_booking_settings st ON st.shop_id = b.shop_id
		WHERE b.status = 'CONFIRMED'
		  AND `+startsAtSQL+` + make_interval(mins => LEAST(GREATEST(COALESCE(st.grace_minutes, 15), ?), ?)) <= ?
		ORDER BY b.id LIMIT 500`, MinGraceMinutes, MaxGraceMinutes, s.now()).Scan(&ids).Error
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		if _, err := s.Transition(ctx, id, StatusNoShow, ActorSystem, "", "did not arrive", "", ""); err != nil {
			if e, ok := err.(*Error); ok && e.Code == CodeInvalidTransition {
				continue
			}
			log.Printf("WARN table-booking no-show %d: %v", id, err)
			continue
		}
		n++
	}
	return n, nil
}

// Mismatch is a slot whose `booked` differs from its active bookings.
type Mismatch struct {
	SlotID   int64  `json:"slot_id"`
	ShopID   string `json:"shop_id"`
	Date     string `json:"date"`
	Time     string `json:"time"`
	Booked   int    `json:"booked"`
	Expected int    `json:"expected"`
}

// Reconcile recomputes `booked` for every slot from the bookings that still
// hold seats (everything except exits before SEATED) and reports mismatches.
// It repairs nothing — a mismatch means a bug to investigate.
func (s *Service) Reconcile(ctx context.Context) ([]Mismatch, error) {
	var rows []Mismatch
	err := s.db.WithContext(ctx).Raw(`
		SELECT i.id AS slot_id, i.shop_id, i.slot_date::text AS date, to_char(i.slot_time,'HH24:MI') AS time,
		       i.booked, COALESCE(SUM(b.party_size), 0)::int AS expected
		FROM table_slot_inventory i
		LEFT JOIN table_bookings b ON b.slot_id = i.id
		     AND b.status IN ('PENDING_SELLER','CONFIRMED','ARRIVED','SEATED','COMPLETED')
		GROUP BY i.id
		HAVING i.booked <> COALESCE(SUM(b.party_size), 0)`).Scan(&rows).Error
	if rows == nil {
		rows = []Mismatch{}
	}
	return rows, err
}

// RunMinute is the per-minute sweep: expiries and no-shows.
func (s *Service) RunMinute(ctx context.Context) {
	if n, err := s.ExpirePending(ctx); err != nil {
		log.Printf("WARN [table-booking]: expiry failed: %v", err)
	} else if n > 0 {
		log.Printf("[table-booking]: expired %d unanswered booking(s)", n)
	}
	if n, err := s.AutoNoShow(ctx); err != nil {
		log.Printf("WARN [table-booking]: no-show sweep failed: %v", err)
	} else if n > 0 {
		log.Printf("[table-booking]: marked %d no-show(s)", n)
	}
}

// RunDaily generates the next 30 days of slots and reconciles capacity.
func (s *Service) RunDaily(ctx context.Context) {
	if n, err := s.GenerateInventory(ctx, "", InventoryDays); err != nil {
		log.Printf("WARN [table-booking]: inventory generation failed: %v", err)
	} else if n > 0 {
		log.Printf("[table-booking]: created %d slot(s)", n)
	}
	if mm, err := s.Reconcile(ctx); err != nil {
		log.Printf("WARN [table-booking]: reconcile failed: %v", err)
	} else if len(mm) > 0 {
		log.Printf("ERROR [table-booking]: %d slot(s) out of sync: %s", len(mm), fmt.Sprint(mm))
	}
}
