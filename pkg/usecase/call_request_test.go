package usecase

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	repoi "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/service/whatsapp"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// The embedded interfaces are nil: any method not stubbed here panics if used.
type callReqPushStub struct {
	interfaces.NotificationUseCase
	delivered bool
	err       error
	calls     int
}

func (s *callReqPushStub) SendPushNotification(context.Context, request.SendPushRequest) (bool, error) {
	s.calls++
	return s.delivered, s.err
}

type callReqShopStub struct {
	repoi.AdminRepository
	shop    domain.ShopDetails
	err     error
	lookups int
	block   chan struct{}
}

func (s *callReqShopStub) GetShopByID(context.Context, string) (domain.ShopDetails, error) {
	s.lookups++
	if s.block != nil {
		<-s.block
	}
	return s.shop, s.err
}

type callReqTransport func(*http.Request) (*http.Response, error)

func (f callReqTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// stubMetaAPI answers every WhatsApp API call locally; nothing leaves the machine.
// It returns the request bodies it received.
func stubMetaAPI(t *testing.T, status int) *[]string {
	t.Helper()
	bodies := &[]string{}
	orig := http.DefaultTransport
	http.DefaultTransport = callReqTransport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		*bodies = append(*bodies, string(b))
		return &http.Response{
			StatusCode: status,
			Header:     http.Header{},
			Body:       io.NopCloser(strings.NewReader(`{"messages":[{"id":"wamid.test"}],"error":{"code":132001}}`)),
			Request:    r,
		}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = orig })
	return bodies
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	orig := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(orig) })
	return &buf
}

func TestCallRequestWhatsAppSkippedWithoutTemplate(t *testing.T) {
	t.Setenv("WA_CALL_REQUEST_TEMPLATE", "")
	sent := stubMetaAPI(t, http.StatusOK)
	logs := captureLog(t)
	shops := &callReqShopStub{shop: domain.ShopDetails{Phone: "9876543210"}}
	uc := NewCallRequestUseCase(&callReqPushStub{}, shops, whatsapp.NewClient("id", "token")).(*callRequestUseCase)

	uc.sendWhatsApp("shp_1", "Shop", "Asha", "9123456780", "tomorrow", true)

	if shops.lookups != 0 || len(*sent) != 0 || logs.Len() != 0 {
		t.Fatalf("expected a no-op, got %d lookups, %d sends, logs %q", shops.lookups, len(*sent), logs)
	}
}

func TestCallRequestWhatsAppTemplateParams(t *testing.T) {
	t.Setenv("WA_CALL_REQUEST_TEMPLATE", "call_request")
	t.Setenv("WA_CALL_REQUEST_TEMPLATE_LANG", "")
	sent := stubMetaAPI(t, http.StatusOK)
	shops := &callReqShopStub{shop: domain.ShopDetails{Phone: "09876543210", ShopName: "Sharma Store"}}
	uc := NewCallRequestUseCase(&callReqPushStub{}, shops, whatsapp.NewClient("id", "token")).(*callRequestUseCase)

	uc.sendWhatsApp("shp_1", "", "Asha", "+91 91234 56780", "as soon as possible", true)

	if len(*sent) != 1 {
		t.Fatalf("sends = %d, want 1", len(*sent))
	}
	var got struct {
		To       string `json:"to"`
		Template struct {
			Name     string `json:"name"`
			Language struct {
				Code string `json:"code"`
			} `json:"language"`
			Components []struct {
				Parameters []struct {
					Text string `json:"text"`
				} `json:"parameters"`
			} `json:"components"`
		} `json:"template"`
	}
	if err := json.Unmarshal([]byte((*sent)[0]), &got); err != nil {
		t.Fatal(err)
	}
	if got.To != "919876543210" || got.Template.Name != "call_request" || got.Template.Language.Code != "en" {
		t.Errorf("unexpected envelope: %+v", got)
	}
	var params []string
	for _, p := range got.Template.Components[0].Parameters {
		params = append(params, p.Text)
	}
	if want := "Sharma Store|Asha|9123456780|as soon as possible"; strings.Join(params, "|") != want {
		t.Errorf("params = %q, want %q", params, want)
	}
}

