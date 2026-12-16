package repository

import (
	"context"
	"errors"
	"math/rand"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lib/pq"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"gorm.io/gorm"
)

// ── Services / resources / availability / duration ──────────────────────────

type bookingServiceRepository struct {
	db *gorm.DB
}

func NewBookingServiceRepository(db *gorm.DB) repointerfaces.BookingServiceRepository {
	return &bookingServiceRepository{db: db}
}

func (r *bookingServiceRepository) CreateService(ctx context.Context, s *domain.BookingService) error {
	if s.ID == "" {
		s.ID = domain.NewID(domain.PrefixBookingService)
	}
	return r.db.WithContext(ctx).Create(s).Error
}

func (r *bookingServiceRepository) UpdateService(ctx context.Context, s *domain.BookingService) error {
	return r.db.WithContext(ctx).Model(&domain.BookingService{}).Where("id = ?", s.ID).Updates(map[string]any{
		"name":                       s.Name,
		"mode":                       s.Mode,
		"menu_duration_min":          s.MenuDurationMin,
		"price_display_amount_minor": s.PriceDisplayAmountMinor,
		"price_display_currency":     s.PriceDisplayCurrency,
		"required_resource_type":     s.RequiredResourceType,
		"location":                   s.Location,
		"active":                     s.Active,
		"sort_order":                 s.SortOrder,
		"slot_step_min":              s.SlotStepMin,
		"appointment_type":           s.AppointmentType,
	}).Error
}

func (r *bookingServiceRepository) GetService(ctx context.Context, id string) (*domain.BookingService, error) {
	var s domain.BookingService
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&s).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *bookingServiceRepository) ListServicesByShop(ctx context.Context, shopID string, activeOnly bool) ([]domain.BookingService, error) {
	var out []domain.BookingService
	q := r.db.WithContext(ctx).Where("shop_id = ?", shopID)
	if activeOnly {
		q = q.Where("active = ?", true)
	}
	if err := q.Order("sort_order ASC").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// ListActiveServicesByShops returns the active booking_services for several
// shops in one query — used to mark bookable services across a home feed.
func (r *bookingServiceRepository) ListActiveServicesByShops(ctx context.Context, shopIDs []string) ([]domain.BookingService, error) {
	if len(shopIDs) == 0 {
		return nil, nil
	}
	var out []domain.BookingService
	err := r.db.WithContext(ctx).
		Where("shop_id IN ? AND active = ?", shopIDs, true).
		Find(&out).Error
	return out, err
}

func (r *bookingServiceRepository) GetServiceByShopSubCategory(ctx context.Context, shopID, subCategoryID string) (*domain.BookingService, error) {
	var s domain.BookingService
	err := r.db.WithContext(ctx).Where("shop_id = ? AND sub_category_id = ?", shopID, subCategoryID).First(&s).Error
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *bookingServiceRepository) CreateResource(ctx context.Context, res *domain.BookingResource) error {
	if res.ID == "" {
		res.ID = domain.NewID(domain.PrefixBookingResource)
	}
	// service_ids is NOT NULL with a DB default of '{}', but GORM sends every
	// non-omitted field's Go zero value explicitly — a nil slice becomes SQL
	// NULL, bypassing that default entirely and violating the constraint.
	if res.ServiceIDs == nil {
		res.ServiceIDs = pq.StringArray{}
	}
	return r.db.WithContext(ctx).Create(res).Error
}

func (r *bookingServiceRepository) GetResource(ctx context.Context, id string) (*domain.BookingResource, error) {
	var res domain.BookingResource
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&res).Error; err != nil {
		return nil, err
	}
	return &res, nil
}

// GetShopHours returns the shop's configured open/close window (the most recent
// shop_times row). found is false when the shop has no timing on file, so the
// caller can fall back to a default window.
func (r *bookingServiceRepository) GetShopName(ctx context.Context, shopID string) (string, error) {
	var name string
	err := r.db.WithContext(ctx).Raw(
		`SELECT COALESCE(shop_name, '') FROM shop_details WHERE id = $1 LIMIT 1`, shopID,
	).Scan(&name).Error
	return name, err
}

