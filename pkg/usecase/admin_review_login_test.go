package usecase

import (
	"context"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/rohit221990/mandi-backend/pkg/config"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/mock/mockrepo"
	"github.com/rohit221990/mandi-backend/pkg/service/otp"
	"github.com/stretchr/testify/assert"
)

// TEMPORARY store-review login: delete this file together with
// reviewLoginOTP and REVIEW_LOGIN_* once the seller app is approved.
func TestReviewLoginOTP(t *testing.T) {
	on := config.Config{ReviewLoginPhone: "9636980448", ReviewLoginOTP: "482913"}

	code, ok := reviewLoginOTP(on, "9636980448")
	assert.True(t, ok)
	assert.Equal(t, "482913", code)

	_, ok = reviewLoginOTP(on, "+91 96369 80448")
	assert.True(t, ok, "country code and spaces still match")

	for _, phone := range []string{"9876543210", "", "963698044"} {
		_, ok = reviewLoginOTP(on, phone)
		assert.False(t, ok, "other number %q must get a normal OTP", phone)
	}

	for name, cfg := range map[string]config.Config{
		"unset":           {},
		"phone only":      {ReviewLoginPhone: "9636980448"},
		"otp only":        {ReviewLoginOTP: "482913"},
		"short otp":       {ReviewLoginPhone: "9636980448", ReviewLoginOTP: "4829"},
		"non-numeric otp": {ReviewLoginPhone: "9636980448", ReviewLoginOTP: "48a913"},
		"bad phone":       {ReviewLoginPhone: "12345", ReviewLoginOTP: "482913"},
	} {
		_, ok = reviewLoginOTP(cfg, "9636980448")
		assert.False(t, ok, "%s: must stay off", name)
	}
}

// The review number's session stores the fixed OTP (so the normal verify
// accepts it) and no SMS is attempted (smsService is nil and would panic).
func TestIssueOtpSession_ReviewNumberUsesFixedOtp(t *testing.T) {
	ctrl := gomock.NewController(t)
	authRepo := mockrepo.NewMockAuthRepository(ctrl)

	var saved domain.OtpSession
	authRepo.EXPECT().SaveOtpSession(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, s domain.OtpSession) error {
			saved = s
			return nil
		}).Times(1)

	svc := otp.NewMobileOTPService(0)
	uc := &adminUseCase{
		authRepo:   authRepo,
		otpService: svc,
		config:     config.Config{ReviewLoginPhone: "9636980448", ReviewLoginOTP: "482913"},
	}

	otpID, err := uc.issueOtpSession(context.Background(), "adm_review", "9636980448")
	assert.NoError(t, err)
	assert.NotEmpty(t, otpID)
	assert.NoError(t, svc.VerifyOTP("482913", saved.OtpHash))
	assert.Error(t, svc.VerifyOTP("000000", saved.OtpHash))
}
