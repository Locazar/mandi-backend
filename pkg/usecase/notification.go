package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/config"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/service/cloud"
	notificationSvc "github.com/rohit221990/mandi-backend/pkg/service/notification"
	service "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"gorm.io/gorm"
)

type notificationUseCase struct {
	notificationRepo interfaces.NotificationRepository
	fcmPush          notificationSvc.PushSender
	db               *gorm.DB // optional; used to fetch product images for enquiry notifications
	// cloudService resolves stored object keys to absolute URLs for push
	// images. Optional — a nil service falls back to environment config.
	cloudService               cloud.CloudService
	enquiryNotificationHandler string // "cf" → delegate to Cloud Function; anything else → handle here
}

// NewNotificationUseCase wires a new notification use-case with a lazily-initialised
// FCM push service.  cfg is used to read the ENQUIRY_NOTIFICATION_HANDLER setting
// so that no os.Getenv call is needed at runtime.
func NewNotificationUseCase(repo interfaces.NotificationRepository, cfg config.Config, cs cloud.CloudService) service.NotificationUseCase {
	notificationSvc.InitSharedFirebaseApp(cfg.FirebaseProjectID, cfg.FirebaseConfig)
	return &notificationUseCase{
		notificationRepo:           repo,
		fcmPush:                    notificationSvc.NewFCMPushService(),
		cloudService:               cs,
		enquiryNotificationHandler: cfg.EnquiryNotificationHandler,
	}
}

// NewNotificationUseCaseWithDB is like NewNotificationUseCase but also accepts a
// GORM database connection.  When provided, enquiry notifications include the
// product item image URLs fetched directly from the SQL database.
func NewNotificationUseCaseWithDB(repo interfaces.NotificationRepository, db *gorm.DB, cfg config.Config, cs cloud.CloudService) service.NotificationUseCase {
	notificationSvc.InitSharedFirebaseApp(cfg.FirebaseProjectID, cfg.FirebaseConfig)
	return &notificationUseCase{
		notificationRepo:           repo,
		fcmPush:                    notificationSvc.NewFCMPushService(),
		db:                         db,
		cloudService:               cs,
		enquiryNotificationHandler: cfg.EnquiryNotificationHandler,
	}
}

// fetchProductImages queries product_item_images for the given product item ID.
// Returns an empty slice (not an error) when not found.
func (uc *notificationUseCase) fetchProductImages(ctx context.Context, productItemID uint) []string {
	if uc.db == nil || productItemID == 0 {
		return nil
	}
	var images []string
	if err := uc.db.WithContext(ctx).
		Raw(`SELECT product_item_images FROM product_items WHERE id = $1`, productItemID).
		Scan(&images).Error; err != nil {
		log.Printf("WARN [notification]: fetchProductImages id=%d: %v", productItemID, err)
	}
	return images
}

// enquiryDataEnricher returns a DataEnricher func that picks productId / userId
// from the Firestore enquiry document, fetches the product image list from
// PostgreSQL, and adds them to the FCM notification data payload.
func (uc *notificationUseCase) enquiryDataEnricher() func(ctx context.Context, docData map[string]interface{}) map[string]string {
	return func(ctx context.Context, docData map[string]interface{}) map[string]string {
		extra := map[string]string{}

		// Resolve productId — documents may use "productId" or "productItemId".
		productItemID := resolveUintField(docData, "productId", "productItemId", "product_id", "product_item_id")
		if productItemID > 0 {
			extra["product_id"] = strconv.FormatUint(uint64(productItemID), 10)

			images := uc.fetchProductImages(ctx, productItemID)
			if len(images) > 0 {
				extra["product_image_url"] = images[0] // primary image
				if b, err := json.Marshal(images); err == nil {
					extra["product_images"] = string(b) // full list as JSON array
				}
			}
		}

		// Also surface userId so receivers know who initiated.
		if uid := resolveUintField(docData, "userId", "user_id", "customerId"); uid > 0 {
			extra["user_id"] = strconv.FormatUint(uint64(uid), 10)
		}
		if uid := resolveUintField(docData, "sellerId", "shop_id", "sellerId", "seller_id", "customerId"); uid > 0 {
			extra["user_id"] = strconv.FormatUint(uint64(uid), 10)
		}

		return extra
	}
}

