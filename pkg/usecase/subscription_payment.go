package usecase

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/razorpay/razorpay-go"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/config"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	repoIface "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	service "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"gorm.io/gorm"
)

// uniqueViolationSQLState is Postgres's SQLSTATE code for a unique-constraint
// violation (23505). Used as the fallback duplicate-invoice check when the
// driver error hasn't been translated into gorm.ErrDuplicatedKey.
const uniqueViolationSQLState = "23505"

const subscriptionOrderExpiryMinutes = 30

type subscriptionPaymentUseCase struct {
	subRepo     repoIface.SubscriptionRepository
	paymentRepo repoIface.PaymentRepository
	userRepo    repoIface.UserRepository
	invoiceRepo repoIface.InvoiceRepository
	adminRepo   repoIface.AdminRepository
	invoiceUC   service.InvoiceUseCase
	config      config.Config

	// Razorpay calls, as fields so tests can replace them. Nil means the real
	// Razorpay API with the configured keys.
	fetchPayment   func(paymentID string) (map[string]interface{}, error)
	capturePayment func(paymentID string, amountPaise uint, currency string) (map[string]interface{}, error)
}

func (uc *subscriptionPaymentUseCase) rzpFetch(paymentID string) (map[string]interface{}, error) {
	if uc.fetchPayment != nil {
		return uc.fetchPayment(paymentID)
	}
	client := razorpay.NewClient(uc.config.RazorPayKey, uc.config.RazorPaySecret)
	return client.Payment.Fetch(paymentID, nil, nil)
}

func (uc *subscriptionPaymentUseCase) rzpCapture(paymentID string, amountPaise uint, currency string) (map[string]interface{}, error) {
	if uc.capturePayment != nil {
		return uc.capturePayment(paymentID, amountPaise, currency)
	}
	client := razorpay.NewClient(uc.config.RazorPayKey, uc.config.RazorPaySecret)
	return client.Payment.Capture(paymentID, int(amountPaise), map[string]interface{}{"currency": currency}, nil)
}

func NewSubscriptionPaymentUseCase(
	subRepo repoIface.SubscriptionRepository,
	paymentRepo repoIface.PaymentRepository,
	userRepo repoIface.UserRepository,
	invoiceRepo repoIface.InvoiceRepository,
	adminRepo repoIface.AdminRepository,
	invoiceUC service.InvoiceUseCase,
	cfg config.Config,
) service.SubscriptionPaymentUseCase {
	return &subscriptionPaymentUseCase{
		subRepo:     subRepo,
		paymentRepo: paymentRepo,
		userRepo:    userRepo,
		invoiceRepo: invoiceRepo,
		adminRepo:   adminRepo,
		invoiceUC:   invoiceUC,
		config:      cfg,
	}
}

