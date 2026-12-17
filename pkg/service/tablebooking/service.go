package tablebooking

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"github.com/rohit221990/mandi-backend/pkg/service/shopfeatures"
	"math/big"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

const defaultTZ = "Asia/Kolkata"

// startsAtSQL is a slot's start as an absolute time, in its restaurant's zone.
// It needs `i` = table_slot_inventory and `st` = table_booking_settings
// (LEFT JOINed, so a restaurant with no settings row uses the default zone).
const startsAtSQL = `((i.slot_date + i.slot_time) AT TIME ZONE COALESCE(st.timezone, '` + defaultTZ + `'))`

// Service is the table booking engine.
type Service struct {
	db  *gorm.DB
	now func() time.Time
}

// New builds the engine over the shared database pool.
func New(db *gorm.DB) *Service { return &Service{db: db, now: time.Now} }

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

type slotRow struct {
	ID         int64
	ShopID     string
	Date       string
	Time       string
	Capacity   int
	Booked     int
	Held       int
	Status     string
	StartsAt   time.Time
	MealPeriod string
	// ReservePct is the restaurant's walk-in reserve (share of capacity kept
	// back from online booking).
	ReservePct int
}

// reserved is how many covers of this slot online guests cannot take.
func (r slotRow) reserved() int { return r.Capacity * r.ReservePct / 100 }

// customerSlot is the slot as an online guest sees it: without the covers kept
// back for walk-ins.
func (r slotRow) customerSlot() Slot {
	sl := r.slot()
	sl.Available -= r.reserved()
	if sl.Available < 0 {
		sl.Available = 0
	}
	return sl
}

func (r slotRow) slot() Slot {
	avail := r.Capacity - r.Booked - r.Held
	if avail < 0 {
		avail = 0
	}
	return Slot{ID: r.ID, Date: r.Date, Time: r.Time, Capacity: r.Capacity,
		Booked: r.Booked, Held: r.Held, Status: r.Status, Available: avail,
		Meal: mealOrByTime(r.MealPeriod, r.Time)}
}

const slotSelect = `
	SELECT i.id, i.shop_id, i.slot_date::text AS date, to_char(i.slot_time, 'HH24:MI') AS time,
	       i.capacity, i.booked, i.held, i.status, i.meal_period, ` + startsAtSQL + ` AS starts_at,
	       COALESCE(st.walk_in_reserve_pct, 0) AS reserve_pct
	FROM table_slot_inventory i
	LEFT JOIN table_booking_settings st ON st.shop_id = i.shop_id`

func (s *Service) loadSlot(tx *gorm.DB, id int64, lock bool) (*slotRow, error) {
	q := slotSelect + ` WHERE i.id = ?`
	if lock {
		q += ` FOR UPDATE OF i`
	}
	var rows []slotRow
	if err := tx.Raw(q, id).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, newErr(CodeNotFound, "That time slot does not exist")
	}
	return &rows[0], nil
}

// feature reports whether the shop has a sellable feature (always true when no
// feature store is installed, as in tests that build the engine alone).
func (s *Service) feature(ctx context.Context, shopID, key string) bool {
	return shopfeatures.Enabled(ctx, shopID, key)
}

// requireFeature is feature as an error the API answers with 403.
func (s *Service) requireFeature(ctx context.Context, shopID, key, what string) error {
	if s.feature(ctx, shopID, key) {
		return nil
	}
	return errf(CodeFeatureDisabled, "%s is not part of your plan. Contact Locazar to enable it.", what)
}

// reserveFor is the walk-in reserve that applies to online guests: the shop's
// own setting, or none when the feature is off.
func (s *Service) reserveFor(ctx context.Context, shopID string, pct int) int {
	if !s.feature(ctx, shopID, shopfeatures.TableWalkInReserve) {
		return 0
	}
	return pct
}

// GetSettings returns the restaurant's settings, or the defaults.
func (s *Service) GetSettings(ctx context.Context, shopID string) (Settings, error) {
	yes := true
	out := Settings{ShopID: shopID, BookingMode: "instant", GraceMinutes: 15, Timezone: defaultTZ, AcceptingBookings: &yes}
	var rows []Settings
	if err := s.db.WithContext(ctx).Raw(
		`SELECT shop_id, booking_mode, grace_minutes, timezone, walk_in_reserve_pct, accepting_bookings FROM table_booking_settings WHERE shop_id = ?`, shopID,
	).Scan(&rows).Error; err != nil {
		return out, err
	}
	if len(rows) > 0 {
		out = rows[0]
	}
	return out, nil
}