// resolveUintField tries each field name in order and returns the first numeric
// value it finds in docData, converted to uint.
func resolveUintField(docData map[string]interface{}, fields ...string) uint {
	for _, f := range fields {
		v, ok := docData[f]
		if !ok {
			continue
		}
		switch n := v.(type) {
		case int64:
			if n > 0 {
				return uint(n)
			}
		case float64:
			if n > 0 {
				return uint(n)
			}
		case int:
			if n > 0 {
				return uint(n)
			}
		case string:
			if u, err := strconv.ParseUint(strings.TrimSpace(n), 10, 64); err == nil && u > 0 {
				return uint(u)
			}
		}
	}
	return 0
}

// SaveNotification persists a notification record to the database.
func (uc *notificationUseCase) SaveNotification(ctx context.Context, n request.Notification) error {
	now := time.Now().UTC().Format(time.RFC3339)
	record := domain.Notification{
		SenderType:           domain.UserType(n.SenderType),
		ReceiverType:         domain.UserType(n.ReceiverType),
		SenderID:             n.SenderID,
		Title:                n.Title,
		Message:              n.Message,
		Body:                 n.Body,
		IsRead:               false,
		ReceiverID:           n.ReceiverID,
		ShopID:               n.ShopID,
		OrderID:              n.OrderID,
		ProductID:            n.ProductID,
		OfferID:              n.OfferID,
		CategoryID:           n.CategoryID,
		NotificationMetaData: n.NotificationMetaData,
		Status:               domain.NotificationStatus(n.Status),
		CreatedAt:            now,
		UpdatedAt:            now,
	}
	if err := uc.notificationRepo.SaveNotification(ctx, record); err != nil {
		return fmt.Errorf("save notification: %w", err)
	}
	return nil
}

// GetNotificationsBy returns paginated notifications matching the filter.
func (uc *notificationUseCase) GetNotificationsBy(ctx context.Context, filter request.GetNotification, pagination request.Pagination) ([]domain.Notification, error) {
	notifications, err := uc.notificationRepo.GetNotifications(ctx, filter, pagination)
	if err != nil {
		return nil, fmt.Errorf("get notifications: %w", err)
	}
	return notifications, nil
}

// MarkNotificationAsRead marks a single notification as read.
func (uc *notificationUseCase) MarkNotificationAsRead(ctx context.Context, notificationID string) error {
	if err := uc.notificationRepo.MarkNotificationAsRead(ctx, notificationID); err != nil {
		return fmt.Errorf("mark notification as read: %w", err)
	}
	return nil
}

// RegisterDeviceToken saves the FCM device token to Postgres and syncs it to
// Firestore so that Cloud Functions can also deliver notifications.
func (uc *notificationUseCase) RegisterDeviceToken(ctx context.Context, req request.NotificationDeviceToken) error {
	// Persist in Postgres
	token := domain.NotificationDeviceToken{
		OwnerID:   req.OwnerID,
		OwnerType: req.OwnerType,
		Token:     req.Token,
		Platform:  req.Platform,
		IsActive:  true,
	}
	if err := uc.notificationRepo.SaveDeviceToken(ctx, token); err != nil {
		return fmt.Errorf("save device token: %w", err)
	}

	// Sync to Firestore (best-effort; don't fail the request on Firestore error)
	ownerCollection := ownerTypeToCollection(req.OwnerType)
	if err := uc.fcmPush.SaveTokenToFirestore(ctx, ownerCollection, req.OwnerID, req.Token, req.Platform); err != nil {
		// Log but don't surface Firestore errors to the client
		log.Printf("WARN [RegisterDeviceToken]: Firestore token sync failed for %s/%s: %v", ownerCollection, req.OwnerID, err)
	}
	return nil
}

