package routes

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	handlerInterface "github.com/rohit221990/mandi-backend/pkg/api/handler/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/config"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	aiservice "github.com/rohit221990/mandi-backend/pkg/service/ai"
	usecaseInterface "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// These tests guard the rule "sellers and customers are never blocked, and
// only Locazar staff reach admin-portal-only routes". They build the real
// /api/admin route tree with the real access checks and the real shop-update
// handler. Only token decoding and storage are faked: the route handlers run
// with no use cases behind them, so a request that gets past the access
// checks ends in a recovered panic (500) or a validation error (400) — never
// a 401/403/404.

const (
	sellerID     = "adm_seller"
	sellerShopID = "shp_seller"
	otherShopID  = "shp_other"
	staffID      = "adm_staff"
	supportID    = "adm_support"
	sellerTag    = "seller"
	blankTag     = "blank"
	staffTag     = "staff"
	supportTag   = "support"
)

// accessAdminUC fakes only what the access checks and the shop update need.
type accessAdminUC struct {
	usecaseInterface.AdminUseCase
	updated map[string]interface{}
}

func (u *accessAdminUC) DecodeTokenData(token string) string {
	switch strings.TrimPrefix(token, "Bearer ") {
	case sellerTag:
		return sellerID
	case blankTag:
		return "adm_blank"
	case staffTag:
		return staffID
	case supportTag:
		return supportID
	case "customer":
		return "usr_customer"
	case "guest":
		return "guest_abc"
	}
	return ""
}

func (u *accessAdminUC) GetAdminByID(_ context.Context, id string) (domain.Admin, error) {
	switch id {
	case sellerID:
		return domain.Admin{ID: id, Role: domain.AdminRoleSeller, Mobile: "9876543210"}, nil
	case "adm_blank":
		return domain.Admin{ID: id, Role: "", Mobile: "+91 98765 43210"}, nil
	case staffID:
		return domain.Admin{ID: id, Role: domain.AdminRoleSuperAdmin}, nil
	case supportID:
		return domain.Admin{ID: id, Role: domain.AdminRoleSupportStaff}, nil
	}
	return domain.Admin{}, nil
}

func (u *accessAdminUC) GetPermissionsForRole(_ context.Context, role string) ([]domain.RolePermissionGrant, error) {
	if role == string(domain.AdminRoleSupportStaff) {
		return []domain.RolePermissionGrant{{PermissionKey: domain.PermCanManageAdmins, AccessLevel: domain.AccessLevelRead}}, nil
	}
	return nil, nil
}

func (u *accessAdminUC) GetShopByID(_ context.Context, shopID string) (domain.ShopDetails, error) {
	switch shopID {
	case sellerShopID:
		return domain.ShopDetails{ID: shopID, AdminID: "adm_blank"}, nil
	case otherShopID:
		return domain.ShopDetails{ID: shopID, AdminID: "adm_someone_else"}, nil
	}
	return domain.ShopDetails{}, nil
}

// Records for the ownership tests. Both seller accounts used by these tests
// ("adm_blank" and "adm_seller") count as owners of the seller's records.
// item_mine was created by the seller; item_shop_only has no creator but sits
// in the seller's shop (older rows); item_other belongs to someone else.
func (u *accessAdminUC) ResourceOwners(_ context.Context, kind domain.OwnedResource, id string) ([]string, bool, error) {
	switch kind {
	case domain.OwnedShop:
		switch id {
		case sellerShopID:
			return []string{"adm_blank", sellerID}, true, nil
		case otherShopID:
			return []string{"adm_someone_else"}, true, nil
		}
	case domain.OwnedProductItem:
		switch id {
		case "item_mine":
			return []string{"adm_blank", sellerID}, true, nil
		case "item_shop_only":
			return []string{sellerID, "adm_blank"}, true, nil
		case "item_other":
			return []string{"adm_someone_else", "adm_someone_else"}, true, nil
		}
	case domain.OwnedPromotion:
		switch id {
		case "promo_mine":
			return []string{"adm_blank", sellerID}, true, nil
		case "promo_other":
			return []string{"adm_someone_else"}, true, nil
		}
	}
	return nil, false, nil
}