// CreateSubscriptionOrder creates a Razorpay order for a subscription plan.
func (uc *subscriptionPaymentUseCase) CreateSubscriptionOrder(ctx context.Context, userID string, req request.CreateSubscriptionOrderRequest) (response.SubscriptionOrderResponse, error) {
	// 1. Look up plan
	plan, err := uc.subRepo.FindSubscriptionPlanByID(ctx, req.PlanID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return response.SubscriptionOrderResponse{}, ErrSubscriptionPlanNotFound
		}
		return response.SubscriptionOrderResponse{}, fmt.Errorf("find plan: %w", err)
	}
	if !plan.IsActive {
		return response.SubscriptionOrderResponse{}, ErrSubscriptionPlanInactive
	}
	// Only plans with a price can be bought; a free plan is never charged.
	if plan.PriceMonthly.AmountMinor <= 0 {
		return response.SubscriptionOrderResponse{}, ErrSubscriptionPlanInactive
	}

	// 2. Check Razorpay not blocked
	pm, err := uc.paymentRepo.FindPaymentMethodByType(ctx, domain.RazopayPayment)
	if err != nil {
		return response.SubscriptionOrderResponse{}, fmt.Errorf("find payment method: %w", err)
	}
	if pm.BlockStatus {
		return response.SubscriptionOrderResponse{}, ErrBlockedPayment
	}

	// 3. Check no active subscription (allow upgrade from trial)
	activeSub, err := uc.subRepo.FindActiveSubscriptionByUserID(ctx, userID)
	if err == nil {
		if !activeSub.IsTrial {
			return response.SubscriptionOrderResponse{}, ErrActiveSubscriptionExists
		}
		// Trial active — allow upgrade to paid plan
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return response.SubscriptionOrderResponse{}, fmt.Errorf("check active sub: %w", err)
	}

	// 4. Get user details for prefill
	user, err := uc.userRepo.FindUserByUserID(ctx, userID)
	if err != nil {
		return response.SubscriptionOrderResponse{}, fmt.Errorf("find user: %w", err)
	}

	// 5. Create Razorpay order
	// PriceMonthly is stored in minor units (paise), which is exactly what Razorpay expects.
	amountPaise := plan.PriceMonthly.AmountMinor
	client := razorpay.NewClient(uc.config.RazorPayKey, uc.config.RazorPaySecret)
	// Razorpay caps receipt at 40 chars; keep traceable suffixes of both IDs.
	receipt := fmt.Sprintf("sub_%s_%s_%d", lastN(userID, 8), lastN(plan.ID, 8), time.Now().Unix())

	rzpData := map[string]interface{}{
		"amount":   amountPaise,
		"currency": "INR",
		"receipt":  receipt,
	}

	rzpRes, err := client.Order.Create(rzpData, nil)
	if err != nil {
		return response.SubscriptionOrderResponse{}, fmt.Errorf("razorpay order create: %w", err)
	}

	rzpOrderID, _ := rzpRes["id"].(string)

	// 6. Persist subscription order
	// GST is included in the price; snapshot the current rate and the computed
	// GST portion so historical reporting is unaffected by future rate changes.
	// Rate is admin-configurable at runtime (see AdminRepository.
	// GetSubscriptionGSTConfig / admin-portal Settings) rather than fixed via
	// env var, so it's read fresh per order instead of from uc.config.
	gstRate, err := uc.subRepo.GetGSTRateBasisPoints(ctx)
	if err != nil {
		return response.SubscriptionOrderResponse{}, fmt.Errorf("failed to load GST rate: %w", err)
	}
	subOrder := domain.SubscriptionOrder{
		UserID:             userID,
		PlanID:             plan.ID,
		Price:              plan.PriceMonthly,
		GSTRateBasisPoints: gstRate,
		GSTAmount:          plan.PriceMonthly.InclusiveTaxPortion(gstRate),
		RazorpayOrderID:    rzpOrderID,
		Status:             domain.SubStatusCreated,
	}

	subOrder, err = uc.subRepo.CreateSubscriptionOrder(ctx, subOrder)
	if err != nil {
		return response.SubscriptionOrderResponse{}, fmt.Errorf("persist order: %w", err)
	}

	// 7. Return checkout data
	return response.SubscriptionOrderResponse{
		OrderID:            rzpOrderID,
		KeyID:              uc.config.RazorPayKey,
		Amount:             uint(amountPaise),
		Currency:           "INR",
		ShopOrderID:        subOrder.ID,
		GSTRateBasisPoints: subOrder.GSTRateBasisPoints,
		GSTAmount:          uint(subOrder.GSTAmount.AmountMinor),
		Prefill: response.SubscriptionPrefill{
			Email:   user.Email,
			Contact: user.Phone,
		},
	}, nil
}

