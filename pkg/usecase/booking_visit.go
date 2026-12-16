package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lib/pq"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"gorm.io/gorm"
)

// Walk-in start, provider reassignment, visit summary and customer feedback.
// All additive: none of this changes how slots are offered or booked.

var (
	// ErrInvalidInput marks a request that failed validation (HTTP 400).
	ErrInvalidInput = errors.New("invalid input")
	// ErrNotCompleted is returned when a visit or feedback is attempted on a
	// booking whose service is not done yet.
	ErrNotCompleted = errors.New("the service is not marked done yet")
	// ErrFeedbackExists is returned on a second feedback submission.
	ErrFeedbackExists = errors.New("feedback has already been submitted")
	// ErrFeedbackClosed is returned when the feedback window has passed.
	ErrFeedbackClosed = errors.New("feedback for this visit is closed")
)

const (
	defaultWalkInName   = "Walk-in"
	maxVisitLines       = 30
	maxVisitLineName    = 80
	maxVisitAmountMinor = int64(100_000_000_00) // ₹10 crore — guards against typos/overflow
	maxNoteLen          = 1000
	maxFeedbackTags     = 8
	maxFeedbackTagLen   = 40
	feedbackWindow      = 30 * 24 * time.Hour
)

func invalid(msg string) error { return fmt.Errorf("%w: %s", ErrInvalidInput, msg) }

func (uc *bookingUseCase) StartWalkIn(ctx context.Context, in ucinterfaces.StartWalkInInput) (*domain.Booking, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = defaultWalkInName
	}
	if utf8.RuneCountInString(name) > 100 {
		return nil, invalid("name is too long")
	}
	phone := strings.TrimSpace(in.Phone)
	if len(phone) > 20 {
		return nil, invalid("phone is too long")
	}

	svcScope := ""
	if len(in.ServiceIDs) == 1 {
		svcScope = in.ServiceIDs[0]
	}
	cfg, err := uc.config.Resolve(ctx, ucinterfaces.ConfigScope{CategoryID: uc.categoryForService(ctx, svcScope), ShopID: in.ShopID, ServiceID: svcScope})
	if err != nil {
		return nil, err
	}
	// No booking.enabled check: that switch controls customer self-booking.
	// A seller serving someone at the counter is never blocked by it.

	var svcs []domain.BookingService
	if len(in.ServiceIDs) > 0 {
		svcs, err = uc.loadServices(ctx, in.ShopID, in.ServiceIDs)
		if err != nil {
			return nil, invalid(err.Error())
		}
	}

	resourceID, err := uc.resolveWalkInResource(ctx, in.ShopID, in.ResourceID)
	if err != nil {
		return nil, err
	}

	location := loc(cfg)
	now := uc.clock.Now()
	local := now.In(location)
	queueDate := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)

	serviceIDs := pq.StringArray{} // column is NOT NULL: never send a nil array
	for _, s := range svcs {
		serviceIDs = append(serviceIDs, s.ID)
	}

	code, err := uc.uniqueCode(ctx)
	if err != nil {
		return nil, err
	}
	b := &domain.Booking{
		Code:                 code,
		ShopID:               in.ShopID,
		ServiceIDs:           serviceIDs,
		ResourceID:           resourceID,
		Mode:                 domain.BookingModeSlot,
		CustomerName:         name,
		CustomerPhone:        phone,
		Source:               domain.BookingSourceWalkIn,
		Status:               domain.BookingInService,
		QueueDate:            &queueDate,
		CheckInAt:            &now,
		ActualStart:          &now,
		PriceDisplayCurrency: "INR",
	}
	if in.Queue {
		// Waiting, not being served: checked in, no service start yet. The
		// seller starts them later from the queue (CHECKED_IN → IN_SERVICE).
		b.Status = domain.BookingCheckedIn
		b.ActualStart = nil
	}
	if len(svcs) > 0 {
		rid := ""
		if resourceID != nil {
			rid = *resourceID
		}
		b.PlannedDurationMin = int(uc.plannedDuration(ctx, cfg, rid, svcs) / time.Minute)
		for _, s := range svcs {
			b.PriceDisplayAmountMinor += s.PriceDisplayAmountMinor
		}
	}
	// start_at/end_at stay NULL, so the no-overlap constraint never applies:
	// a walk-in can never collide with, move or block a booked slot.
	if err := uc.createBookingFreshCode(ctx, b); err != nil {
		return nil, err
	}
	_ = uc.appendCreatedEvent(ctx, b, domain.BookingSourceWalkIn)
	return b, nil
}

