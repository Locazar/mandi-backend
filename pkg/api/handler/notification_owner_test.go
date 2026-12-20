package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	usecaseInterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

type notifUCStub struct {
	usecaseInterfaces.NotificationUseCase
	registered   []request.NotificationDeviceToken
	unregistered []request.UnregisterDeviceToken
	listFilter   *request.GetNotification
	pushes       int
}

func (s *notifUCStub) RegisterDeviceToken(_ context.Context, r request.NotificationDeviceToken) error {
	s.registered = append(s.registered, r)
	return nil
}

func (s *notifUCStub) UnregisterDeviceToken(_ context.Context, r request.UnregisterDeviceToken) error {
	s.unregistered = append(s.unregistered, r)
	return nil
}

func (s *notifUCStub) GetNotificationsBy(_ context.Context, f request.GetNotification, _ request.Pagination) ([]domain.Notification, error) {
	s.listFilter = &f
	return nil, nil
}

func (s *notifUCStub) SendPushNotification(context.Context, request.SendPushRequest) (bool, error) {
	s.pushes++
	return true, nil
}

// notifRouter mounts the handler like routes/user.go does, with the caller id
// that authentication would have set.
func notifRouter(uc *notifUCStub, callerID string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	h := NewNotificationHandler(uc)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if callerID != "" {
			c.Set("userId", callerID)
		}
	})
	r.POST("/register-token", h.RegisterDeviceToken)
	r.DELETE("/unregister-token", h.UnregisterDeviceToken)
	r.GET("/", h.GetNotificationsBy)
	r.POST("/enquiry-reminder", h.SendEnquiryReminder)
	return r
}

func doNotif(r *gin.Engine, method, path, body string) int {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec.Code
}

const (
	customerA = "usr_customer_a"
	customerB = "usr_customer_b"
	guestID   = "gst_abc123"
)

func tokenBody(owner string) string {
	return `{"owner_id":"` + owner + `","owner_type":"user","token":"fcm-token","platform":"web"}`
}

// What the customer apps actually send: their own id, with their own login.
func TestRegisterToken_OwnAccountWorks(t *testing.T) {
	uc := &notifUCStub{}
	if code := doNotif(notifRouter(uc, customerA), "POST", "/register-token", tokenBody(customerA)); code != http.StatusOK {
		t.Fatalf("customer registering own token: status %d, want 200", code)
	}
	if code := doNotif(notifRouter(uc, customerA), "DELETE", "/unregister-token", tokenBody(customerA)); code != http.StatusOK {
		t.Fatalf("customer removing own token: status %d, want 200", code)
	}
	if len(uc.registered) != 1 || len(uc.unregistered) != 1 {
		t.Fatalf("own token not saved/removed: %+v %+v", uc.registered, uc.unregistered)
	}
}

func TestRegisterToken_SomeoneElsesAccountRefused(t *testing.T) {
	uc := &notifUCStub{}
	if code := doNotif(notifRouter(uc, customerA), "POST", "/register-token", tokenBody(customerB)); code != http.StatusForbidden {
		t.Errorf("registering for another customer: status %d, want 403", code)
	}
	if code := doNotif(notifRouter(uc, customerA), "DELETE", "/unregister-token", tokenBody(customerB)); code != http.StatusForbidden {
		t.Errorf("removing another customer's token: status %d, want 403", code)
	}
	if code := doNotif(notifRouter(uc, guestID), "POST", "/register-token", tokenBody(customerB)); code != http.StatusUnauthorized {
		t.Errorf("guest registering for a customer: status %d, want 401", code)
	}
	if len(uc.registered) != 0 || len(uc.unregistered) != 0 {
		t.Fatalf("a token was changed for someone else: %+v %+v", uc.registered, uc.unregistered)
	}
}

func TestNotificationList_AlwaysCallersOwn(t *testing.T) {
	uc := &notifUCStub{}
	if code := doNotif(notifRouter(uc, customerA), "GET", "/?user_id="+customerB+"&shop_id=shp_x&admin_id=adm_x", ""); code != http.StatusOK {
		t.Fatalf("list: status %d", code)
	}
	f := uc.listFilter
	if f == nil || f.UserID != customerA || f.ShopID != "" || f.AdminID != "" {
		t.Fatalf("list must be limited to the caller, got %+v", f)
	}
}

func TestEnquiryReminder_GuestRefused(t *testing.T) {
	uc := &notifUCStub{}
	body := `{"customer_user_id":"` + customerB + `","enquiry_id":"e1"}`
	if code := doNotif(notifRouter(uc, guestID), "POST", "/enquiry-reminder", body); code != http.StatusForbidden {
		t.Errorf("guest sending a reminder: status %d, want 403", code)
	}
	if code := doNotif(notifRouter(uc, "adm_seller"), "POST", "/enquiry-reminder", body); code != http.StatusOK {
		t.Errorf("seller sending a reminder: status %d, want 200", code)
	}
	if uc.pushes != 1 {
		t.Fatalf("pushes sent = %d, want 1 (seller only)", uc.pushes)
	}
}