// PutSettings saves booking mode, grace period and time zone.
func (s *Service) PutSettings(ctx context.Context, in Settings, actor string) error {
	if in.BookingMode != "instant" && in.BookingMode != "manual" && in.BookingMode != "auto" {
		return newErr(CodeInvalidInput, "Booking mode must be instant, manual or auto")
	}
	if in.GraceMinutes < MinGraceMinutes || in.GraceMinutes > MaxGraceMinutes {
		return errf(CodeInvalidInput, "Hold a late guest's table for %d to %d minutes", MinGraceMinutes, MaxGraceMinutes)
	}
	if in.WalkInReservePct < 0 || in.WalkInReservePct > MaxWalkInReservePct {
		return errf(CodeInvalidInput, "Keep 0 to %d%% of the seats for walk-ins", MaxWalkInReservePct)
	}
	if in.WalkInReservePct > 0 {
		// Setting a (new) reserve needs the feature; saving other settings with the
		// value unchanged does not.
		cur, _ := s.GetSettings(ctx, in.ShopID)
		if in.WalkInReservePct != cur.WalkInReservePct {
			if err := s.requireFeature(ctx, in.ShopID, shopfeatures.TableWalkInReserve, "Keeping seats for walk-ins"); err != nil {
				return err
			}
		}
	}
	if in.Timezone == "" {
		in.Timezone = defaultTZ
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil {
		return newErr(CodeInvalidInput, "Unknown time zone")
	}
	before, _ := s.GetSettings(ctx, in.ShopID)
	if in.AcceptingBookings == nil {
		keep := before.Accepting()
		in.AcceptingBookings = &keep
	}
	err := s.db.WithContext(ctx).Exec(`
		INSERT INTO table_booking_settings (shop_id, booking_mode, grace_minutes, timezone, walk_in_reserve_pct, accepting_bookings, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, NOW())
		ON CONFLICT (shop_id) DO UPDATE SET booking_mode = EXCLUDED.booking_mode,
		  grace_minutes = EXCLUDED.grace_minutes, timezone = EXCLUDED.timezone,
		  walk_in_reserve_pct = EXCLUDED.walk_in_reserve_pct,
		  accepting_bookings = EXCLUDED.accepting_bookings, updated_at = NOW()`,
		in.ShopID, in.BookingMode, in.GraceMinutes, in.Timezone, in.WalkInReservePct, *in.AcceptingBookings).Error
	if err != nil {
		return err
	}
	s.audit(ctx, actor, "settings.update", "shop", in.ShopID, before, in)
	return nil
}

func (s *Service) audit(ctx context.Context, actor, action, entity, entityID string, before, after any) {
	b, _ := json.Marshal(before)
	a, _ := json.Marshal(after)
	_ = s.db.WithContext(ctx).Exec(
		`INSERT INTO table_audit_log (actor, action, entity, entity_id, before, after) VALUES (?,?,?,?,?::jsonb,?::jsonb)`,
		actor, action, entity, entityID, string(b), string(a)).Error
}

const codeAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

func newCode() string {
	var b strings.Builder
	max := big.NewInt(int64(len(codeAlphabet)))
	for i := 0; i < 7; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			n = big.NewInt(int64(i))
		}
		b.WriteByte(codeAlphabet[n.Int64()])
	}
	return b.String()
}

func isUnique(err error, constraint string) bool {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return constraint == "" || strings.Contains(pg.ConstraintName, constraint)
	}
	return false
}

// take adds [party] covers to the slot only if it is open and has room. One
// conditional UPDATE — never a read followed by a write. Reports whether it
// took them.
//
// reservePct is the share of the slot's capacity kept back from this booking
// (the walk-in reserve; 0 for walk-ins and for the restaurant itself).
func take(tx *gorm.DB, slotID int64, party, reservePct int, unlimited bool) (bool, error) {
	if unlimited { // auto mode: no seat limit, only a slot the restaurant has not closed
		res := tx.Exec(`UPDATE table_slot_inventory SET booked = booked + ?, version = version + 1 WHERE id = ? AND status = 'open'`, party, slotID)
		return res.RowsAffected == 1, res.Error
	}
	res := tx.Exec(`
		UPDATE table_slot_inventory
		SET booked = booked + ?, version = version + 1
		WHERE id = ? AND status = 'open'
		  AND capacity - (capacity * ? / 100) - booked - held >= ?`, party, slotID, reservePct, party)
	return res.RowsAffected == 1, res.Error
}

