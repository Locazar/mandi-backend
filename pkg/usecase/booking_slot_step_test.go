package usecase

import (
	"testing"

	"github.com/rohit221990/mandi-backend/pkg/domain"
)

func gapBetween(starts []int64) int64 {
	if len(starts) < 2 {
		return 0
	}
	return starts[1] - starts[0]
}

func startsOf(s *rulesShop, svc string) []int64 {
	var out []int64
	for _, sl := range s.slots(svc, "ravi") {
		out = append(out, sl.Start.Unix()/60)
	}
	return out
}

// A seller who sets a service's slot gap gets exactly that gap between start
// times; a service without one keeps the shop default.
func TestSlotStep_SellerChoiceOnServiceIsUsed(t *testing.T) {
	plain := svcDef("cut", 30)
	spaced := svcDef("colour", 30)
	spaced.SlotStepMin = 60
	s := newRulesShop([]domain.BookingService{plain, spaced}, staffDef("ravi"))

	def := gapBetween(startsOf(s, "cut"))
	if got := gapBetween(startsOf(s, "colour")); got != 60 {
		t.Fatalf("service gap: want 60 min, got %d (default is %d)", got, def)
	}
	if def == 60 {
		t.Fatalf("default must differ from the chosen gap for this test to mean anything")
	}
}

func TestValidateSlotStep(t *testing.T) {
	for _, ok := range []int{0, 5, 15, 30, 60, 120, 240} {
		if err := ValidateSlotStep(ok); err != nil {
			t.Errorf("%d should be accepted: %v", ok, err)
		}
	}
	for _, bad := range []int{-1, 1, 4, 241, 1000} {
		if err := ValidateSlotStep(bad); err == nil {
			t.Errorf("%d should be rejected", bad)
		}
	}
}

func TestServiceSlotStep_LargestWinsAndZeroIsUnset(t *testing.T) {
	if got := serviceSlotStep([]domain.BookingService{{}, {}}); got != 0 {
		t.Fatalf("unset: want 0, got %d", got)
	}
	if got := serviceSlotStep([]domain.BookingService{{SlotStepMin: 30}, {SlotStepMin: 60}, {}}); got != 60 {
		t.Fatalf("want 60, got %d", got)
	}
}
