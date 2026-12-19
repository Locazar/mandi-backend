package usecase

import (
	"errors"
	"testing"
)

// The subscription is activated only after crossCheckPayment passes, so these
// cases decide whether a seller gets a paid plan.
func TestCrossCheckPayment(t *testing.T) {
	const order, amount = "order_1", uint(49900)
	pay := func(status string, amt any, orderID, currency string) map[string]interface{} {
		return map[string]interface{}{"status": status, "amount": amt, "order_id": orderID, "currency": currency}
	}

	cases := []struct {
		name      string
		fetch     []map[string]interface{} // successive fetch answers
		capture   map[string]interface{}
		captureEr error
		want      error
		captured  bool // whether capture must be called
	}{
		{name: "captured, exact amount: ok", fetch: []map[string]interface{}{pay("captured", float64(49900), order, "INR")}},
		{name: "amount differs from the admin price: refused", fetch: []map[string]interface{}{pay("captured", float64(100), order, "INR")}, want: ErrPaymentAmountMismatch},
		{name: "another order's payment: refused", fetch: []map[string]interface{}{pay("captured", float64(49900), "order_2", "INR")}, want: ErrPaymentOrderMismatch},
		{name: "other currency: refused", fetch: []map[string]interface{}{pay("captured", float64(49900), order, "USD")}, want: ErrPaymentCurrencyMismatch},
		{name: "missing amount: refused", fetch: []map[string]interface{}{pay("captured", nil, order, "INR")}, want: ErrPaymentAmountMismatch},
		{name: "failed: refused", fetch: []map[string]interface{}{pay("failed", float64(49900), order, "INR")}, want: ErrPaymentNotApproved},
		{name: "created (not paid): refused", fetch: []map[string]interface{}{pay("created", float64(49900), order, "INR")}, want: ErrPaymentNotApproved},
		{
			name:     "authorized: captured for the exact amount, then ok",
			fetch:    []map[string]interface{}{pay("authorized", float64(49900), order, "INR")},
			capture:  pay("captured", float64(49900), order, "INR"),
			captured: true,
		},
		{
			name:     "authorized but capture leaves it uncaptured: refused",
			fetch:    []map[string]interface{}{pay("authorized", float64(49900), order, "INR")},
			capture:  pay("authorized", float64(49900), order, "INR"),
			want:     ErrPaymentNotApproved,
			captured: true,
		},
		{
			name: "capture call errors but Razorpay shows it captured: ok",
			fetch: []map[string]interface{}{
				pay("authorized", float64(49900), order, "INR"),
				pay("captured", float64(49900), order, "INR"),
			},
			captureEr: errors.New("timeout"),
			captured:  true,
		},
		{
			name: "capture call errors and it is still authorized: refused",
			fetch: []map[string]interface{}{
				pay("authorized", float64(49900), order, "INR"),
				pay("authorized", float64(49900), order, "INR"),
			},
			captureEr: errors.New("timeout"),
			want:      ErrPaymentNotApproved,
			captured:  true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fetches, captures := 0, 0
			uc := &subscriptionPaymentUseCase{
				fetchPayment: func(id string) (map[string]interface{}, error) {
					if fetches >= len(tc.fetch) {
						t.Fatalf("unexpected fetch #%d", fetches+1)
					}
					fetches++
					return tc.fetch[fetches-1], nil
				},
				capturePayment: func(id string, amt uint, cur string) (map[string]interface{}, error) {
					captures++
					if amt != amount || cur != "INR" {
						t.Fatalf("captured %d %s, want %d INR", amt, cur, amount)
					}
					return tc.capture, tc.captureEr
				},
			}
			err := uc.crossCheckPayment("pay_1", order, amount)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if (captures > 0) != tc.captured {
				t.Fatalf("capture called %d times, want called=%v", captures, tc.captured)
			}
		})
	}
}

func TestCrossCheckPayment_FetchErrorIsNotApproval(t *testing.T) {
	uc := &subscriptionPaymentUseCase{
		fetchPayment: func(string) (map[string]interface{}, error) { return nil, errors.New("down") },
	}
	if err := uc.crossCheckPayment("pay_1", "order_1", 100); err == nil {
		t.Fatal("a Razorpay outage must not activate a subscription")
	}
}