// release gives covers back; the count never goes below zero.
func release(tx *gorm.DB, slotID int64, party int) error {
	return tx.Exec(`
		UPDATE table_slot_inventory
		SET booked = GREATEST(booked - ?, 0), version = version + 1
		WHERE id = ?`, party, slotID).Error
}

func (s *Service) writeEvent(tx *gorm.DB, bookingID int64, from, to, actorType, actorID, reason string, payload map[string]any) error {
	if err := tx.Exec(`
		INSERT INTO table_booking_events (booking_id, from_status, to_status, actor_type, actor_id, reason)
		VALUES (?,?,?,?,?,?)`, bookingID, from, to, actorType, actorID, reason).Error; err != nil {
		return err
	}
	if payload == nil {
		payload = map[string]any{}
	}
	payload["from"] = from
	payload["to"] = to
	payload["actor"] = actorType
	raw, _ := json.Marshal(payload)
	return tx.Exec(`
		INSERT INTO table_outbox_events (aggregate_type, aggregate_id, event_type, payload)
		VALUES ('booking', ?, ?, ?::jsonb)`, bookingID, "booking."+strings.ToLower(to), string(raw)).Error
}

type bookingRow struct {
	ID              int64
	Code            string
	ShopID          string
	SlotID          int64
	Date            string
	Time            string
	StartsAt        time.Time
	CustomerID      string
	CustomerName    string
	CustomerPhone   string
	PartySize       int
	Status          string
	SpecialRequest  string
	Occasion        string
	Source          string
	LateCancel      bool
	CreatedAt       time.Time
	BillAmountMinor *int64
	MealPeriod      string
}

func (r bookingRow) booking() Booking {
	return Booking{ID: r.ID, Code: r.Code, ShopID: r.ShopID, SlotID: r.SlotID, Date: r.Date,
		Time: r.Time, StartsAt: r.StartsAt, CustomerName: r.CustomerName, CustomerPhone: r.CustomerPhone,
		PartySize: r.PartySize, Status: r.Status, SpecialRequest: r.SpecialRequest,
		Occasion: r.Occasion, Source: r.Source, LateCancel: r.LateCancel, CreatedAt: r.CreatedAt,
		BillAmountMinor: r.BillAmountMinor, Meal: mealOrByTime(r.MealPeriod, r.Time)}
}

const bookingSelect = `
	SELECT b.id, b.code, b.shop_id, b.slot_id, i.slot_date::text AS date,
	       to_char(i.slot_time, 'HH24:MI') AS time, ` + startsAtSQL + ` AS starts_at,
	       b.customer_id, b.customer_name, b.customer_phone, b.party_size, b.status,
	       b.special_request, b.occasion, b.source, b.late_cancel, b.created_at, b.bill_amount_minor, i.meal_period
	FROM table_bookings b
	JOIN table_slot_inventory i ON i.id = b.slot_id
	LEFT JOIN table_booking_settings st ON st.shop_id = b.shop_id`

func (s *Service) loadBooking(tx *gorm.DB, id int64) (*bookingRow, error) {
	var rows []bookingRow
	if err := tx.Raw(bookingSelect+` WHERE b.id = ?`, id).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, newErr(CodeNotFound, "Booking not found")
	}
	return &rows[0], nil
}