func TestCallRequestWhatsAppFailuresAreLogged(t *testing.T) {
	t.Setenv("WA_CALL_REQUEST_TEMPLATE", "call_request")
	good := domain.ShopDetails{Phone: "9876543210"}
	cases := map[string]struct {
		shops  *callReqShopStub
		wa     *whatsapp.Client
		status int
	}{
		"lookup error":        {&callReqShopStub{err: errors.New("db down")}, whatsapp.NewClient("id", "token"), 200},
		"shop has no phone":   {&callReqShopStub{}, whatsapp.NewClient("id", "token"), 200},
		"credentials missing": {&callReqShopStub{shop: good}, whatsapp.NewClient("", ""), 200},
		"no client":           {&callReqShopStub{shop: good}, nil, 200},
		"rejected by Meta":    {&callReqShopStub{shop: good}, whatsapp.NewClient("id", "token"), 400},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			stubMetaAPI(t, c.status)
			logs := captureLog(t)
			uc := NewCallRequestUseCase(&callReqPushStub{}, c.shops, c.wa).(*callRequestUseCase)
			uc.sendWhatsApp("shp_1", "Shop", "Asha", "9123456780", "tomorrow", true)
			if !strings.Contains(logs.String(), "[call_request]") {
				t.Errorf("failure was not logged: %q", logs)
			}
		})
	}
}

// A stuck WhatsApp step must not delay Submit or change the push result.
func TestCallRequestSubmitUnaffectedByWhatsApp(t *testing.T) {
	t.Setenv("WA_CALL_REQUEST_TEMPLATE", "call_request")
	pushErr := errors.New("fcm down")
	for _, push := range []*callReqPushStub{{delivered: true}, {delivered: false}, {err: pushErr}} {
		block := make(chan struct{})
		uc := NewCallRequestUseCase(push, &callReqShopStub{block: block, err: errors.New("stop")}, whatsapp.NewClient("id", "token"))

		done := make(chan struct{})
		var delivered bool
		var err error
		go func() {
			delivered, err = uc.Submit(context.Background(), "shp_1", "Shop", "Asha", "9123456780", "now", true)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Submit waited for WhatsApp")
		}
		close(block)
		if delivered != push.delivered || !errors.Is(err, push.err) || push.calls != 1 {
			t.Errorf("Submit = (%v, %v) after %d pushes, want (%v, %v) after 1", delivered, err, push.calls, push.delivered, push.err)
		}
	}
}

func TestCallRequestWhatsAppNeedsVerifiedPhone(t *testing.T) {
	t.Setenv("WA_CALL_REQUEST_TEMPLATE", "call_request")
	sent := stubMetaAPI(t, http.StatusOK)
	logs := captureLog(t)
	uc := NewCallRequestUseCase(&callReqPushStub{}, &callReqShopStub{shop: domain.ShopDetails{Phone: "9876543210"}}, whatsapp.NewClient("id", "token")).(*callRequestUseCase)
	uc.sendWhatsApp("shp_1", "Shop", "Asha", "9123456780", "tomorrow", false)
	if len(*sent) != 0 || !strings.Contains(logs.String(), "not verified") {
		t.Fatalf("sends = %d, logs = %q", len(*sent), logs)
	}
}

func TestCallRequestLimiter(t *testing.T) {
	var l callRequestLimiter
	now := time.Now()
	check := func(shop string, at time.Time, want bool) {
		t.Helper()
		if got, why := l.allow("9123456780", shop, at); got != want {
			t.Errorf("allow(%s, +%s) = %v (%s), want %v", shop, at.Sub(now), got, why, want)
		}
	}
	check("a", now, true)
	check("a", now.Add(time.Minute), false)
	check("a", now.Add(callRequestRepeatWindow), true)
	for i := 2; i < callRequestDailyMax; i++ {
		check(string(rune('a'+i)), now.Add(time.Hour), true)
	}
	check("z", now.Add(2*time.Hour), false)
	if ok, _ := l.allow("9000000000", "z", now.Add(2*time.Hour)); !ok {
		t.Error("another customer was limited")
	}
	check("z", now.Add(26*time.Hour), true)
}