// VerifySubscriptionPayment performs the 4-step verification.
func (uc *subscriptionPaymentUseCase) VerifySubscriptionPayment(ctx context.Context, userID string, req request.VerifySubscriptionPaymentRequest) (response.SubscriptionVerificationResponse, error) {
	// Step A: Signature verification
	if err := uc.verifySignature(req.OrderID, req.PaymentID, req.Signature, uc.config.RazorPaySecret); err != nil {
		return response.SubscriptionVerificationResponse{}, err
	}

	// Step B: Order ownership validation
	order, err := uc.subRepo.FindSubscriptionOrderByRazorpayOrderID(ctx, req.OrderID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return response.SubscriptionVerificationResponse{}, ErrSubscriptionOrderNotFound
		}
		return response.SubscriptionVerificationResponse{}, fmt.Errorf("find order: %w", err)
	}
	if order.UserID != userID {
		return response.SubscriptionVerificationResponse{}, ErrSubscriptionOrderNotOwned
	}

	// Step D (early): Idempotency — already paid?
	if order.Status == domain.SubStatusPaid {
		plan, _ := uc.subRepo.FindSubscriptionPlanByID(ctx, order.PlanID)
		return response.SubscriptionVerificationResponse{
			Status: "success",
			Plan:   plan.Name,
		}, nil
	}

	if order.Status != domain.SubStatusCreated {
		return response.SubscriptionVerificationResponse{}, ErrSubscriptionOrderNotCreated
	}
	if time.Since(order.CreatedAt) > subscriptionOrderExpiryMinutes*time.Minute {
		return response.SubscriptionVerificationResponse{}, ErrSubscriptionOrderExpired
	}

	// Step C: Payment cross-check via Razorpay API
	if err := uc.crossCheckPayment(req.PaymentID, req.OrderID, uint(order.Price.AmountMinor)); err != nil {
		return response.SubscriptionVerificationResponse{}, err
	}

	// Step D: Idempotency by payment_id
	_, err = uc.subRepo.FindSubscriptionOrderByRazorpayPaymentID(ctx, req.PaymentID)
	if err == nil {
		plan, _ := uc.subRepo.FindSubscriptionPlanByID(ctx, order.PlanID)
		return response.SubscriptionVerificationResponse{
			Status: "success",
			Plan:   plan.Name,
		}, nil
	}

	// Atomic: mark paid + activate
	plan, err := uc.subRepo.FindSubscriptionPlanByID(ctx, order.PlanID)
	if err != nil {
		return response.SubscriptionVerificationResponse{}, fmt.Errorf("find plan: %w", err)
	}

	if err := uc.markPaidAndActivate(ctx, order, plan, req.PaymentID); err != nil {
		return response.SubscriptionVerificationResponse{}, fmt.Errorf("activate subscription: %w", err)
	}

	return response.SubscriptionVerificationResponse{
		Status:      "success",
		Plan:        plan.Name,
		ActivatedAt: time.Now().Format(time.RFC3339),
	}, nil
}