func (s *Service) loadBookingByKey(tx *gorm.DB, key string) (*bookingRow, error) {
	var rows []bookingRow
	if err := tx.Raw(bookingSelect+` WHERE b.idempotency_key = ?`, key).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

// Create reserves covers and writes the booking, its event and its outbox row
// in one transaction. A repeat with the same idempotency key returns the
// original booking. When the slot cannot take the party it returns SLOT_FULL
// with the nearest open slots.
func (s *Service) Create(ctx context.Context, in CreateInput) (*Booking, bool, error) {
	if in.PartySize < MinParty || in.PartySize > MaxParty {
		return nil, false, errf(CodeInvalidInput, "Party size must be between %d and %d", MinParty, MaxParty)
	}
	if in.Source == "" {
		in.Source = SourceApp
	}
	key := strings.TrimSpace(in.IdempotencyKey)
	if in.Source == SourceApp && key == "" {
		return nil, false, newErr(CodeInvalidInput, "An idempotency key is required")
	}
	if len(key) > 100 {
		return nil, false, newErr(CodeInvalidInput, "Idempotency key is too long")
	}

	var out *bookingRow
	replay := false
	var party int
	var slot *slotRow

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if key != "" {
			// Same-key requests queue here, so duplicates never fight over the slot.
			if err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext(?))`, "tb:"+key).Error; err != nil {
				return err
			}
			if existing, err := s.loadBookingByKey(tx, key); err != nil {
				return err
			} else if existing != nil {
				if existing.CustomerID != in.CustomerID || existing.SlotID != in.SlotID {
					return newErr(CodeConflict, "That idempotency key was already used for a different booking")
				}
				out, replay = existing, true
				return nil
			}
		}

		sl, err := s.loadSlot(tx, in.SlotID, false)
		if err != nil {
			return err
		}
		if sl.ShopID != in.ShopID {
			return newErr(CodeNotFound, "That time slot does not exist")
		}
		slot = sl
		if in.Source == SourceApp {
			if err := s.checkWindow(sl.StartsAt); err != nil {
				return err
			}
		}

		// One table a day per guest at a restaurant: to book another time they
		// cancel the first. The lock makes two quick taps on different times
		// come out as one booking and one refusal.
		if in.Source == SourceApp && in.CustomerID != "" {
			if err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext(?))`, "tbday:"+in.CustomerID+"|"+in.ShopID+"|"+sl.Date).Error; err != nil {
				return err
			}
			var prior []struct {
				ID   int64
				Code string
				Date string
				Time string
			}
			if err := tx.Raw(`
				SELECT b.id, b.code, i.slot_date::text AS date, to_char(i.slot_time,'HH24:MI') AS time
				FROM table_bookings b JOIN table_slot_inventory i ON i.id = b.slot_id
				WHERE b.customer_id = ? AND b.shop_id = ? AND i.slot_date = ?::date
				  AND b.status IN ('HELD','PENDING_SELLER','CONFIRMED','ARRIVED','SEATED')
				ORDER BY i.slot_time LIMIT 1`, in.CustomerID, in.ShopID, sl.Date).Scan(&prior).Error; err != nil {
				return err
			}
			if len(prior) > 0 {
				e := newErr(CodeAlreadyBooked, "You already have a table here on that day. Cancel it to book another time.")
				e.Details = map[string]any{"existing": map[string]any{"id": prior[0].ID, "code": prior[0].Code, "date": prior[0].Date, "time": prior[0].Time}}
				return e
			}
		}

		settings, err := s.settingsTx(tx, in.ShopID)
		if err != nil {
			return err
		}
		if in.Source == SourceApp && !settings.Accepting() {
			return newErr(CodeNotAvailable, "This restaurant is not taking bookings right now")
		}
		status := StatusConfirmed
		switch {
		case in.Source == SourceWalkIn:
			status = StatusArrived
		case in.Source == SourceApp && settings.BookingMode == "manual":
			status = StatusPendingSeller
		}

		reserve := 0
		if in.Source == SourceApp {
			if s.feature(ctx, in.ShopID, shopfeatures.TableWalkInReserve) {
				reserve = settings.WalkInReservePct
			}
		}
		ok, err := take(tx, in.SlotID, in.PartySize, reserve, in.Source == SourceApp && settings.IsAuto())
		if err != nil {
			return err
		}
		if !ok {
			party = in.PartySize
			return errSlotFull
		}

		var id int64
		var code string
		for attempt := 0; ; attempt++ {
			code = newCode()
			var idem any
			if key != "" {
				idem = key
			}
			sp := "sp_booking"
			tx.Exec("SAVEPOINT " + sp)
			err = tx.Raw(`
				INSERT INTO table_bookings (code, shop_id, slot_id, customer_id, customer_name, customer_phone,
				  party_size, status, special_request, occasion, source, idempotency_key)
				VALUES (?,?,?,?,?,?,?,?,?,?,?,?) RETURNING id`,
				code, in.ShopID, in.SlotID, in.CustomerID, in.CustomerName, in.CustomerPhone,
				in.PartySize, status, in.SpecialRequest, in.Occasion, in.Source, idem).Scan(&id).Error
			if err == nil {
				tx.Exec("RELEASE SAVEPOINT " + sp)
				break
			}
			tx.Exec("ROLLBACK TO SAVEPOINT " + sp)
			if isUnique(err, "code") && attempt < 5 {
				continue
			}
			return err
		}
		actorType := ActorCustomer
		if in.Source != SourceApp {
			actorType = ActorSeller
		}
		if err := s.writeEvent(tx, id, "", status, actorType, in.ActorID, "created",
			map[string]any{"code": code, "shop_id": in.ShopID, "party_size": in.PartySize, "customer_id": in.CustomerID}); err != nil {
			return err
		}
		out, err = s.loadBooking(tx, id)
		return err
	})
	if errors.Is(err, errSlotFull) {
		details := SlotFullDetails{Alternatives: s.alternatives(ctx, in.ShopID, slot, party)}
		e := newErr(CodeSlotFull, "That time is fully booked")
		e.Details = details
		return nil, false, e
	}
	if err != nil {
		return nil, false, err
	}
	b := out.booking()
	if !replay {
		s.kick()
	}
	return &b, replay, nil
}