func (u *accessAdminUC) UpdateShop(_ context.Context, shop map[string]interface{}, _ string) (map[string]interface{}, error) {
	u.updated = shop
	return shop, nil
}

// passMiddleware stands in for token authentication, which is not what these
// tests are about.
type passMiddleware struct{}

func (passMiddleware) AuthenticateUser() gin.HandlerFunc  { return func(c *gin.Context) {} }
func (passMiddleware) AuthenticateAdmin() gin.HandlerFunc { return func(c *gin.Context) {} }
func (passMiddleware) TrimSpaces() gin.HandlerFunc        { return func(c *gin.Context) {} }

type stubOTPHandler struct{}

func (stubOTPHandler) SellerSignUpOtpSend(*gin.Context)   {}
func (stubOTPHandler) SellerSignUpOtpVerify(*gin.Context) {}

func newAccessRouter(t *testing.T) (*gin.Engine, *accessAdminUC) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	uc := &accessAdminUC{}
	adminHandler := handler.NewAdminHandler(uc, nil, nil)

	engine := gin.New()
	engine.Use(gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, _ any) {
		c.AbortWithStatus(http.StatusInternalServerError)
	}))

	var mw handlerInterface.UIHandler = handler.NewUIHandler(nil)
	AdminRoutes(engine.Group("/api/admin"),
		handler.NewAuthHandler(nil, config.Config{}, nil),
		passMiddleware{}, adminHandler,
		handler.NewProductHandler(nil, nil, &aiservice.Client{}, nil),
		handler.NewPaymentHandler(nil),
		handler.NewOrderHandler(nil, nil),
		handler.NewCouponHandler(nil),
		handler.NewOfferHandler(nil, nil, nil),
		handler.NewStockHandler(nil),
		handler.NewBrandHandler(nil),
		handler.NewPromotionHandler(nil),
		handler.NewFcmTokenHandler(nil),
		handler.NewNotificationHandler(nil),
		handler.NewAlertHandler(nil, nil),
		mw,
		handler.NewAlertTemplateHandler(nil, nil),
		handler.NewJobHandler(nil),
		handler.NewJobCategoryHandler(nil),
		handler.NewPlatformUserHandler(nil, nil),
		stubOTPHandler{},
		handler.NewSellerGuideHandler(nil),
		handler.NewInvoiceHandler(nil),
		handler.NewOnboardingNudgeHandler(nil),
		handler.NewCustomerNudgeHandler(nil),
		handler.NewVerificationNotificationHandler(nil),
		handler.NewAppUpdateConfigHandler(),
		handler.NewDistrictNudgeHandler(nil),
		handler.NewSubscriptionExpiryNudgeHandler(nil),
		handler.NewSubscriptionExpiredNudgeHandler(nil),
		handler.NewNotifyCustomerRequestHandler(nil, nil, nil, nil, nil),
		handler.NewShopProductEnquiryHandler(nil),
		handler.NewWARelayHandler(nil, ""),
		handler.NewLeadRequestHandler(nil),
		handler.NewShopActionLogHandler(nil, nil),
		handler.NewCustomerWAHandler(nil),
		handler.NewPosterNudgeAdminHandler(nil),
	)
	return engine, uc
}