// UnregisterDeviceToken deactivates a device token on logout or token refresh.
func (uc *notificationUseCase) UnregisterDeviceToken(ctx context.Context, req request.UnregisterDeviceToken) error {
	if err := uc.notificationRepo.DeleteDeviceToken(ctx, req.OwnerID, req.OwnerType, req.Token); err != nil {
		return fmt.Errorf("delete device token: %w", err)
	}

	ownerCollection := ownerTypeToCollection(req.OwnerType)
	if err := uc.fcmPush.DeleteTokenFromFirestore(ctx, ownerCollection, req.OwnerID, req.Token); err != nil {
		_ = err
	}
	return nil
}

// SendPushNotification sends an FCM push to all active devices belonging to ownerID.
// It looks up tokens from Postgres first; on failure it falls back to Firestore.
// delivered is true only when a device was actually reached.
func (uc *notificationUseCase) SendPushNotification(ctx context.Context, req request.SendPushRequest) (bool, error) {
	data := req.Data
	if data == nil {
		data = map[string]string{}
	}
	if req.EventType != "" {
		data["event_type"] = req.EventType
	}

	// Seller FCM tokens are keyed by the SHOP id (Firestore sellers/{shopID} and
	// the device-token rows), but callers such as the admin-portal pass the
	// seller's admin/owner id. Resolve to the shop id so the tokens are actually
	// found — otherwise the push silently reaches no device.
	ownerID := uc.resolveTokenOwnerID(ctx, req.OwnerID, req.OwnerType)

	// Primary path: tokens from Postgres
	tokens, pgErr := uc.notificationRepo.GetActiveTokensByOwner(ctx, ownerID, req.OwnerType)
	var pgSendErr error
	if pgErr == nil && len(tokens) > 0 {
		pgSendErr = uc.fcmPush.SendToTokens(ctx, tokens, req.Title, req.Body, data)
		if pgSendErr == nil {
			return true, nil
		}
		// Every Postgres token was permanently unregistered (owner logged out /
		// app uninstalled). Prune them so they stop causing failures on future
		// sends, then fall through to the Firestore path.
		if errors.Is(pgSendErr, notificationSvc.ErrAllTokensUnreachable) {
			for _, t := range tokens {
				if delErr := uc.notificationRepo.DeleteDeviceToken(ctx, ownerID, req.OwnerType, t); delErr != nil {
					log.Printf("WARN [SendPushNotification]: prune stale token for %s/%s failed: %v", req.OwnerType, ownerID, delErr)
				}
			}
		}
	}

	// Fallback: tokens from Firestore (populated by Cloud Functions or other services)
	ownerCollection := ownerTypeToCollection(req.OwnerType)
	fsErr := uc.fcmPush.SendToOwnerViaFirestore(ctx, ownerCollection, ownerID, req.Title, req.Body, data)
	if fsErr == nil {
		return true, nil
	}

	// Decide whether this is simply "no reachable device right now" (the owner
	// is logged out / has never registered a device) versus a genuine system
	// error. The former must NOT fail the request: an admin firing a
	// notification at a logged-out seller is a successful no-op — there is no
	// offline queue for direct token pushes, so it is simply not delivered.
	postgresNoDevice := pgErr == nil &&
		(len(tokens) == 0 || errors.Is(pgSendErr, notificationSvc.ErrAllTokensUnreachable))
	firestoreNoDevice := errors.Is(fsErr, notificationSvc.ErrNoActiveTokens) ||
		errors.Is(fsErr, notificationSvc.ErrAllTokensUnreachable)

	if postgresNoDevice && firestoreNoDevice {
		log.Printf("INFO [SendPushNotification]: no active device for %s %q (token owner %q) — nothing delivered (owner likely logged out)", req.OwnerType, req.OwnerID, ownerID)
		return false, nil
	}

	// A genuine error occurred on at least one path (DB failure, FCM transport
	// or auth error) — surface it.
	if pgErr != nil {
		return false, fmt.Errorf("failed to send push notification: postgres: %v; firestore: %v", pgErr, fsErr)
	}
	if pgSendErr != nil {
		return false, fmt.Errorf("failed to send push notification: postgres tokens: %v; firestore: %v", pgSendErr, fsErr)
	}
	return false, fsErr
}

