package interfaces

import "context"

type CallRequestUseCase interface {
	// Submit saves the call request and immediately pushes a notification to
	// the seller's app. delivered is true when at least one device was reached.
	Submit(ctx context.Context, shopID, shopName, customerName, customerPhone, preferredTime string) (delivered bool, err error)
}