var errSlotFull = errors.New("slot full")

func (s *Service) settingsTx(tx *gorm.DB, shopID string) (Settings, error) {
	yes := true
	out := Settings{ShopID: shopID, BookingMode: "instant", GraceMinutes: 15, Timezone: defaultTZ, AcceptingBookings: &yes}
	var rows []Settings
	if err := tx.Raw(`SELECT shop_id, booking_mode, grace_minutes, timezone, walk_in_reserve_pct, accepting_bookings FROM table_booking_settings WHERE shop_id = ?`, shopID).Scan(&rows).Error; err != nil {
		return out, err
	}
	if len(rows) > 0 {
		out = rows[0]
	}
	return out, nil
}

// checkWindow enforces: from 30 minutes ahead up to 30 days ahead.
func (s *Service) checkWindow(startsAt time.Time) error {
	now := s.now()
	if startsAt.Before(now.Add(MinNoticeMinutes * time.Minute)) {
		return errf(CodeNotAvailable, "Bookings close %d minutes before the slot", MinNoticeMinutes)
	}
	if startsAt.After(now.Add(MaxAdvanceDays * 24 * time.Hour)) {
		return errf(CodeNotAvailable, "Bookings open up to %d days ahead", MaxAdvanceDays)
	}
	return nil
}

// alternatives returns the 3 open slots nearest to the requested one that can
// take the party (same day first, by time distance).
func (s *Service) alternatives(ctx context.Context, shopID string, near *slotRow, party int) []Slot {
	if near == nil {
		return []Slot{}
	}
	reserveOn := s.feature(ctx, shopID, shopfeatures.TableWalkInReserve)
	var rows []slotRow
	err := s.db.WithContext(ctx).Raw(slotSelect+`
		WHERE i.shop_id = ? AND i.status = 'open' AND i.id <> ?
		  AND i.capacity - (i.capacity * (CASE WHEN ? THEN COALESCE(st.walk_in_reserve_pct, 0) ELSE 0 END) / 100) - i.booked - i.held >= ?
		  AND `+startsAtSQL+` >= ?
		  AND `+startsAtSQL+` <= ?
		ORDER BY (CASE WHEN i.meal_period = ? THEN 0 ELSE 1 END) ASC,
		         ABS(EXTRACT(EPOCH FROM (`+startsAtSQL+` - ?::timestamptz))) ASC
		LIMIT 3`,
		shopID, near.ID, reserveOn, party,
		s.now().Add(MinNoticeMinutes*time.Minute), s.now().Add(MaxAdvanceDays*24*time.Hour),
		near.MealPeriod, near.StartsAt).Scan(&rows).Error
	if err != nil {
		return []Slot{}
	}
	out := make([]Slot, 0, len(rows))
	for _, r := range rows {
		if !reserveOn {
			r.ReservePct = 0
		}
		out = append(out, r.customerSlot())
	}
	return out
}