// resolveTokenOwnerID maps a push target to the id its FCM tokens are actually
// stored under. Seller tokens live under the SHOP id (sellers/{shopID}); callers
// (e.g. the admin-portal) may pass either the shop id OR the seller's
// admin/owner id, so we match on both. Non-seller owners (users) are keyed by
// their own id and pass through unchanged. Any miss falls back to the input so
// behaviour never regresses.
func (uc *notificationUseCase) resolveTokenOwnerID(ctx context.Context, ownerID, ownerType string) string {
	if ownerType != "seller" || ownerID == "" || uc.db == nil {
		return ownerID
	}
	var shopID string
	err := uc.db.WithContext(ctx).
		Table("shop_details").
		Select("id").
		Where("id = ? OR admin_id = ?", ownerID, ownerID).
		Limit(1).
		Scan(&shopID).Error
	if err == nil && shopID != "" {
		return shopID
	}
	return ownerID
}

// SendBroadcast delivers a notification to a whole audience via an FCM topic.
// One call reaches every subscribed device regardless of login state.
func (uc *notificationUseCase) SendBroadcast(ctx context.Context, req request.SendBroadcastRequest) error {
	topic := req.Audience
	if topic == "" {
		topic = "all_users" // default audience: all customer-app devices
	}
	data := req.Data
	if data == nil {
		data = map[string]string{}
	}
	if err := uc.fcmPush.SendToTopic(ctx, topic, req.Title, req.Body, data); err != nil {
		return fmt.Errorf("failed to broadcast to topic %q: %w", topic, err)
	}
	return nil
}

// SendPushToUserOnOrderUpdate is a convenience helper called by the order usecase
// after an order status change.  It builds the payload and delegates to SendPushNotification.
func SendPushToUserOnOrderUpdate(ctx context.Context, uc service.NotificationUseCase, userID string, orderID string, newStatus string) {
	req := request.SendPushRequest{
		OwnerID:   userID,
		OwnerType: "user",
		Title:     orderStatusTitle(newStatus),
		Body:      orderStatusBody(newStatus, orderID),
		EventType: "order_status_changed",
		Data: map[string]string{
			"order_id": orderID,
			"status":   newStatus,
		},
	}
	// Fire-and-forget; don't block the order flow
	go func() {
		_, _ = uc.SendPushNotification(context.Background(), req)
	}()
}

// SendPushToSellerOnNewOrder notifies a seller when a new order is placed for their shop.
func SendPushToSellerOnNewOrder(ctx context.Context, uc service.NotificationUseCase, shopOwnerID string, orderID string) {
	req := request.SendPushRequest{
		OwnerID:   shopOwnerID,
		OwnerType: "seller",
		Title:     "New Order Received!",
		Body:      fmt.Sprintf("Order %s has been placed. Prepare for dispatch.", orderID),
		EventType: "new_order",
		Data: map[string]string{
			"order_id": orderID,
		},
	}
	go func() {
		_, _ = uc.SendPushNotification(context.Background(), req)
	}()
}

// StartFirestoreWatcher starts background Firestore listeners that send FCM
// push notifications when monitored document fields change.
//
// rules may be nil — in that case the default e-commerce rules are used.
//
// Enquiry handling is controlled by ENQUIRY_NOTIFICATION_HANDLER:
//   "server" (default / unset) — this process watches the enquiry collection.
//                                Use this when no Cloud Function is deployed.
//   "cf"                       — skip the enquiry watcher here; the deployed
//                                Cloud Function (ProcessEnquiryUpdate/Create)
//                                is the sole handler. Prevents double delivery.
//
// The method returns as soon as the watcher goroutines are launched; they run
// until ctx is cancelled.
func (uc *notificationUseCase) StartFirestoreWatcher(ctx context.Context, rules []notificationSvc.WatchRule) error {
	if len(rules) == 0 {
		rules = []notificationSvc.WatchRule{
			notificationSvc.DefaultOrderRule(),
			notificationSvc.DefaultProductRule(),
			notificationSvc.DefaultShopRule(),
		}

		// Include the enquiry watcher unless the operator has delegated enquiry
		// notifications to a Cloud Function (ENQUIRY_NOTIFICATION_HANDLER=cf).
		if !uc.isCloudFunctionEnquiryHandler() {
			enquiryRule := notificationSvc.DefaultEnquiryRule()
			if uc.db != nil {
				enquiryRule.DataEnricher = uc.enquiryDataEnricher()
				enquiryRule.OnCreate = notificationSvc.NewAvailabilityNormalizer(uc.enquiryModeLookup())
			}
			rules = append(rules, enquiryRule)
			log.Println("INFO [FirestoreWatcher]: enquiry rule enabled (ENQUIRY_NOTIFICATION_HANDLER=server)")
		} else {
			log.Println("INFO [FirestoreWatcher]: enquiry rule disabled — delegated to Cloud Function (ENQUIRY_NOTIFICATION_HANDLER=cf)")
		}
	}

	watcher := notificationSvc.NewFirestoreWatcher(uc.fcmPush, rules...)
	return watcher.Start(ctx)
}