func call(engine *gin.Engine, method, path, tag, body string) int {
	if body == "" && method != http.MethodGet && method != http.MethodDelete {
		body = "{}"
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if tag != "" {
		req.Header.Set("Authorization", "Bearer "+tag)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec.Code
}

type route struct{ method, path string }

// Every /api/admin route in this tree that the Flutter or iOS seller app
// calls (current code and git history), with the method it uses.
var sellerAppRoutes = []route{
	{"GET", "/api/admin/banner"},
	{"POST", "/api/admin/category-requests/"},
	{"GET", "/api/admin/category-requests/mine"},
	{"GET", "/api/admin/departments/"},
	{"GET", "/api/admin/departments/d1"},
	{"GET", "/api/admin/departments/d1/categories/"},
	{"GET", "/api/admin/departments/d1/categories/c1/sub-categories/"},
	{"GET", "/api/admin/departments/d1/categories/c1/sub-categories/s1/attributes/"},
	{"GET", "/api/admin/departments/d1/categories/c1/sub-categories/s1/attributes/a1/options/"},
	{"POST", "/api/admin/products/"},
	{"PUT", "/api/admin/products/"},
	{"GET", "/api/admin/products/filters/" + sellerShopID},
	{"GET", "/api/admin/products/p1"},
	{"POST", "/api/admin/items/ai-suggest-listing"},
	{"GET", "/api/admin/items"},
	{"GET", "/api/admin/items/shop/" + sellerShopID},
	{"POST", "/api/admin/items"},
	{"GET", "/api/admin/items/i1"},
	{"PUT", "/api/admin/items/item_mine"},
	{"DELETE", "/api/admin/items/item_mine"},
	{"PATCH", "/api/admin/items/item_mine/stock"},
	{"PUT", "/api/admin/items/item_shop_only"},
	{"DELETE", "/api/admin/items/item_shop_only"},
	{"PATCH", "/api/admin/items/item_shop_only/stock"},
	{"PUT", "/api/admin/promotions/promo_mine?shop_id=" + sellerShopID},
	{"DELETE", "/api/admin/promotions/promo_mine"},
	{"GET", "/api/admin/offers/"},
	{"GET", "/api/admin/offers/active"},
	{"POST", "/api/admin/offers/products_item"},
	{"DELETE", "/api/admin/offers/i1"},
	{"POST", "/api/admin/offers/shop/" + sellerShopID},
	{"GET", "/api/admin/offers/shop/" + sellerShopID},
	{"GET", "/api/admin/advertisement-requests/pricing"},
	{"POST", "/api/admin/advertisement-requests/"},
	{"GET", "/api/admin/advertisement-requests/"},
	{"GET", "/api/admin/advertisement-requests/r1/invoice"},
	{"POST", "/api/admin/advertisement-requests/r1/create-order"},
	{"POST", "/api/admin/advertisement-requests/verify-payment"},
	{"POST", "/api/admin/advertisement-requests/payment-failed"},
	{"POST", "/api/admin/shops/"},
	{"GET", "/api/admin/shops/shop_details"},
	{"POST", "/api/admin/shops/submit-for-review"},
	{"GET", "/api/admin/shops/verify-status"},
	{"POST", "/api/admin/shops/upload-profile-image"},
	{"PUT", "/api/admin/shops/upload-profile-image/" + sellerShopID},
	{"GET", "/api/admin/shops/shop-profile-image/" + sellerShopID},
	{"POST", "/api/admin/shops/business-document/send-otp"},
	{"POST", "/api/admin/shops/business-document/verify-otp"},
	{"POST", "/api/admin/shops/business-document/upload"},
	{"POST", "/api/admin/shops/business-document/verify-pan"},
	{"POST", "/api/admin/shops/business-document/upload-pan-images"},
	{"POST", "/api/admin/shops/address-details/save"},
	{"POST", "/api/admin/shops/phone/send-otp"},
	{"POST", "/api/admin/shops/phone/verify-otp"},
	{"GET", "/api/admin/shops/" + sellerShopID + "/social"},
	{"POST", "/api/admin/identity-document/send-otp"},
	{"POST", "/api/admin/identity-document/verify-otp"},
	{"POST", "/api/admin/fcm/token"},
	{"DELETE", "/api/admin/fcm/token"},
	{"POST", "/api/admin/notify-customer-requests"},
	{"GET", "/api/admin/alerts"},
	{"GET", "/api/admin/promotions/"},
	{"GET", "/api/admin/store-discount"},
	{"GET", "/api/admin/advertisements/"},
	{"GET", "/api/admin/profile?phone=9876543210"},
	{"GET", "/api/admin/shop/time/" + sellerShopID},
	{"POST", "/api/admin/shop/time/" + sellerShopID},
}

// Admin-portal-only routes: a seller or customer account must be refused.
var staffOnlyRoutes = []route{
	{"GET", "/api/admin/dashboard/stats"},
	{"GET", "/api/admin/dashboard/growth"},
	{"GET", "/api/admin/users/"},
	{"PATCH", "/api/admin/users/block"},
	{"POST", "/api/admin/departments/"},
	{"PUT", "/api/admin/departments/d1"},
	{"DELETE", "/api/admin/departments/d1"},
	{"POST", "/api/admin/departments/d1/categories/"},
	{"PUT", "/api/admin/departments/d1/categories/c1"},
	{"POST", "/api/admin/departments/d1/categories/c1/sub-categories/"},
	{"DELETE", "/api/admin/departments/d1/categories/c1/sub-categories/s1"},
	{"POST", "/api/admin/departments/d1/categories/c1/sub-categories/s1/attributes/"},
	{"POST", "/api/admin/departments/d1/categories/c1/sub-categories/s1/attributes/a1/options/"},
	{"POST", "/api/admin/departments/d1/categories/c1/variations/"},
	{"POST", "/api/admin/departments/d1/categories/c1/images/"},
	{"DELETE", "/api/admin/categories/c1"},
	{"DELETE", "/api/admin/sub-categories/s1"},
	{"POST", "/api/admin/brands"},
	{"PUT", "/api/admin/brands/b1"},
	{"DELETE", "/api/admin/brands/b1"},
	{"GET", "/api/admin/orders/all"},
	{"PUT", "/api/admin/orders/"},
	{"GET", "/api/admin/payment-methods/"},
	{"PUT", "/api/admin/payment-methods/"},
	{"GET", "/api/admin/sales/"},
	{"GET", "/api/admin/stocks/"},
	{"PATCH", "/api/admin/stocks/"},
	{"GET", "/api/admin/shop-subscriptions"},
	{"GET", "/api/admin/shops/"},
	{"GET", "/api/admin/shops/search"},
	{"GET", "/api/admin/shops/conflicts"},
	{"GET", "/api/admin/shops/" + otherShopID},
	{"POST", "/api/admin/shops/verify"},
	{"POST", "/api/admin/shops/" + otherShopID + "/approve"},
	{"POST", "/api/admin/shops/" + otherShopID + "/reject"},
	{"POST", "/api/admin/shops/" + otherShopID + "/subscription"},
	{"GET", "/api/admin/alert-templates"},
	{"POST", "/api/admin/alert-templates"},
	{"GET", "/api/admin/jobs/"},
	{"GET", "/api/admin/job-categories/"},
	{"GET", "/api/admin/seller-jobs/"},
	{"PUT", "/api/admin/seller-jobs/j1/active"},
	{"POST", "/api/admin/guide-videos"},
	{"DELETE", "/api/admin/guide-videos"},
	{"POST", "/api/admin/training-videos"},
	{"PUT", "/api/admin/product-upload-guide-videos"},
	{"GET", "/api/admin/badge-counts"},
	{"GET", "/api/admin/notify-customer-requests"},
	{"PATCH", "/api/admin/notify-customer-requests/n1/action"},
	{"GET", "/api/admin/shop-product-enquiries"},
	{"POST", "/api/admin/shop-product-enquiries/e1/notify"},
	{"GET", "/api/admin/wa-chats"},
	{"GET", "/api/admin/lead-requests"},
	{"PATCH", "/api/admin/lead-requests/l1/status"},
	{"GET", "/api/admin/shop/action-logs"},
	// Groups that were already behind RequirePermission, which used to let a
	// blank role straight through.
	{"GET", "/api/admin/platform-users/"},
	{"POST", "/api/admin/roles/"},
	{"GET", "/api/admin/coupons/"},
	{"GET", "/api/admin/config"},
	{"PUT", "/api/admin/config"},
	{"GET", "/api/admin/feature-flags/"},
	{"PUT", "/api/admin/sellers/a1/product-limit"},
}

func TestAdminAccess_SellerAppRoutesStayOpenForSellers(t *testing.T) {
	engine, _ := newAccessRouter(t)
	for _, tag := range []string{sellerTag, blankTag} {
		for _, r := range sellerAppRoutes {
			code := call(engine, r.method, r.path, tag, "")
			switch code {
			case http.StatusUnauthorized, http.StatusForbidden:
				t.Errorf("%s account blocked from seller route %s %s (status %d)", tag, r.method, r.path, code)
			case http.StatusNotFound, http.StatusMovedPermanently, http.StatusTemporaryRedirect, http.StatusMethodNotAllowed:
				t.Errorf("seller route %s %s is not registered as listed (status %d)", r.method, r.path, code)
			}
		}
	}
}

func TestAdminAccess_StaffOnlyRoutesRefuseSellers(t *testing.T) {
	engine, _ := newAccessRouter(t)
	for _, tag := range []string{sellerTag, blankTag} {
		for _, r := range staffOnlyRoutes {
			if code := call(engine, r.method, r.path, tag, ""); code != http.StatusForbidden {
				t.Errorf("%s account reached staff-only route %s %s (status %d, want 403)", tag, r.method, r.path, code)
			}
		}
	}
}

func TestAdminAccess_StaffOnlyRoutesOpenForStaff(t *testing.T) {
	engine, _ := newAccessRouter(t)
	for _, r := range staffOnlyRoutes {
		code := call(engine, r.method, r.path, staffTag, "")
		switch code {
		case http.StatusUnauthorized, http.StatusForbidden:
			t.Errorf("staff blocked from %s %s (status %d)", r.method, r.path, code)
		case http.StatusNotFound, http.StatusMovedPermanently, http.StatusTemporaryRedirect, http.StatusMethodNotAllowed:
			t.Errorf("staff route %s %s is not registered as listed (status %d)", r.method, r.path, code)
		}
	}
}

func TestAdminAccess_StaffStillSeeSellerRoutes(t *testing.T) {
	engine, _ := newAccessRouter(t)
	for _, r := range sellerAppRoutes {
		code := call(engine, r.method, r.path, staffTag, "")
		if code == http.StatusUnauthorized || code == http.StatusForbidden {
			t.Errorf("staff blocked from %s %s (status %d)", r.method, r.path, code)
		}
	}
}

// Custom roles keep working exactly as before: read access lets GETs through
// and refuses writes.
func TestAdminAccess_RolePermissionsUnchangedForStaff(t *testing.T) {
	engine, _ := newAccessRouter(t)
	if code := call(engine, "GET", "/api/admin/platform-users/", supportTag, ""); code == http.StatusForbidden || code == http.StatusUnauthorized {
		t.Errorf("support staff with read access blocked from GET platform-users (status %d)", code)
	}
	if code := call(engine, "POST", "/api/admin/platform-users/", supportTag, ""); code != http.StatusForbidden {
		t.Errorf("support staff with read access reached POST platform-users (status %d, want 403)", code)
	}
}

func TestAdminAccess_NoTokenIsUnauthorized(t *testing.T) {
	engine, _ := newAccessRouter(t)
	if code := call(engine, "GET", "/api/admin/shops/", "", ""); code != http.StatusUnauthorized {
		t.Errorf("request with no token: status %d, want 401", code)
	}
}

func TestAdminAccess_SellerUpdatesOwnShopProfile(t *testing.T) {
	engine, uc := newAccessRouter(t)
	body := `{"shop_name":"New name","latitude":"12.9","phone_visible_consent":true,
		"AdminID":"adm_attacker","ShopStatus":"active","BankAccountNumber":"1","BankIFSC":"X",
		"PanNumber":"P","ITRDocuments":"d","Document_Type":"t","Document_Value":"v"}`
	if code := call(engine, "PUT", "/api/admin/shops/"+sellerShopID, blankTag, body); code != http.StatusOK {
		t.Fatalf("seller updating own shop: status %d, want 200", code)
	}
	for _, k := range []string{"shop_name", "latitude", "phone_visible_consent"} {
		if _, ok := uc.updated[k]; !ok {
			t.Errorf("profile field %q was dropped", k)
		}
	}
	for k := range uc.updated {
		if strings.ContainsAny(k[:1], "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
			t.Errorf("restricted field %q reached the update for a seller", k)
		}
	}
}

func TestAdminAccess_SellerCannotUpdateAnotherShop(t *testing.T) {
	engine, uc := newAccessRouter(t)
	if code := call(engine, "PUT", "/api/admin/shops/"+otherShopID, blankTag, `{"shop_name":"x"}`); code != http.StatusForbidden {
		t.Errorf("seller updating another shop: status %d, want 403", code)
	}
	if uc.updated != nil {
		t.Errorf("another shop was updated: %v", uc.updated)
	}
}

func TestAdminAccess_StaffUpdateShopUnchanged(t *testing.T) {
	engine, uc := newAccessRouter(t)
	body := `{"whatsapp_share_link":"https://wa.me/1","ShopStatus":"active"}`
	if code := call(engine, "PUT", "/api/admin/shops/"+otherShopID, staffTag, body); code != http.StatusOK {
		t.Fatalf("staff updating a shop: status %d, want 200", code)
	}
	if _, ok := uc.updated["ShopStatus"]; !ok {
		t.Errorf("staff update lost ShopStatus: %v", uc.updated)
	}
}

// The seller app sends every item and promotion change for its own shop; a
// seller, customer or guest must not change anyone else's.
func TestOwnership_OthersRecordsRefused(t *testing.T) {
	engine, _ := newAccessRouter(t)
	refused := []route{
		{"PUT", "/api/admin/items/item_other"},
		{"DELETE", "/api/admin/items/item_other"},
		{"PATCH", "/api/admin/items/item_other/stock"},
		{"PUT", "/api/admin/promotions/promo_other?shop_id=" + otherShopID},
		{"DELETE", "/api/admin/promotions/promo_other"},
	}
	for _, tag := range []string{sellerTag, blankTag} {
		for _, r := range refused {
			if code := call(engine, r.method, r.path, tag, ""); code != http.StatusForbidden {
				t.Errorf("%s changed someone else's record: %s %s status %d, want 403", tag, r.method, r.path, code)
			}
		}
	}
	// Customers and guests reach the promotion routes (AuthenticateUser) but own no shop.
	for _, tag := range []string{"customer", "guest"} {
		for _, path := range []string{"/api/admin/promotions/promo_mine", "/api/admin/promotions/promo_other"} {
			if code := call(engine, "DELETE", path, tag, ""); code != http.StatusForbidden {
				t.Errorf("%s deleted a promotion: %s status %d, want 403", tag, path, code)
			}
		}
	}
}

func TestOwnership_StaffCanChangeAnyRecord(t *testing.T) {
	engine, _ := newAccessRouter(t)
	for _, r := range []route{
		{"PUT", "/api/admin/items/item_other"},
		{"DELETE", "/api/admin/items/item_other"},
		{"DELETE", "/api/admin/promotions/promo_other"},
	} {
		if code := call(engine, r.method, r.path, staffTag, ""); code == http.StatusForbidden || code == http.StatusUnauthorized {
			t.Errorf("staff blocked: %s %s status %d", r.method, r.path, code)
		}
	}
}

func TestOwnership_UnknownRecordIsNotFound(t *testing.T) {
	engine, _ := newAccessRouter(t)
	if code := call(engine, "DELETE", "/api/admin/items/item_missing", blankTag, ""); code != http.StatusNotFound {
		t.Errorf("deleting a missing item: status %d, want 404", code)
	}
}

func promotionBody(shopID string) string {
	return `{"shop_id":"` + shopID + `","promotion_category_id":"pc1","promotion_type_id":"pt1",
		"offer_name":"Diwali","description":"Festive offer","start_date":"2026-12-20T00:00:00Z",
		"end_date":"2026-12-31T00:00:00Z","is_active":true}`
}

func TestOwnership_CreatePromotionForOwnShopOnly(t *testing.T) {
	engine, _ := newAccessRouter(t)
	// The handler binds the body after the check. With no use case behind it
	// the request ends in a recovered panic (500); a 400 would mean the body
	// was lost by the check.
	if code := call(engine, "POST", "/api/admin/promotions/", blankTag, promotionBody(sellerShopID)); code != http.StatusInternalServerError {
		t.Errorf("seller creating a promotion for own shop: status %d, want it to reach the handler (500 in this test)", code)
	}
	if code := call(engine, "POST", "/api/admin/promotions/", blankTag, promotionBody(otherShopID)); code != http.StatusForbidden {
		t.Errorf("seller creating a promotion for another shop: status %d, want 403", code)
	}
	if code := call(engine, "POST", "/api/admin/promotions/", "guest", promotionBody(sellerShopID)); code != http.StatusForbidden {
		t.Errorf("guest creating a promotion: status %d, want 403", code)
	}
	// Duplicate keys: the check and the handler both take the last value.
	dup := strings.Replace(promotionBody(otherShopID), `{"shop_id":"`+otherShopID+`"`, `{"shop_id":"`+sellerShopID+`","shop_id":"`+otherShopID+`"`, 1)
	if code := call(engine, "POST", "/api/admin/promotions/", blankTag, dup); code != http.StatusForbidden {
		t.Errorf("duplicate shop_id trick: status %d, want 403", code)
	}
}

func multipartItem(t *testing.T, shopID string) (string, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if shopID != "" {
		_ = w.WriteField("shop_id", shopID)
	}
	_ = w.WriteField("name", "Tea")
	_ = w.Close()
	return buf.String(), w.FormDataContentType()
}

func callMultipart(engine *gin.Engine, path, tag, body, contentType string) int {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+tag)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec.Code
}

func TestOwnership_AddItemToOwnShopOnly(t *testing.T) {
	engine, _ := newAccessRouter(t)
	body, ct := multipartItem(t, sellerShopID)
	if code := callMultipart(engine, "/api/admin/items", blankTag, body, ct); code == http.StatusForbidden || code == http.StatusUnauthorized || code == http.StatusNotFound {
		t.Errorf("seller adding an item to own shop: status %d", code)
	}
	body, ct = multipartItem(t, otherShopID)
	if code := callMultipart(engine, "/api/admin/items", blankTag, body, ct); code != http.StatusForbidden {
		t.Errorf("seller adding an item to another shop: status %d, want 403", code)
	}
	// No shop_id: the check steps aside and the handler answers as before.
	body, ct = multipartItem(t, "")
	if code := callMultipart(engine, "/api/admin/items", blankTag, body, ct); code == http.StatusForbidden || code == http.StatusNotFound {
		t.Errorf("item without shop_id was stopped by the check: status %d", code)
	}
}

func TestShopTime_OwnerOrStaffOnly(t *testing.T) {
	engine, _ := newAccessRouter(t)
	body := `{"status":true,"open_time":"09:00","close_time":"21:00"}`
	if code := call(engine, "POST", "/api/admin/shop/time/"+otherShopID, blankTag, body); code != http.StatusForbidden {
		t.Errorf("seller opening/closing another shop: status %d, want 403", code)
	}
	if code := call(engine, "POST", "/api/admin/shop/time/"+sellerShopID, blankTag, body); code == http.StatusForbidden || code == http.StatusUnauthorized {
		t.Errorf("seller opening/closing own shop blocked: status %d", code)
	}
	if code := call(engine, "POST", "/api/admin/shop/time/"+otherShopID, staffTag, body); code == http.StatusForbidden || code == http.StatusUnauthorized {
		t.Errorf("staff blocked from shop timing: status %d", code)
	}
	if code := call(engine, "GET", "/api/admin/shop/time/"+otherShopID, "", ""); code == http.StatusForbidden || code == http.StatusUnauthorized {
		t.Errorf("reading shop hours should stay open: status %d", code)
	}
}

func TestProfileByPhone_OwnNumberOrStaffOnly(t *testing.T) {
	engine, _ := newAccessRouter(t)
	if code := call(engine, "GET", "/api/admin/profile?phone=9123456789", blankTag, ""); code != http.StatusForbidden {
		t.Errorf("seller looking up another number: status %d, want 403", code)
	}
	if code := call(engine, "GET", "/api/admin/profile?phone=9123456789", "", ""); code != http.StatusUnauthorized {
		t.Errorf("lookup without login: status %d, want 401", code)
	}
	if code := call(engine, "GET", "/api/admin/profile?phone=%2B919876543210", blankTag, ""); code == http.StatusForbidden || code == http.StatusUnauthorized {
		t.Errorf("seller looking up own number (+91 form): status %d", code)
	}
	if code := call(engine, "GET", "/api/admin/profile?phone=9123456789", staffTag, ""); code == http.StatusForbidden || code == http.StatusUnauthorized {
		t.Errorf("staff lookup blocked: status %d", code)
	}
	if code := call(engine, "GET", "/api/admin/profile", blankTag, ""); code != http.StatusBadRequest {
		t.Errorf("no phone (what the app sends today): status %d, want the same 400 as before", code)
	}
}
