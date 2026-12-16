package usecase

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/service/enquirymode"
)

func flaggedFood() *enquirymode.Resolver {
	return enquirymode.NewWithLoader(func(context.Context) (enquirymode.Flags, error) {
		return enquirymode.Flags{
			Departments:   map[string]string{"dept_food": enquirymode.StoredAvailabilityOnly},
			Categories:    map[string]string{},
			SubCategories: map[string]string{},
		}, nil
	}, time.Minute)
}

// One shop selling food and non-food: each item follows its own taxonomy.
func TestWithEnquiryMode_MixedShopDecidesPerItem(t *testing.T) {
	items := []response.ProductItems{
		{ID: "pizza", DepartmentID: "dept_food", CategoryID: "c1", SubCategoryID: "s1"},
		{ID: "phone", DepartmentID: "dept_electronics", CategoryID: "c2", SubCategoryID: "s2"},
		{ID: "burger", DepartmentID: "dept_food", CategoryID: "c3", SubCategoryID: "s3"},
	}
	got := withEnquiryMode(context.Background(), flaggedFood(), items)
	want := map[string]string{"pizza": "availability", "phone": "negotiation", "burger": "availability"}
	for _, it := range got {
		if it.EnquiryMode != want[it.ID] {
			t.Errorf("%s: mode %q, want %q", it.ID, it.EnquiryMode, want[it.ID])
		}
	}
}

func TestWithEnquiryMode_NoResolverMeansNegotiationEverywhere(t *testing.T) {
	got := withEnquiryMode(context.Background(), nil, []response.ProductItems{{ID: "a", DepartmentID: "dept_food"}})
	if got[0].EnquiryMode != "negotiation" {
		t.Errorf("mode %q", got[0].EnquiryMode)
	}
	if len(withEnquiryMode(context.Background(), nil, nil)) != 0 {
		t.Error("empty in, empty out")
	}
}

func TestNewEnquiryResolver_NilDatabase(t *testing.T) {
	if newEnquiryResolver(nil) != nil {
		t.Error("no database means no resolver (negotiation everywhere)")
	}
}

func TestWithPublicEnquiryMode_PerItemAndNeverLeaksIDs(t *testing.T) {
	items := []response.PublicProduct{
		{ID: "pizza", DepartmentID: "dept_food"},
		{ID: "phone", DepartmentID: "dept_electronics"},
	}
	got := withPublicEnquiryMode(context.Background(), flaggedFood(), items)
	if got[0].EnquiryMode != "availability" || got[1].EnquiryMode != "negotiation" {
		t.Errorf("modes: %q, %q", got[0].EnquiryMode, got[1].EnquiryMode)
	}
	raw, _ := json.Marshal(got[0])
	for _, hidden := range []string{"dept_food", "department_id", "category_id", "sub_category_id"} {
		if strings.Contains(string(raw), hidden) {
			t.Errorf("public JSON leaks %q: %s", hidden, raw)
		}
	}
	if !strings.Contains(string(raw), `"enquiry_mode":"availability"`) {
		t.Errorf("public JSON lacks enquiry_mode: %s", raw)
	}
}
