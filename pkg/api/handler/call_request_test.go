package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	repoInterfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	notificationSvc "github.com/rohit221990/mandi-backend/pkg/service/notification"
	"github.com/rohit221990/mandi-backend/pkg/service/token"
)

type callReqUCStub struct {
	calls    int
	verified bool
}

func (s *callReqUCStub) Submit(_ context.Context, _, _, _, _, _ string, verified bool) (bool, error) {
	s.calls++
	s.verified = verified
	return true, nil
}

type callReqTokenStub struct{ token.TokenService }

func (callReqTokenStub) VerifyToken(r token.VerifyTokenRequest) (token.VerifyTokenResponse, error) {
	if r.UsedFor == token.User && r.TokenString == "good" {
		return token.VerifyTokenResponse{UserID: "u1"}, nil
	}
	return token.VerifyTokenResponse{}, token.ErrInvalidToken
}

type callReqUserStub struct {
	repoInterfaces.UserRepository
	err error
}

func (s callReqUserStub) FindUserByUserID(context.Context, string) (domain.User, error) {
	return domain.User{Phone: "+919123456780"}, s.err
}

func TestCallRequestSubmitPhoneCheck(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name, auth, phone, require string
		dbErr                      error
		status, calls              int
		verified                   bool
	}{
		{"verified", "Bearer good", "9123456780", "true", nil, 201, 1, true},
		{"no token still pushes by default", "", "9123456780", "", nil, 201, 1, false},
		{"no token refused when required", "", "9123456780", "true", nil, 401, 0, false},
		{"forged token refused when required", "Bearer bad", "9123456780", "true", nil, 401, 0, false},
		{"someone else's phone", "Bearer good", "9000000000", "", nil, 201, 1, false},
		{"someone else's phone refused when required", "Bearer good", "9000000000", "true", nil, 401, 0, false},
		{"database down keeps the request", "Bearer good", "9123456780", "true", errors.New("db"), 201, 1, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("CALL_REQUEST_REQUIRE_OTP", c.require)
			uc := &callReqUCStub{}
			h := NewCallRequestHandler(uc, callReqTokenStub{}, callReqUserStub{err: c.dbErr})
			r := gin.New()
			r.POST("/x", h.Submit)
			req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"shop_id":"s","customer_name":"Asha","customer_phone":"`+c.phone+`"}`))
			if c.auth != "" {
				req.Header.Set("Authorization", c.auth)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != c.status || uc.calls != c.calls || uc.verified != c.verified {
				t.Errorf("status=%d calls=%d verified=%v, want %d/%d/%v", w.Code, uc.calls, uc.verified, c.status, c.calls, c.verified)
			}
		})
	}
}

func TestCallRequestList(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewCallRequestHandler(&callReqUCStub{}, callReqTokenStub{}, callReqUserStub{})
	var gotLimit int
	var listErr error
	h.list = func(_ context.Context, limit int) ([]notificationSvc.CallRequestRecord, error) {
		gotLimit = limit
		return []notificationSvc.CallRequestRecord{{ID: "r1", CustomerName: "Asha"}}, listErr
	}
	r := gin.New()
	r.GET("/x", h.List)
	get := func(q string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x"+q, nil))
		return w
	}
	if w := get("?limit=99999"); w.Code != 200 || gotLimit != 300 || !strings.Contains(w.Body.String(), `"customer_name":"Asha"`) {
		t.Errorf("status=%d limit=%d body=%s", w.Code, gotLimit, w.Body)
	}
	listErr = errors.New("firestore down")
	if w := get(""); w.Code != 500 {
		t.Errorf("status = %d, want 500", w.Code)
	}
}