// Availability lists the slots on a date that can take the party.
func (s *Service) Availability(ctx context.Context, shopID, date string, party int) ([]Slot, error) {
	if party < MinParty || party > MaxParty {
		return nil, errf(CodeInvalidInput, "Party size must be between %d and %d", MinParty, MaxParty)
	}
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return nil, newErr(CodeInvalidInput, "Date must look like 2026-12-31")
	}
	reserveOn := s.feature(ctx, shopID, shopfeatures.TableWalkInReserve)
	var rows []slotRow
	err := s.db.WithContext(ctx).Raw(slotSelect+`
		WHERE i.shop_id = ? AND i.slot_date = ?::date AND i.status = 'open'
		  AND (st.booking_mode = 'auto' OR i.capacity - (i.capacity * (CASE WHEN ? THEN COALESCE(st.walk_in_reserve_pct, 0) ELSE 0 END) / 100) - i.booked - i.held >= ?)
		  AND `+startsAtSQL+` >= ?
		  AND `+startsAtSQL+` <= ?
		ORDER BY i.slot_time`,
		shopID, date, reserveOn, party, s.now().Add(MinNoticeMinutes*time.Minute),
		s.now().Add(MaxAdvanceDays*24*time.Hour)).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]Slot, 0, len(rows))
	for _, r := range rows {
		if !reserveOn {
			r.ReservePct = 0
		}
		out = append(out, r.customerSlot())
	}
	return out, nil
}

// OpenDates lists the dates in the booking window with at least one slot that
// can take the party (the customer's date strip).
func (s *Service) OpenDates(ctx context.Context, shopID string, party int) ([]string, error) {
	if party < MinParty || party > MaxParty {
		return nil, errf(CodeInvalidInput, "Party size must be between %d and %d", MinParty, MaxParty)
	}
	var dates []string
	err := s.db.WithContext(ctx).Raw(`
		SELECT DISTINCT i.slot_date::text
		FROM table_slot_inventory i
		LEFT JOIN table_booking_settings st ON st.shop_id = i.shop_id
		WHERE i.shop_id = ? AND i.status = 'open' AND (st.booking_mode = 'auto' OR i.capacity - (i.capacity * (CASE WHEN ? THEN COALESCE(st.walk_in_reserve_pct, 0) ELSE 0 END) / 100) - i.booked - i.held >= ?)
		  AND `+startsAtSQL+` >= ? AND `+startsAtSQL+` <= ?
		ORDER BY 1`, shopID, s.feature(ctx, shopID, shopfeatures.TableWalkInReserve), party, s.now().Add(MinNoticeMinutes*time.Minute),
		s.now().Add(MaxAdvanceDays*24*time.Hour)).Scan(&dates).Error
	if dates == nil {
		dates = []string{}
	}
	return dates, err
}

// ── State machine ───────────────────────────────────────────────────────────

var allowed = map[string][]string{
	StatusHeld:          {StatusConfirmed, StatusExpired, StatusCancelledCustomer},
	StatusPendingSeller: {StatusConfirmed, StatusDeclined, StatusExpired, StatusCancelledCustomer, StatusCancelledSeller},
	StatusConfirmed:     {StatusArrived, StatusNoShow, StatusCancelledCustomer, StatusCancelledSeller},
	StatusArrived:       {StatusSeated, StatusCancelledCustomer, StatusCancelledSeller},
	StatusSeated:        {StatusCompleted},
}

// returnsCovers: every exit before SEATED gives the seats back.
var returnsCovers = map[string]bool{
	StatusCancelledCustomer: true, StatusCancelledSeller: true, StatusDeclined: true,
	StatusExpired: true, StatusNoShow: true,
}

// CanTransition reports whether from → to is allowed.
func CanTransition(from, to string) bool {
	for _, t := range allowed[from] {
		if t == to {
			return true
		}
	}
	return false
}