func (uc *notificationUseCase) isCloudFunctionEnquiryHandler() bool {
	mode := strings.Trim(strings.TrimSpace(uc.enquiryNotificationHandler), `"'`)
	return strings.EqualFold(mode, "cf")
}

// --- helpers ---

func ownerTypeToCollection(ownerType string) string {
	if ownerType == "seller" {
		return "sellers"
	}
	return "users"
}

func orderStatusTitle(status string) string {
	titles := map[string]string{
		"order placed":     "Order Confirmed!",
		"payment pending":  "Payment Required",
		"order cancelled":  "Order Cancelled",
		"order delivered":  "Order Delivered!",
		"return requested": "Return Requested",
		"return approved":  "Return Approved",
		"return cancelled": "Return Cancelled",
		"order returned":   "Order Returned",
	}
	if t, ok := titles[status]; ok {
		return t
	}
	return "Order Update"
}

func orderStatusBody(status string, orderID string) string {
	bodies := map[string]string{
		"order placed":     fmt.Sprintf("Your order %s has been confirmed and is being processed.", orderID),
		"payment pending":  fmt.Sprintf("Complete payment for order %s to confirm your order.", orderID),
		"order cancelled":  fmt.Sprintf("Your order %s has been cancelled.", orderID),
		"order delivered":  fmt.Sprintf("Your order %s has been delivered. Enjoy!", orderID),
		"return requested": fmt.Sprintf("Return request for order %s is being reviewed.", orderID),
		"return approved":  fmt.Sprintf("Your return for order %s has been approved.", orderID),
		"return cancelled": fmt.Sprintf("Return for order %s was declined. Contact support for help.", orderID),
		"order returned":   fmt.Sprintf("Your order %s has been returned and refund initiated.", orderID),
	}
	if b, ok := bodies[status]; ok {
		return b
	}
	return fmt.Sprintf("Your order #%s status has changed to: %s", orderID, status)
}

// enquiryModeLookup resolves a product item's enquiry mode from its department,
// category and sub-category, for turning Food & Dining price enquiries into
// availability enquiries whichever app created them.
func (uc *notificationUseCase) enquiryModeLookup() notificationSvc.TaxonomyLookup {
	resolver := newEnquiryResolver(uc.db)
	return func(ctx context.Context, productID string) (string, bool) {
		if resolver == nil || uc.db == nil {
			return "", false
		}
		var row struct {
			DepartmentID  string
			CategoryID    string
			SubCategoryID string
		}
		res := uc.db.WithContext(ctx).Raw(
			`SELECT COALESCE(department_id,'') AS department_id, COALESCE(category_id,'') AS category_id,
			        COALESCE(sub_category_id,'') AS sub_category_id
			 FROM product_items WHERE id = ?`, productID).Scan(&row)
		if res.Error != nil || res.RowsAffected == 0 {
			if res.Error != nil {
				log.Printf("WARN [notification]: enquiry mode lookup product=%s: %v", productID, res.Error)
			}
			return "", false
		}
		return resolver.ModeFor(ctx, row.DepartmentID, row.CategoryID, row.SubCategoryID), true
	}
}
