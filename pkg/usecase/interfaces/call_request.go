package interfaces

import "context"

type CallRequestUseCase interface {
	// Submit pushes a notification to the seller's app and, when phoneVerified
	// is true, also hands the request to the seller's WhatsApp. delivered is
	// true when the push reached at least one device.
	Submit(ctx context.Context, shopID, shopName, customerName, customerPhone, preferredTime string, phoneVerified bool) (delivered bool, err error)
}