// Transition moves a booking to a new status inside one transaction: it
// validates the move, returns covers when the booking leaves before SEATED,
// and writes the event and outbox row. ownerCustomerID, when set, must match
// the booking's customer (customer-initiated changes).
func (s *Service) Transition(ctx context.Context, bookingID int64, to, actorType, actorID, reason, ownerCustomerID, shopID string) (*Booking, error) {
	var out *bookingRow
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var lockedStatus string
		var lockedSlot int64
		var lockedParty int
		var owner, shop string
		row := tx.Raw(`SELECT status, slot_id, party_size, customer_id, shop_id FROM table_bookings WHERE id = ? FOR UPDATE`, bookingID).Row()
		if err := row.Scan(&lockedStatus, &lockedSlot, &lockedParty, &owner, &shop); err != nil {
			return newErr(CodeNotFound, "Booking not found")
		}
		if ownerCustomerID != "" && owner != ownerCustomerID {
			return newErr(CodeNotFound, "Booking not found")
		}
		if shopID != "" && shop != shopID {
			return newErr(CodeNotFound, "Booking not found")
		}
		if !CanTransition(lockedStatus, to) {
			return errf(CodeInvalidTransition, "A booking that is %s cannot become %s", lockedStatus, to)
		}
		cur, err := s.loadBooking(tx, bookingID)
		if err != nil {
			return err
		}
		late := false
		if to == StatusCancelledCustomer {
			late = cur.StartsAt.Sub(s.now()) < FreeCancelMinutes*time.Minute
		}
		if to == StatusNoShow && actorType == ActorSeller && s.now().Before(cur.StartsAt) {
			return newErr(CodeInvalidTransition, "A booking can be marked no-show only after its slot time")
		}
		if returnsCovers[to] {
			if err := release(tx, lockedSlot, lockedParty); err != nil {
				return err
			}
		}
		if err := tx.Exec(`UPDATE table_bookings SET status = ?, late_cancel = late_cancel OR ?, updated_at = NOW() WHERE id = ?`,
			to, late, bookingID).Error; err != nil {
			return err
		}
		if late && reason == "" {
			reason = "late cancellation"
		}
		if err := s.writeEvent(tx, bookingID, lockedStatus, to, actorType, actorID, reason,
			map[string]any{"code": cur.Code, "shop_id": cur.ShopID, "party_size": lockedParty,
				"customer_id": cur.CustomerID, "late": late}); err != nil {
			return err
		}
		out, err = s.loadBooking(tx, bookingID)
		return err
	})
	if err != nil {
		return nil, err
	}
	b := out.booking()
	s.kick()
	return &b, nil
}

// Modify changes a booking's party size and/or slot. The new capacity is
// taken first; only then is the old released, so a failed change never loses
// the guest's existing table.
func (s *Service) Modify(ctx context.Context, bookingID int64, customerID string, newSlotID int64, newParty int) (*Booking, error) {
	if newParty < MinParty || newParty > MaxParty {
		return nil, errf(CodeInvalidInput, "Party size must be between %d and %d", MinParty, MaxParty)
	}
	var out *bookingRow
	var failShop string
	var failSlot *slotRow
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var status string
		var oldSlot int64
		var oldParty int
		var owner, shop string
		if err := tx.Raw(`SELECT status, slot_id, party_size, customer_id, shop_id FROM table_bookings WHERE id = ? FOR UPDATE`, bookingID).
			Row().Scan(&status, &oldSlot, &oldParty, &owner, &shop); err != nil || owner != customerID {
			return newErr(CodeNotFound, "Booking not found")
		}
		if status != StatusPendingSeller && status != StatusConfirmed {
			return errf(CodeInvalidTransition, "A booking that is %s cannot be changed", status)
		}
		if newSlotID == 0 {
			newSlotID = oldSlot
		}
		sl, err := s.loadSlot(tx, newSlotID, false)
		if err != nil {
			return err
		}
		if sl.ShopID != shop {
			return newErr(CodeNotFound, "That time slot does not exist")
		}
		if err := s.checkWindow(sl.StartsAt); err != nil {
			return err
		}
		failShop, failSlot = shop, sl
		if newSlotID == oldSlot {
			switch delta := newParty - oldParty; {
			case delta > 0:
				ok, err := take(tx, newSlotID, delta, s.reserveFor(ctx, shop, sl.ReservePct), s.settingsOf(ctx, shop).IsAuto())
				if err != nil {
					return err
				}
				if !ok {
					return errSlotFull
				}
			case delta < 0:
				if err := release(tx, newSlotID, -delta); err != nil {
					return err
				}
			}
		} else {
			ok, err := take(tx, newSlotID, newParty, s.reserveFor(ctx, shop, sl.ReservePct), s.settingsOf(ctx, shop).IsAuto())
			if err != nil {
				return err
			}
			if !ok {
				return errSlotFull
			}
			if err := release(tx, oldSlot, oldParty); err != nil {
				return err
			}
		}
		if err := tx.Exec(`UPDATE table_bookings SET slot_id = ?, party_size = ?, updated_at = NOW() WHERE id = ?`,
			newSlotID, newParty, bookingID).Error; err != nil {
			return err
		}
		if err := s.writeEvent(tx, bookingID, status, status, ActorCustomer, customerID, "modified",
			map[string]any{"shop_id": shop, "party_size": newParty, "customer_id": owner, "modified": true}); err != nil {
			return err
		}
		out, err = s.loadBooking(tx, bookingID)
		return err
	})
	if errors.Is(err, errSlotFull) {
		e := newErr(CodeSlotFull, "That time is fully booked")
		e.Details = SlotFullDetails{Alternatives: s.alternatives(ctx, failShop, failSlot, newParty)}
		return nil, e
	}
	if err != nil {
		return nil, err
	}
	b := out.booking()
	s.kick()
	return &b, nil
}