// resolveWalkInResource validates the chosen provider, or picks the shop's
// only active provider when none is given. Returns nil when the shop has no
// providers or several and none was chosen.
func (uc *bookingUseCase) resolveWalkInResource(ctx context.Context, shopID, resourceID string) (*string, error) {
	if resourceID != "" {
		r, err := uc.activeShopResource(ctx, shopID, resourceID)
		if err != nil {
			return nil, err
		}
		return &r.ID, nil
	}
	all, err := uc.services.ListResourcesByShop(ctx, shopID, true)
	if err != nil {
		return nil, err
	}
	if len(all) == 1 {
		id := all[0].ID
		return &id, nil
	}
	return nil, nil
}

func (uc *bookingUseCase) activeShopResource(ctx context.Context, shopID, resourceID string) (*domain.BookingResource, error) {
	r, err := uc.services.GetResource(ctx, resourceID)
	if err != nil || r == nil || r.ShopID != shopID || !r.Active {
		return nil, ErrNoResource
	}
	return r, nil
}

func (uc *bookingUseCase) AssignResource(ctx context.Context, shopID, bookingID, resourceID string) (*domain.Booking, error) {
	if strings.TrimSpace(resourceID) == "" {
		return nil, invalid("resource_id is required")
	}
	b, err := uc.bookings.GetBookingByID(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.ShopID != shopID {
		return nil, ErrBookingForbidden
	}
	if !b.Status.IsActive() {
		return nil, ErrInvalidTransition
	}
	if _, err := uc.activeShopResource(ctx, shopID, resourceID); err != nil {
		return nil, err
	}
	if b.ResourceID != nil && *b.ResourceID == resourceID {
		return b, nil
	}
	from := ""
	if b.ResourceID != nil {
		from = *b.ResourceID
	}
	payload, _ := json.Marshal(map[string]any{"from": from, "to": resourceID})
	event := &domain.BookingEvent{BookingID: b.ID, Type: "RESOURCE_CHANGED", Actor: domain.ActorSeller, Payload: payload}
	if err := uc.bookings.UpdateBookingResource(ctx, b.ID, resourceID, event); err != nil {
		var overlap repointerfaces.ErrBookingOverlap
		if errors.As(err, &overlap) {
			return nil, ErrSlotTaken
		}
		return nil, err
	}
	uc.avail.invalidate(b.ShopID)
	rid := resourceID
	b.ResourceID = &rid
	b.AnyResource = false
	return b, nil
}

func (uc *bookingUseCase) GetVisit(ctx context.Context, shopID, bookingID string) (*ucinterfaces.VisitDetail, error) {
	b, err := uc.bookings.GetBookingByID(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.ShopID != shopID {
		return nil, ErrBookingForbidden
	}
	v, err := uc.bookings.GetVisit(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	f, err := uc.bookings.GetFeedback(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	return &ucinterfaces.VisitDetail{Visit: v, Feedback: f}, nil
}

func (uc *bookingUseCase) SaveVisit(ctx context.Context, shopID, bookingID string, in ucinterfaces.SaveVisitInput) (*domain.BookingVisit, error) {
	b, err := uc.bookings.GetBookingByID(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.ShopID != shopID {
		return nil, ErrBookingForbidden
	}
	if b.Status != domain.BookingCompleted {
		return nil, ErrNotCompleted
	}

	if len(in.Lines) > maxVisitLines {
		return nil, invalid("too many bill items")
	}
	lines := make([]domain.VisitLine, 0, len(in.Lines))
	var sum int64
	for _, l := range in.Lines {
		name := strings.TrimSpace(l.Name)
		if name == "" {
			return nil, invalid("every bill item needs a name")
		}
		if utf8.RuneCountInString(name) > maxVisitLineName {
			return nil, invalid("bill item name is too long")
		}
		if l.AmountMinor < 0 || l.AmountMinor > maxVisitAmountMinor {
			return nil, invalid("bill item amount is out of range")
		}
		sum += l.AmountMinor
		lines = append(lines, domain.VisitLine{Name: name, AmountMinor: l.AmountMinor})
	}
	if in.DiscountMinor < 0 || in.DiscountMinor > sum {
		return nil, invalid("discount cannot be more than the bill")
	}

	var method *string
	switch m := strings.ToUpper(strings.TrimSpace(in.PaymentMethod)); m {
	case "":
	case "CASH", "UPI", "CARD":
		method = &m
	default:
		return nil, invalid("payment method must be cash, UPI or card")
	}

	note := strings.TrimSpace(in.PrivateNote)
	if utf8.RuneCountInString(note) > maxNoteLen {
		return nil, invalid("note is too long")
	}

	var rebook *int
	if in.RebookAfterDays != 0 {
		if in.RebookAfterDays < 1 || in.RebookAfterDays > 365 {
			return nil, invalid("rebook reminder must be between 1 and 365 days")
		}
		d := in.RebookAfterDays
		rebook = &d
	}

	raw, err := json.Marshal(lines)
	if err != nil {
		return nil, err
	}
	v := &domain.BookingVisit{
		BookingID:       b.ID,
		ShopID:          b.ShopID,
		Lines:           raw,
		DiscountMinor:   in.DiscountMinor,
		TotalMinor:      sum - in.DiscountMinor,
		PaymentMethod:   method,
		PrivateNote:     note,
		RebookAfterDays: rebook,
	}
	if err := uc.bookings.UpsertVisit(ctx, v); err != nil {
		return nil, err
	}
	return v, nil
}

func (uc *bookingUseCase) GetFeedbackPage(ctx context.Context, code string) (*ucinterfaces.FeedbackPage, error) {
	b, err := uc.bookings.GetBookingByCode(ctx, code)
	if err != nil {
		return nil, err
	}
	p := &ucinterfaces.FeedbackPage{
		Code:         b.Code,
		Status:       string(b.Status),
		CustomerName: b.CustomerName,
		CompletedAt:  b.ActualEnd,
		Services:     uc.serviceNames(ctx, b.ServiceIDs),
	}
	if p.CustomerName == defaultWalkInName {
		p.CustomerName = ""
	}
	if name, err := uc.services.GetShopName(ctx, b.ShopID); err == nil {
		p.ShopName = name
	}
	if b.ResourceID != nil {
		if r, err := uc.services.GetResource(ctx, *b.ResourceID); err == nil && r != nil && r.Name != "Default" {
			p.ProviderName = r.Name
		}
	}
	f, err := uc.bookings.GetFeedback(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	if f != nil {
		p.Submitted = true
		p.Rating = f.Rating
	}
	p.Eligible = !p.Submitted && uc.feedbackOpen(b) == nil
	return p, nil
}

func (uc *bookingUseCase) SubmitFeedback(ctx context.Context, code string, in ucinterfaces.SubmitFeedbackInput) (*domain.BookingFeedback, error) {
	if in.Rating < 1 || in.Rating > 5 {
		return nil, invalid("rating must be between 1 and 5")
	}
	if len(in.Tags) > maxFeedbackTags {
		return nil, invalid("too many tags")
	}
	tags := pq.StringArray{}
	seen := map[string]bool{}
	for _, t := range in.Tags {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		if utf8.RuneCountInString(t) > maxFeedbackTagLen {
			return nil, invalid("tag is too long")
		}
		seen[t] = true
		tags = append(tags, t)
	}
	comment := strings.TrimSpace(in.Comment)
	if utf8.RuneCountInString(comment) > maxNoteLen {
		return nil, invalid("comment is too long")
	}

	b, err := uc.bookings.GetBookingByCode(ctx, code)
	if err != nil {
		return nil, err
	}
	if err := uc.feedbackOpen(b); err != nil {
		return nil, err
	}
	f := &domain.BookingFeedback{
		BookingID:  b.ID,
		ShopID:     b.ShopID,
		ResourceID: b.ResourceID,
		Rating:     in.Rating,
		Tags:       tags,
		Comment:    comment,
	}
	if err := uc.bookings.CreateFeedback(ctx, f); err != nil {
		var dup repointerfaces.ErrBookingDuplicate
		if errors.As(err, &dup) {
			return nil, ErrFeedbackExists
		}
		return nil, err
	}
	return f, nil
}

// feedbackOpen reports whether a booking can still receive feedback.
func (uc *bookingUseCase) feedbackOpen(b *domain.Booking) error {
	if b.Status != domain.BookingCompleted {
		return ErrNotCompleted
	}
	if b.ActualEnd != nil && uc.clock.Now().Sub(*b.ActualEnd) > feedbackWindow {
		return ErrFeedbackClosed
	}
	return nil
}

// serviceNames joins the names of a booking's services, best-effort (inactive
// services still show their name).
func (uc *bookingUseCase) serviceNames(ctx context.Context, ids []string) string {
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		if s, err := uc.services.GetService(ctx, id); err == nil && s != nil && s.Name != "" {
			names = append(names, s.Name)
		}
	}
	return strings.Join(names, ", ")
}

// maxPastVisits is how many earlier visits the booking detail lists.
const maxPastVisits = 5

func (uc *bookingUseCase) CustomerHistory(ctx context.Context, shopID, bookingID string) (*ucinterfaces.CustomerHistory, error) {
	b, err := uc.bookings.GetBookingByID(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.ShopID != shopID {
		return nil, ErrBookingForbidden
	}
	stats, err := uc.bookings.CustomerVisitHistory(ctx, shopID, b.CustomerID, b.CustomerPhone, b.ID, maxPastVisits)
	if err != nil {
		return nil, err
	}
	out := &ucinterfaces.CustomerHistory{
		VisitNumber:   int(stats.Completed) + 1,
		CustomerSince: &b.CreatedAt,
		PastVisits:    []ucinterfaces.PastVisit{},
	}
	if stats.FirstSeen != nil && stats.FirstSeen.Before(b.CreatedAt) {
		out.CustomerSince = stats.FirstSeen
	}
	names := map[string]string{}
	for _, row := range stats.Recent {
		name := ""
		if len(row.ServiceIDs) > 0 {
			id := row.ServiceIDs[0]
			if n, ok := names[id]; ok {
				name = n
			} else {
				// A removed service just shows no name.
				if svc, err := uc.services.GetService(ctx, id); err == nil && svc != nil {
					name = svc.Name
				}
				names[id] = name
			}
		}
		out.PastVisits = append(out.PastVisits, ucinterfaces.PastVisit{
			BookingID: row.BookingID, ServiceName: name, At: row.At, PriceMinor: row.PriceMinor,
		})
	}
	return out, nil
}

const (
	maxBlockReasonLen = 200
	maxBlockSpan      = 24 * time.Hour
)

func (uc *bookingUseCase) CreateBlock(ctx context.Context, shopID string, in ucinterfaces.CreateBlockInput) (*domain.BookingBlock, error) {
	reason := strings.TrimSpace(in.Reason)
	if in.Start.IsZero() || !in.End.After(in.Start) || in.End.Sub(in.Start) > maxBlockSpan ||
		len([]rune(reason)) > maxBlockReasonLen || !in.End.After(uc.clock.Now()) {
		return nil, ErrInvalidInput
	}
	var resourceID *string
	if in.ResourceID != "" {
		res, err := uc.services.GetResource(ctx, in.ResourceID)
		if err != nil {
			return nil, err
		}
		if res.ShopID != shopID {
			return nil, ErrInvalidInput
		}
		id := res.ID
		resourceID = &id
	}
	n, err := uc.bookings.CountActiveBookingsOverlapping(ctx, shopID, in.Start, in.End)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, ErrBlockHasBookings
	}
	b := &domain.BookingBlock{ShopID: shopID, ResourceID: resourceID, StartAt: in.Start.UTC(), EndAt: in.End.UTC(), Reason: reason}
	if err := uc.bookings.CreateBlock(ctx, b); err != nil {
		return nil, err
	}
	uc.avail.invalidate(shopID)
	return b, nil
}

func (uc *bookingUseCase) DeleteBlock(ctx context.Context, shopID, blockID string) error {
	ok, err := uc.bookings.DeleteBlock(ctx, shopID, blockID)
	if err != nil {
		return err
	}
	if !ok {
		return gorm.ErrRecordNotFound
	}
	uc.avail.invalidate(shopID)
	return nil
}

func (uc *bookingUseCase) ListBlocks(ctx context.Context, shopID string, from, to time.Time) ([]domain.BookingBlock, error) {
	return uc.bookings.ListBlocks(ctx, shopID, "", from, to)
}
