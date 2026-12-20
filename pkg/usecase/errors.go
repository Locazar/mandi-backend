// Package usecase — this file defines sentinel errors for within-usecase business logic branching.
//
// These are plain error values, NOT domain.AppError — they carry no HTTP status code.
//
// Usage rule:
//   - Return these from usecases when a specific named failure condition occurs.
//   - In handlers, convert them to domain.AppError before calling response.ErrorResponse.
//   - Never return these directly from a handler.
//
// Conversion example in a handler:
//
//	result, err := h.useCase.GetUser(ctx, id)
//	if errors.Is(err, ErrUserNotExist) {
//	    response.ErrorResponse(ctx, http.StatusNotFound, "user not found", domain.NotFoundError("user not found"), nil)
//	    return
//	}
//
// Adding a new sentinel: append to this file, then add a conversion case in the relevant handler.
// Use domain.AppError directly (not a sentinel) if the handler needs to control the HTTP status
// without intermediate branching in the usecase.
package usecase

import (
	"errors"

	"github.com/rohit221990/mandi-backend/pkg/service/otp"
)

// wrongOtpError maps a failed OTP check to the error shown to the user.
func wrongOtpError(err error) error {
	if isTooManyOtpAttempts(err) {
		return ErrOtpTooManyAttempts
	}
	return ErrInvalidOtp
}

func isTooManyOtpAttempts(err error) bool {
	return errors.Is(err, otp.ErrTooManyAttempts)
}