// markPaidAndActivate is the single implementation of "this payment succeeded".
// Both the synchronous verify path and the webhook path call it, so they cannot
// drift apart.
//
// Only the payment-critical steps run inside a transaction: marking the order
// paid, deactivating any trial, and activating the subscription. If that
// transaction fails, the payment genuinely did not complete and the error
// propagates to the caller.
//
// Invoice issuance happens AFTER the transaction commits, in
// issueInvoiceForPaidOrder. It is deliberately kept out of the transaction: an
// invoice write failure must never roll back an already-captured payment,
// leaving the order stuck at status='created' while Razorpay holds the money.
// That is unrecoverable. A missing invoice, by contrast, is recoverable — it
// can be backfilled — so issueInvoiceForPaidOrder is written to never fail the
// payment; see its docs for how it stays safe against duplicate issuance.
func (uc *subscriptionPaymentUseCase) markPaidAndActivate(
	ctx context.Context,
	order domain.SubscriptionOrder,
	plan domain.SubscriptionPlan,
	paymentID string,
) error {
	orderID := order.ID

	if err := uc.subRepo.Transaction(func(repo repoIface.SubscriptionRepository) error {
		if err := repo.UpdateSubscriptionOrderToPaid(ctx, order.ID, paymentID); err != nil {
			return err
		}
		if err := repo.DeactivateTrialSubscription(ctx, order.UserID); err != nil {
			return err
		}

		now := time.Now()
		if err := repo.ActivateSubscription(ctx, domain.UserSubscription{
			UserID:              order.UserID,
			PlanID:              order.PlanID,
			SubscriptionOrderID: &orderID,
			StartDate:           now,
			EndDate:             now.AddDate(0, 0, int(plan.DurationDays)),
			IsActive:            true,
		}); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return err
	}

	uc.issueInvoiceForPaidOrder(ctx, order, plan, paymentID)
	return nil
}

// issueInvoiceForPaidOrder issues the tax invoice for a payment that has
// already been committed to the database. It runs outside the payment
// transaction and must NEVER return an error that fails the payment — every
// failure path here logs and returns.
//
// Duplicate protection: subscription_invoices.subscription_order_id is UNIQUE
// (migration 000034), so if the webhook and the synchronous verify path race
// each other into this function for the same order, the loser's CreateInvoice
// hits a unique-constraint violation. That is treated as success — the
// invoice already exists — not as an error.
func (uc *subscriptionPaymentUseCase) issueInvoiceForPaidOrder(
	ctx context.Context,
	order domain.SubscriptionOrder,
	plan domain.SubscriptionPlan,
	paymentID string,
) {
	profile, err := uc.invoiceRepo.GetCompanyBillingProfile(ctx)
	if err != nil || profile.LegalName == "" {
		// Unlike a missing shop (decoration on the buyer side of the invoice),
		// a missing issuer profile means there is no legally valid invoice to
		// issue at all — printing one with a blank legal name, GSTIN and
		// address would be worse than not issuing it. Skip rather than issue a
		// broken one: subscription_invoices rows are immutable, so a bad
		// invoice can never be corrected, whereas a skipped one is recoverable
		// via cmd/backfill-invoices, which refuses to run under the same
		// condition (see its LegalName check).
		reason := "legal_name is blank"
		if err != nil {
			reason = err.Error()
		}
		log.Printf("[INVOICE_PROFILE_MISSING] order_id=%s user_id=%s reason=%s", order.ID, order.UserID, reason)
		return
	}

	shop, err := uc.adminRepo.GetShopByOwnerID(ctx, order.UserID)
	if err != nil {
		log.Printf("[INVOICE_SHOP_LOOKUP_FAILED] order_id=%s user_id=%s err=%v", order.ID, order.UserID, err)
		shop = domain.ShopDetails{}
	}

	// Cheap short-circuit if this order already has an invoice: skips a wasted
	// transaction and a duplicate-key round trip. Not load-bearing for
	// correctness — CreateInvoiceWithSequence's transaction makes a genuine
	// race safe on its own (a duplicate-key insert rolls the sequence
	// allocation back too, so nothing is burned) — but it makes
	// issueInvoiceForPaidOrder idempotent by contract, which is what its name
	// promises to any caller, present or future.
	if existing, err := uc.invoiceRepo.FindInvoiceBySubscriptionOrderID(ctx, order.ID); err == nil && existing.ID != "" {
		log.Printf("[INVOICE_ALREADY_ISSUED] invoice_number=%s order_id=%s user_id=%s",
			existing.InvoiceNumber, order.ID, order.UserID)
		return
	}

	// The order in hand may still have PaidAt unset (the transaction set it in
	// the database), so stamp it for the snapshot.
	now := time.Now()
	paidOrder := order
	paidOrder.RazorpayPaymentID = &paymentID
	if paidOrder.PaidAt == nil {
		paidOrder.PaidAt = &now
	}

	// Allocate the sequence number and create the invoice in one transaction.
	// subscription_invoices is required to have a gapless numbering series; a
	// number consumed by an allocation whose insert then fails would otherwise
	// be burned permanently (issuance runs outside the payment transaction, so
	// nothing else rolls it back). Wrapping both in one transaction means a
	// failed insert also undoes the allocation, so the number stays available
	// for the very next attempt instead of leaving a hole in the series.
	financialYear := domain.FinancialYear(*paidOrder.PaidAt)
	inv, err := uc.invoiceRepo.CreateInvoiceWithSequence(ctx, financialYear, func(seq int) domain.Invoice {
		return BuildInvoice(BuildInvoiceInput{
			Order:          paidOrder,
			Plan:           plan,
			Shop:           shop,
			Profile:        profile,
			SequenceNumber: seq,
		})
	})
	if err != nil {
		if isDuplicateInvoiceError(err) {
			log.Printf("[INVOICE_ALREADY_ISSUED] order_id=%s user_id=%s", order.ID, order.UserID)
			return
		}
		log.Printf("[INVOICE_ISSUE_FAILED] step=create_invoice order_id=%s user_id=%s err=%v",
			order.ID, order.UserID, err)
		return
	}

	log.Printf("[INVOICE_ISSUED] invoice_number=%s order_id=%s user_id=%s",
		inv.InvoiceNumber, order.ID, order.UserID)

	// PDF generation runs in the background and is best-effort: the invoice row
	// is already durable, and the download path re-renders on demand if this
	// never completes. A PDF failure must never fail the payment or block the
	// HTTP response that already succeeded by this point.
	go func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		key, err := uc.invoiceUC.GenerateAndStorePDF(bgCtx, inv)
		if err != nil {
			log.Printf("[INVOICE_PDF] render failed invoice=%s: %v", inv.InvoiceNumber, err)
			return
		}
		if err := uc.invoiceRepo.SetInvoicePDF(bgCtx, inv.ID, key); err != nil {
			log.Printf("[INVOICE_PDF] key persist failed invoice=%s: %v", inv.InvoiceNumber, err)
		}
	}()
}