func (r *bookingServiceRepository) GetShopHours(ctx context.Context, shopID string) (open, close string, found bool, err error) {
	var row struct {
		OpenTime  string
		CloseTime string
	}
	e := r.db.WithContext(ctx).Raw(
		`SELECT open_time, close_time FROM shop_times
		 WHERE shop_id = $1 ORDER BY updated_at DESC LIMIT 1`, shopID,
	).Scan(&row).Error
	if e != nil {
		return "", "", false, e
	}
	if row.OpenTime == "" && row.CloseTime == "" {
		return "", "", false, nil
	}
	return row.OpenTime, row.CloseTime, true, nil
}

func (r *bookingServiceRepository) UpdateResource(ctx context.Context, res *domain.BookingResource) error {
	serviceIDs := res.ServiceIDs
	if serviceIDs == nil {
		serviceIDs = pq.StringArray{} // same NOT NULL concern as CreateResource
	}
	// Scope by shop_id so a seller can only update their own shop's resources.
	result := r.db.WithContext(ctx).Model(&domain.BookingResource{}).
		Where("id = ? AND shop_id = ?", res.ID, res.ShopID).Updates(map[string]any{
		"type":        res.Type,
		"name":        res.Name,
		"service_ids": serviceIDs,
		"capacity":    res.Capacity,
		"active":      res.Active,
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *bookingServiceRepository) ListResourcesByShop(ctx context.Context, shopID string, activeOnly bool) ([]domain.BookingResource, error) {
	var out []domain.BookingResource
	q := r.db.WithContext(ctx).Where("shop_id = ?", shopID)
	if activeOnly {
		q = q.Where("active = ?", true)
	}
	if err := q.Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (r *bookingServiceRepository) ListAvailabilityRules(ctx context.Context, scope, refID string) ([]domain.AvailabilityRule, error) {
	var out []domain.AvailabilityRule
	if err := r.db.WithContext(ctx).Where("scope = ? AND ref_id = ?", scope, refID).Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (r *bookingServiceRepository) ListAvailabilityExceptions(ctx context.Context, scope, refID string, date time.Time) ([]domain.AvailabilityException, error) {
	var out []domain.AvailabilityException
	if err := r.db.WithContext(ctx).
		Where("scope = ? AND ref_id = ? AND date = ?", scope, refID, date.Format("2006-01-02")).
		Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (r *bookingServiceRepository) UpsertAvailabilityRule(ctx context.Context, rule *domain.AvailabilityRule) error {
	if rule.ID == "" {
		rule.ID = domain.NewID(domain.PrefixBookingAvailRule)
	}
	return r.db.WithContext(ctx).Create(rule).Error
}

func (r *bookingServiceRepository) UpsertAvailabilityException(ctx context.Context, exc *domain.AvailabilityException) error {
	if exc.ID == "" {
		exc.ID = domain.NewID(domain.PrefixBookingAvailExc)
	}
	return r.db.WithContext(ctx).Create(exc).Error
}

func (r *bookingServiceRepository) GetDurationStat(ctx context.Context, resourceID, serviceID string) (*domain.DurationStat, error) {
	var s domain.DurationStat
	err := r.db.WithContext(ctx).Where("resource_id = ? AND service_id = ?", resourceID, serviceID).First(&s).Error
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *bookingServiceRepository) UpsertDurationStat(ctx context.Context, stat *domain.DurationStat) error {
	return r.db.WithContext(ctx).Save(stat).Error
}

func (r *bookingServiceRepository) GetShopIDByAdminID(ctx context.Context, adminID string) (string, error) {
	var shopID string
	err := r.db.WithContext(ctx).Raw(
		`SELECT id FROM shop_details WHERE admin_id = $1 AND deleted_at IS NULL LIMIT 1`, adminID,
	).Scan(&shopID).Error
	if err != nil {
		return "", err
	}
	if shopID == "" {
		return "", gorm.ErrRecordNotFound
	}
	return shopID, nil
}

func (r *bookingServiceRepository) GetCategoryIDBySubCategory(ctx context.Context, subCategoryID string) (string, error) {
	var categoryID string
	err := r.db.WithContext(ctx).Raw(
		`SELECT category_id FROM sub_categories WHERE id = $1 LIMIT 1`, subCategoryID,
	).Scan(&categoryID).Error
	return categoryID, err
}

func (r *bookingServiceRepository) ListShopSubCategories(ctx context.Context, shopID string) ([]domain.SubCategoryLite, error) {
	var out []domain.SubCategoryLite
	err := r.db.WithContext(ctx).Raw(
		`SELECT DISTINCT
		        sc.id,
		        sc.name,
		        COALESCE(sc.image_url, '') AS image_url,
		        sc.category_id,
		        c.name  AS category_name,
		        sc.department_id,
		        d.name  AS department_name,
		        d.sort_order AS dept_sort,
		        c.sort_order AS cat_sort,
		        sc.sort_order AS sub_sort
		 FROM shop_departments sd
		 JOIN sub_categories sc ON sc.id = sd.sub_category_id
		 JOIN departments     d  ON d.id = sc.department_id
		 JOIN categories      c  ON c.id = sc.category_id
		 WHERE sd.shop_id = $1
		 ORDER BY dept_sort ASC, department_name ASC,
		          cat_sort ASC, category_name ASC,
		          sub_sort ASC, sc.name ASC`, shopID,
	).Scan(&out).Error
	return out, err
}

// ── Bookings + events ───────────────────────────────────────────────────────

type bookingRepository struct {
	db *gorm.DB
}

func NewBookingRepository(db *gorm.DB) repointerfaces.BookingRepository {
	return &bookingRepository{db: db}
}

// pgCode returns the SQLSTATE of a Postgres error, or "" if err is not one.
// createRetries is how many times a booking insert is attempted when Postgres
// aborts it as a deadlock victim.
const createRetries = 8

func pgCode(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func (r *bookingRepository) CreateBooking(ctx context.Context, b *domain.Booking) error {
	if b.ID == "" {
		b.ID = domain.NewID(domain.PrefixBooking)
	}
	// Many customers racing for the same staff member's time can make Postgres
	// pick one of the inserts as a deadlock victim (40P01), or abort one for a
	// serialization conflict (40001). Nothing was written, so the insert is
	// simply tried again; by then the winner's row is there and the retry gets a
	// clean "overlap" (slot taken) or succeeds. Without this those customers got
	// a server error for a time that was still free.
	var err error
	for attempt := 0; attempt < createRetries; attempt++ {
		err = r.insertBooking(ctx, b)
		if code := pgCode(err); code != "40P01" && code != "40001" {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt+1) * time.Duration(5+rand.Intn(20)) * time.Millisecond):
		}
	}
	switch pgCode(err) {
	case "23P01": // exclusion_violation → resource/time overlap
		return repointerfaces.ErrBookingOverlap{Err: err}
	case "23505": // unique_violation → duplicate code or queue token
		return repointerfaces.ErrBookingDuplicate{Err: err}
	}
	return err
}

// insertBooking writes the booking. For a booking on a staff member it first
// takes a Postgres advisory lock named after that staff member (held only until
// the insert commits), so customers racing for the same person's time queue up
// one behind the other instead of fighting over the same index range, which is
// what produced the deadlocks. Bookings for different staff members never wait
// for each other. The exclusion constraint stays the real guard; the lock only
// orders the attempts.
func (r *bookingRepository) insertBooking(ctx context.Context, b *domain.Booking) error {
	if b.ResourceID == nil || *b.ResourceID == "" {
		return r.db.WithContext(ctx).Create(b).Error
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext(?))`, "booking:"+*b.ResourceID).Error; err != nil {
			return err
		}
		return tx.Create(b).Error
	})
}

func (r *bookingRepository) GetBookingByID(ctx context.Context, id string) (*domain.Booking, error) {
	var b domain.Booking
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&b).Error; err != nil {
		return nil, err
	}
	return &b, nil
}

func (r *bookingRepository) GetBookingByCode(ctx context.Context, code string) (*domain.Booking, error) {
	var b domain.Booking
	if err := r.db.WithContext(ctx).Where("code = ?", code).First(&b).Error; err != nil {
		return nil, err
	}
	return &b, nil
}

func (r *bookingRepository) ListBookingsByShopDate(ctx context.Context, shopID string, from, to time.Time) ([]domain.Booking, error) {
	var out []domain.Booking
	if err := r.db.WithContext(ctx).
		Where("shop_id = ? AND ((start_at >= ? AND start_at < ?) OR (queue_date >= ? AND queue_date < ?))",
			shopID, from, to, from.Format("2006-01-02"), to.Format("2006-01-02")).
		Order("start_at ASC NULLS LAST, token_number ASC NULLS LAST").
		Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (r *bookingRepository) ListActiveByResource(ctx context.Context, resourceID string, from, to time.Time) ([]domain.Booking, error) {
	var out []domain.Booking
	active := []domain.BookingStatus{domain.BookingRequested, domain.BookingConfirmed, domain.BookingCheckedIn, domain.BookingInService}
	if err := r.db.WithContext(ctx).
		Where("resource_id = ? AND status IN ? AND start_at >= ? AND start_at < ?", resourceID, active, from, to).
		Order("start_at ASC").
		Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (r *bookingRepository) UpdateBookingStatus(ctx context.Context, b *domain.Booking, event *domain.BookingEvent) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := updateVersioned(tx, b); err != nil {
			if pgCode(err) == "23P01" { // rescheduled into a taken slot
				return repointerfaces.ErrBookingOverlap{Err: err}
			}
			return err
		}
		if event != nil {
			if event.ID == "" {
				event.ID = domain.NewID(domain.PrefixBookingEvent)
			}
			if err := tx.Create(event).Error; err != nil {
				b.Version--
				return err
			}
		}
		return nil
	})
}

func (r *bookingRepository) CountActiveForCustomer(ctx context.Context, shopID, customerID string) (int64, error) {
	var count int64
	// Only bookings that still lie ahead count toward the per-shop limit.
	// A REQUESTED/CONFIRMED booking whose time has passed (e.g. a request the
	// seller never answered) used to count forever and permanently block the
	// customer from booking at that shop again. In-progress ones
	// (CHECKED_IN / IN_SERVICE) always count.
	now := time.Now().UTC()
	inProgress := []domain.BookingStatus{domain.BookingCheckedIn, domain.BookingInService}
	upcoming := []domain.BookingStatus{domain.BookingRequested, domain.BookingConfirmed}
	err := r.db.WithContext(ctx).Model(&domain.Booking{}).
		Where("shop_id = ? AND customer_id = ?", shopID, customerID).
		Where(
			"status IN ? OR (status IN ? AND (end_at > ? OR (end_at IS NULL AND (start_at > ? OR queue_date >= ?))))",
			inProgress, upcoming, now, now, now.AddDate(0, 0, -1).Format("2006-01-02"),
		).
		Count(&count).Error
	return count, err
}

func (r *bookingRepository) NextTokenNumber(ctx context.Context, shopID string, queueDate time.Time) (int, error) {
	var max *int
	err := r.db.WithContext(ctx).Model(&domain.Booking{}).
		Where("shop_id = ? AND queue_date = ?", shopID, queueDate.Format("2006-01-02")).
		Select("MAX(token_number)").Scan(&max).Error
	if err != nil {
		return 0, err
	}
	if max == nil {
		return 1, nil
	}
	return *max + 1, nil
}

func (r *bookingRepository) CodeExists(ctx context.Context, code string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&domain.Booking{}).Where("code = ?", code).Count(&count).Error
	return count > 0, err
}

func (r *bookingRepository) AppendEvent(ctx context.Context, e *domain.BookingEvent) error {
	if e.ID == "" {
		e.ID = domain.NewID(domain.PrefixBookingEvent)
	}
	return r.db.WithContext(ctx).Create(e).Error
}

func (r *bookingRepository) ListEvents(ctx context.Context, bookingID string) ([]domain.BookingEvent, error) {
	var out []domain.BookingEvent
	if err := r.db.WithContext(ctx).Where("booking_id = ?", bookingID).Order("at ASC").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (r *bookingRepository) CountInServiceByResource(ctx context.Context, resourceID, excludeID string) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&domain.Booking{}).
		Where("resource_id = ? AND status = ? AND id <> ?", resourceID, domain.BookingInService, excludeID).
		Count(&n).Error
	return n, err
}