var (
	// login
	ErrEmptyLoginCredentials = errors.New("all login credentials are empty")
	ErrUserNotExist          = errors.New("user not exist with given login credentials")
	ErrUserNotVerified       = errors.New("user not verified")
	ErrUserBlocked           = errors.New("user blocked by admin")
	ErrWrongPassword         = errors.New("password doesn't match")
	// otp
	ErrOtpExpired = errors.New("otp session expired")
	ErrInvalidOtp = errors.New("Invalid OTP, Please try again")
	// ErrOtpTooManyAttempts: the code was tried too many times.
	ErrOtpTooManyAttempts = errors.New("Too many wrong attempts. Please request a new OTP.")

	// refresh token
	ErrInvalidRefreshToken    = errors.New("invalid refresh token")
	ErrRefreshSessionNotExist = errors.New("there is no refresh token session for this token")
	ErrRefreshSessionExpired  = errors.New("refresh token expired in session")
	ErrRefreshSessionBlocked  = errors.New("refresh token blocked in session")

	// signup
	ErrUserAlreadyExit = errors.New("user already exist")

	// cart
	ErrProductItemOutOfStock = errors.New("product is now out of stock")
	ErrCartItemAlreadyExist  = errors.New("product_item already exist on the cart")
	ErrCartItemNotExit       = errors.New("product_item not exist on cart")
	ErrEmptyCart             = errors.New("user cart is empty")

	ErrRequireMinimumCartItemQty = errors.New("update cart item qty can not less than 1")
	ErrInvalidCartItemUpdateQty  = errors.New("update cart item qty reached max limit")

	// admin
	ErrSameBlockStatus = errors.New("user block status already in given status")

	//category
	ErrCategoryAlreadyExist = errors.New("category already exist")

	// variation
	ErrVariationAlreadyExist       = errors.New("variation already exist")
	ErrVariationOptionAlreadyExist = errors.New("variation already exist")

	// product
	ErrProductAlreadyExist = errors.New("product already exist with this name")

	// product item
	ErrProductItemAlreadyExist = errors.New("product item already exist with this configuration")
	ErrNotEnoughVariations     = errors.New("not enough variation options for this product select one variation option from each variation")
	ErrProductLimitExceeded    = errors.New("product upload limit reached for this shop")

	// offer
	ErrOfferNameAlreadyExist = errors.New("offer already exist this name")
	ErrInvalidOfferEndDate   = errors.New("invalid offer end date")
	ErrOfferAlreadyEnded     = errors.New("offer already ended")

	ErrCategoryOfferAlreadyExist = errors.New("an offer already exist for this category")
	ErrProductOfferAlreadyExist  = errors.New("an offer already exist for this product")

	// order
	ErrOutOfStockOnCart = errors.New("cart is not valid for order out of stock is in cart")

	// wish list
	ErrExistWishListProductItem = errors.New("product item already exist on wish list")

	//  payment
	ErrBlockedPayment          = errors.New("selected payment is blocked by admin")
	ErrPaymentAmountReachedMax = errors.New("order total price reached payment method maximum amount")
	ErrPaymentNotApproved      = errors.New("payment not approved")

	// subscription
	ErrSubscriptionPlanNotFound    = errors.New("subscription plan not found")
	ErrSubscriptionPlanInactive    = errors.New("subscription plan is not active")
	ErrActiveSubscriptionExists    = errors.New("you already have an active subscription")
	ErrSubscriptionOrderNotFound   = errors.New("subscription order not found")
	ErrSubscriptionOrderNotOwned   = errors.New("subscription order does not belong to this user")
	ErrSubscriptionOrderNotCreated = errors.New("subscription order is not in 'created' state")
	ErrSubscriptionOrderExpired    = errors.New("subscription order has expired")
	ErrPaymentAmountMismatch       = errors.New("payment amount does not match order")
	ErrPaymentCurrencyMismatch     = errors.New("payment currency does not match order")
	ErrPaymentOrderMismatch        = errors.New("payment order_id does not match")
	ErrInvalidWebhookSignature     = errors.New("invalid webhook signature")
	ErrTrialAlreadyUsed            = errors.New("free trial has already been used")
	ErrTrialPlanNotFound           = errors.New("free trial plan not found in system")

	// brand
	ErrBrandAlreadyExist = errors.New("brand name already exist")

	// alert
	ErrShopNotFound = errors.New("seller has no shop registered")

	// customer shop lookup by ID: no shop with that ID exists
	ErrShopNotAvailable = errors.New("shop not found")

	// invoice
	ErrInvoiceNotFound = errors.New("invoice not found")
	ErrInvoiceNotOwned = errors.New("invoice does not belong to this user")

	// rewards
	ErrRewardProgramDisabled  = errors.New("the Locazar rewards program is currently paused")
	ErrRewardCustomerOnly     = errors.New("only customer accounts can record shop purchases")
	ErrRewardShopNotFound     = errors.New("shop not found")
	ErrShopNotOptedIn         = errors.New("this shop is not part of the Locazar rewards program")
	ErrShopLocationMissing    = errors.New("this shop has not set its location yet")
	ErrTooFarFromShop         = errors.New("you need to be at the shop to record a purchase")
	ErrSelfPurchase           = errors.New("you cannot record a purchase at your own shop")
	ErrRepeatPurchaseWindow   = errors.New("you already recorded a purchase at this shop recently")
	ErrShopDailyCapReached    = errors.New("this shop has reached today's Locazar purchase limit")
	ErrBelowMinBill           = errors.New("bill amount is below the minimum for rewards")
	ErrInvalidBillAmount      = errors.New("bill amount is invalid")
	ErrInvalidLocation        = errors.New("your location could not be read")
	ErrPurchaseNotFound       = errors.New("purchase not found")
	ErrPurchaseNotPending     = errors.New("purchase has already been decided or has expired")
	ErrInsufficientPoints     = errors.New("not enough reward points")
	ErrInvalidDiscountPercent = errors.New("discount percent is not one of the allowed values")
	ErrInvalidRewardConfig    = errors.New("invalid rewards configuration")
	ErrInvalidAdjustment      = errors.New("invalid points adjustment")
	ErrRewardAccountNotFound  = errors.New("reward account not found")
	ErrRewardAdminOnly        = errors.New("only Locazar platform admins can manage the rewards program")
)