// isDuplicateInvoiceError reports whether err is a unique-constraint violation
// on subscription_invoices.subscription_order_id — i.e. an invoice for this
// order already exists. Prefers the typed gorm sentinel; falls back to
// inspecting the underlying Postgres error for setups where the driver error
// hasn't been translated (gorm's postgres driver only does that translation
// when TranslateError is enabled).
func isDuplicateInvoiceError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == uniqueViolationSQLState
	}
	return false
}

// HandlePaymentFailure logs a payment failure without changing order state.
func (uc *subscriptionPaymentUseCase) HandlePaymentFailure(ctx context.Context, userID string, req request.PaymentFailureRequest) error {
	log.Printf("[SUBSCRIPTION_PAYMENT_FAILURE] user_id=%s order_id=%s code=%d message=%s time=%s",
		userID, req.OrderID, req.Code, req.Message, time.Now().Format(time.RFC3339))
	return nil
}

// HandleWebhook processes Razorpay webhook events.
func (uc *subscriptionPaymentUseCase) HandleWebhook(ctx context.Context, signature string, rawBody []byte) error {
	// 1. Verify webhook signature (uses webhook_secret, NOT api key_secret)
	webhookSecret := uc.config.RazorPayWebhookSecret
	h := hmac.New(sha256.New, []byte(webhookSecret))
	h.Write(rawBody)
	expected := hex.EncodeToString(h.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(expected), []byte(signature)) != 1 {
		log.Printf("[WEBHOOK_SIGNATURE_FAIL] signature mismatch")
		return ErrInvalidWebhookSignature
	}

	// 2. Parse event
	var event struct {
		Event   string `json:"event"`
		Payload struct {
			Payment struct {
				Entity struct {
					ID      string  `json:"id"`
					OrderID string  `json:"order_id"`
					Amount  float64 `json:"amount"`
					Status  string  `json:"status"`
				} `json:"entity"`
			} `json:"payment"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(rawBody, &event); err != nil {
		return fmt.Errorf("parse webhook: %w", err)
	}

	// 3. Only process payment.captured
	if event.Event != "payment.captured" {
		return nil
	}

	paymentID := event.Payload.Payment.Entity.ID
	rzpOrderID := event.Payload.Payment.Entity.OrderID

	// 4. Idempotency check
	_, err := uc.subRepo.FindSubscriptionOrderByRazorpayPaymentID(ctx, paymentID)
	if err == nil {
		return nil // already processed
	}

	// 5. Find subscription order
	order, err := uc.subRepo.FindSubscriptionOrderByRazorpayOrderID(ctx, rzpOrderID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil // not a subscription order, ignore
		}
		return fmt.Errorf("find order: %w", err)
	}

	if order.Status != domain.SubStatusCreated {
		return nil // already paid or expired
	}

	// 6. Cross-check amount
	webhookAmountPaise := uint(event.Payload.Payment.Entity.Amount)
	if webhookAmountPaise != uint(order.Price.AmountMinor) {
		log.Printf("[WEBHOOK_AMOUNT_MISMATCH] order_id=%s expected=%d got=%d",
			rzpOrderID, order.Price.AmountMinor, webhookAmountPaise)
		return ErrPaymentAmountMismatch
	}

	// 7. Atomic: mark paid + activate
	plan, err := uc.subRepo.FindSubscriptionPlanByID(ctx, order.PlanID)
	if err != nil {
		return fmt.Errorf("find plan: %w", err)
	}

	if err := uc.markPaidAndActivate(ctx, order, plan, paymentID); err != nil {
		return fmt.Errorf("activate subscription: %w", err)
	}
	return nil
}

// verifySignature performs HMAC-SHA256 signature verification.
func (uc *subscriptionPaymentUseCase) verifySignature(orderID, paymentID, signature, secret string) error {
	data := orderID + "|" + paymentID
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(data))
	expected := hex.EncodeToString(h.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(expected), []byte(signature)) != 1 {
		return ErrPaymentNotApproved
	}
	return nil
}

// crossCheckPayment fetches the payment from Razorpay and checks it belongs to
// this order, is for exactly the order's amount in INR, and has been captured,
// i.e. the money has really been collected. The subscription is activated only
// after this passes.
//
// An "authorized" payment (money held, not yet collected) is captured here for
// the order's exact amount, then checked again. Activating on "authorized"
// alone would let a payment that is never captured, and which Razorpay later
// refunds automatically, still unlock a paid plan.
func (uc *subscriptionPaymentUseCase) crossCheckPayment(paymentID, expectedOrderID string, expectedAmountPaise uint) error {
	payment, err := uc.rzpFetch(paymentID)
	if err != nil {
		return fmt.Errorf("razorpay payment fetch: %w", err)
	}
	if err := checkPaymentMatches(payment, expectedOrderID, expectedAmountPaise); err != nil {
		return err
	}

	switch status, _ := payment["status"].(string); status {
	case "captured":
		return nil
	case "authorized":
		captured, err := uc.rzpCapture(paymentID, expectedAmountPaise, "INR")
		if err != nil {
			// The capture may have gone through even though the call failed
			// (or another request captured it first): ask Razorpay again.
			log.Printf("[SUBSCRIPTION_CAPTURE] capture call failed payment_id=%s: %v", paymentID, err)
			captured, err = uc.rzpFetch(paymentID)
			if err != nil {
				return fmt.Errorf("razorpay payment fetch after capture: %w", err)
			}
		}
		if err := checkPaymentMatches(captured, expectedOrderID, expectedAmountPaise); err != nil {
			return err
		}
		if s, _ := captured["status"].(string); s != "captured" {
			return ErrPaymentNotApproved
		}
		return nil
	default:
		return ErrPaymentNotApproved
	}
}

// checkPaymentMatches checks a Razorpay payment is for this order, for exactly
// this amount, in INR.
func checkPaymentMatches(payment map[string]interface{}, expectedOrderID string, expectedAmountPaise uint) error {
	if pOrderID, _ := payment["order_id"].(string); pOrderID != expectedOrderID {
		return ErrPaymentOrderMismatch
	}
	var pAmount int64 = -1
	switch v := payment["amount"].(type) {
	case float64:
		pAmount = int64(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			pAmount = n
		}
	case int64:
		pAmount = v
	case int:
		pAmount = int64(v)
	}
	if pAmount < 0 || uint(pAmount) != expectedAmountPaise {
		return ErrPaymentAmountMismatch
	}
	if cur, ok := payment["currency"].(string); ok && cur != "" && cur != "INR" {
		return ErrPaymentCurrencyMismatch
	}
	return nil
}

func lastN(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}
