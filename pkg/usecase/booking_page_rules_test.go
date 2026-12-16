package usecase

import (
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
)

// What the customer booking page relies on the server for: working hours with
// a lunch break, the lead time, and the booking window.

func TestSlots_BreakIsNeverOffered(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.svc.rules = []domain.AvailabilityRule{{
		Scope: "SHOP", Weekday: int(time.Tuesday), OpenTime: "09:00", CloseTime: "18:00",
		Breaks: []byte(`[{"start":"13:00","end":"14:00"}]`),
	}}
	got := s.slots("cut", "ravi")
	if len(got) == 0 {
		t.Fatal("expected slots outside the break")
	}
	for _, sl := range got {
		if sl.Start.Before(at(14, 0)) && sl.End.After(at(13, 0)) {
			t.Errorf("slot %s-%s overlaps the 13:00-14:00 break", sl.Start.In(ist).Format("15:04"), sl.End.In(ist).Format("15:04"))
		}
	}
	if !hasStart(got, at(12, 30)) {
		t.Error("a 30-minute slot ending exactly when the break starts must be offered")
	}
	if !hasStart(got, at(14, 0)) {
		t.Error("the first slot after the break must be offered")
	}
	if hasStart(got, at(12, 45)) || hasStart(got, at(13, 30)) {
		t.Error("a slot running into the break must not be offered")
	}
}

func TestSlots_LeadTimeHidesTheNextHour(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["booking.minLeadMin"] = 60
	s.at(time.Date(2030, 6, 4, 10, 0, 0, 0, ist)) // it is 10:00 on the day itself
	got := s.slots("cut", "ravi")
	if hasStart(got, at(10, 30)) || hasStart(got, at(10, 45)) {
		t.Error("nothing starting inside the next hour may be offered")
	}
	if !hasStart(got, at(11, 0)) {
		t.Error("a slot exactly one lead time away must be offered")
	}
}

func TestSlots_OnlyInsideTheBookingWindow(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["booking.maxAdvanceDays"] = 0 // the test day is a day ahead of "now"
	if got := s.slots("cut", "ravi"); len(got) != 0 {
		t.Errorf("a day beyond the booking window must offer nothing, got %d slots", len(got))
	}
	s.cfg["booking.maxAdvanceDays"] = 7
	if got := s.slots("cut", "ravi"); len(got) == 0 {
		t.Error("a day inside the window must offer slots")
	}
}