// Accepting reports whether the restaurant is taking new online bookings. A
// database fault answers "yes": a hiccup must not shut a restaurant's door.
func (s *Service) Accepting(ctx context.Context, shopID string) bool {
	st, err := s.GetSettings(ctx, shopID)
	return err != nil || st.Accepting()
}

// DayTimes lists every time the restaurant offers on a date, each marked
// bookable or not with the reason. Unlike Availability it hides nothing, so a
// guest sees the whole day (lunch, dinner…) and why a time is out of reach.
func (s *Service) DayTimes(ctx context.Context, shopID, date string, party int) ([]Slot, error) {
	if party < MinParty || party > MaxParty {
		return nil, errf(CodeInvalidInput, "Party size must be between %d and %d", MinParty, MaxParty)
	}
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return nil, newErr(CodeInvalidInput, "Date must look like 2026-12-31")
	}
	reserveOn := s.feature(ctx, shopID, shopfeatures.TableWalkInReserve)
	var rows []slotRow
	if err := s.db.WithContext(ctx).Raw(slotSelect+`
		WHERE i.shop_id = ? AND i.slot_date = ?::date
		ORDER BY i.slot_time`, shopID, date).Scan(&rows).Error; err != nil {
		return nil, err
	}
	now := s.now()
	auto := s.settingsOf(ctx, shopID).IsAuto()
	out := make([]Slot, 0, len(rows))
	for _, r := range rows {
		if !reserveOn {
			r.ReservePct = 0
		}
		sl := r.customerSlot()
		reason := ""
		switch {
		case r.Status != "open":
			reason = "closed"
		case !r.StartsAt.After(now):
			reason = "passed"
		case r.StartsAt.Before(now.Add(MinNoticeMinutes * time.Minute)):
			reason = "soon"
		case r.StartsAt.After(now.Add(MaxAdvanceDays * 24 * time.Hour)):
			reason = "far"
		case sl.Available < party && !auto:
			reason = "full"
		}
		ok := reason == ""
		sl.Bookable, sl.Reason = &ok, reason
		out = append(out, sl)
	}
	return out, nil
}

// DayList lists the dates in the booking window on which the restaurant still
// has times to come (today drops out once its last time has passed), whether
// or not any is still bookable. A day the restaurant blocked
// (every time closed) is left out: that is the restaurant being closed.
func (s *Service) DayList(ctx context.Context, shopID string) ([]string, error) {
	today := s.localToday(ctx, shopID)
	var dates []string
	err := s.db.WithContext(ctx).Raw(`
		SELECT i.slot_date::text FROM table_slot_inventory i
		LEFT JOIN table_booking_settings st ON st.shop_id = i.shop_id
		WHERE i.shop_id = ? AND i.slot_date >= ?::date AND i.slot_date <= ?::date + ?::int
		  AND `+startsAtSQL+` > ?
		GROUP BY i.slot_date HAVING bool_or(i.status = 'open')
		ORDER BY 1`, shopID, today, today, MaxAdvanceDays, s.now()).Scan(&dates).Error
	if dates == nil {
		dates = []string{}
	}
	return dates, err
}

// settingsOf reads a restaurant's settings, falling back to the defaults.
func (s *Service) settingsOf(ctx context.Context, shopID string) Settings {
	st, _ := s.GetSettings(ctx, shopID)
	return st
}
