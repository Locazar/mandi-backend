package repository

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/service/crypto"
	"github.com/rohit221990/mandi-backend/pkg/utils"
	"gorm.io/gorm"
)

// NotificationService abstracts sending notifications.
type NotificationService interface {
	SendNotification(userID string, message string) error
}

// noopNotificationService is a placeholder implementation; replace with real logic.
type noopNotificationService struct{}

func (n *noopNotificationService) SendNotification(userID string, message string) error {
	// TODO: integrate actual notification provider (email, SMS, push, etc.)
	return nil
}

// notificationService is a package-level variable used by repository methods.
var notificationService NotificationService = &noopNotificationService{}

type adminDatabase struct {
	DB  *gorm.DB
	enc *crypto.Service
}

func NewAdminRepository(DB *gorm.DB, enc *crypto.Service) interfaces.AdminRepository {
	return &adminDatabase{DB: DB, enc: enc}
}

// shopPIIKeys are the UpdateShop map keys whose values must be encrypted at rest.
var shopPIIKeys = map[string]bool{
	"BankAccountNumber":    true,
	"BankIFSC":             true,
	"PanNumber":            true,
	"ITRDocuments":         true,
	"Document_Value":       true,
	"ShopVerificationDocs": true,
}

// validShopUpdateColumns allowlists the shop_details columns that
// UpdateShop's fallback case may write to. A caller-supplied key that isn't
// one of the switch's explicit (fixed, safe) cases above and isn't in this
// set is rejected rather than used as-is.
//
// Every entry here is a column a real caller sends today: seller-app's
// profile edit form (shop_name, owner_name, address_line1, address_line2,
// city, state, country, pincode), its "use current location" and
// phone-visibility actions (latitude, longitude, phone_visible_consent),
// and admin-portal's per-shop WhatsApp link dialog (whatsapp_share_link).
// Extend this set — don't reintroduce the open fallback — if a new field is
// wired to send a snake_case key straight through.
var validShopUpdateColumns = map[string]bool{
	"shop_name":             true,
	"owner_name":            true,
	"address_line1":         true,
	"address_line2":         true,
	"city":                  true,
	"state":                 true,
	"country":               true,
	"pincode":               true,
	"latitude":              true,
	"longitude":             true,
	"phone_visible_consent": true,
	"whatsapp_share_link":   true,
}

// encrypt seals a non-empty PII value for storage. Empty values pass through.
func (c *adminDatabase) encrypt(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	return c.enc.Encrypt(plain)
}

// decrypt opens a stored PII value. Empty values pass through. Values that are
// not in the keyed-ciphertext format (e.g. legacy plaintext) are returned
// as-is so reads remain resilient during rollout.
func (c *adminDatabase) decrypt(stored string) string {
	if stored == "" {
		return ""
	}
	if plain, err := c.enc.Decrypt(stored); err == nil {
		return plain
	}
	return stored
}

// decryptAdminPII decrypts the encrypted-at-rest fields of an admin in place.
func (c *adminDatabase) decryptAdminPII(admin *domain.Admin) {
	admin.BankAccountNumber = c.decrypt(admin.BankAccountNumber)
	admin.BankIFSC = c.decrypt(admin.BankIFSC)
	admin.PAN = c.decrypt(admin.PAN)
}

// decryptShopPII decrypts the encrypted-at-rest fields of a shop in place.
func (c *adminDatabase) decryptShopPII(shop *domain.ShopDetails) {
	shop.BankAccountNumber = c.decrypt(shop.BankAccountNumber)
	shop.BankIFSC = c.decrypt(shop.BankIFSC)
	shop.PanNumber = c.decrypt(shop.PanNumber)
	shop.ITRDocuments = c.decrypt(shop.ITRDocuments)
	shop.Document_Value = c.decrypt(shop.Document_Value)
	shop.ShopVerificationDocs = c.decrypt(shop.ShopVerificationDocs)
}

func (c *adminDatabase) FindAdminByEmail(ctx context.Context, email string) (domain.Admin, error) {

	var admin domain.Admin
	err := c.DB.Raw("SELECT * FROM admins WHERE email = $1", email).Scan(&admin).Error
	if err != nil {
		return admin, err
	}
	if admin.ID == "" {
		return admin, gorm.ErrRecordNotFound
	}
	c.decryptAdminPII(&admin)
	return admin, nil
}

func (c *adminDatabase) FindAdminByPhone(ctx context.Context, phone string) (domain.Admin, error) {
	fmt.Printf("Finding admin by phone number: %s\n", phone)
	var admin domain.Admin
	err := c.DB.Raw("SELECT * FROM admins WHERE mobile = $1", phone).Scan(&admin).Error
	if err != nil {
		return admin, err
	}
	if admin.ID == "" {
		return admin, gorm.ErrRecordNotFound
	}
	c.decryptAdminPII(&admin)
	return admin, nil
}

func (c *adminDatabase) FindAdminWithShopVerificationByPhone(ctx context.Context, phone string) (domain.Admin, domain.ShopVerification, error) {
	var admin domain.Admin
	var shopVerification domain.ShopVerification

	// First get admin data
	query := `SELECT a.id, a.full_name, a.email, a.password, a.address_line1, a.address_line2, 
		a.city, a.state, a.country, a.pincode, a.mobile, a.latitude, a.longitude,
		a.payment_status, a.payment_type, a.payment_date, a.start_date, a.expiry_date,
		a.bank_account_number, a.bank_ifsc, a.pan, a.aadhaar_last4, a.aadhaar_verified, a.agree_to_terms,
		a.created_at, a.updated_at, a.verified_seller, a.status
	FROM admins a
	WHERE a.mobile = $1`

	err := c.DB.Raw(query, phone).Scan(&admin).Error
	if err != nil {
		return admin, shopVerification, err
	}
	if admin.ID == "" {
		return admin, shopVerification, gorm.ErrRecordNotFound
	}
	c.decryptAdminPII(&admin)
	// Then get shop verification data
	shopQuery := `SELECT sv.id, sv.admin_id, sv.shop_id, sv.shop_name, sv.verification_status,
		sv.remarks, sv.agent_id, sv.created_at, sv.updated_at
	FROM shop_verifications sv
	WHERE sv.admin_id = $1`

	// admin.ID is already a string typed-prefix ID
	adminIDStr := admin.ID
	shopErr := c.DB.Raw(shopQuery, adminIDStr).Scan(&shopVerification).Error
	// Shop verification might not exist, so don't treat as error
	if shopErr != nil {
	}

	return admin, shopVerification, nil
}

func (c *adminDatabase) SaveAdmin(ctx context.Context, admin domain.Admin) (domain.Admin, error) {
	admin.AdminID = utils.GenerateAdminID()
	if admin.UserName == "" {
		admin.UserName = utils.GenerateRandomUserName("seller")
	}
	encBankAccount, err := c.encrypt(admin.BankAccountNumber)
	if err != nil {
		return domain.Admin{}, err
	}
	encBankIFSC, err := c.encrypt(admin.BankIFSC)
	if err != nil {
		return domain.Admin{}, err
	}
	encPAN, err := c.encrypt(admin.PAN)
	if err != nil {
		return domain.Admin{}, err
	}

	tx := c.DB.Begin()
	if tx.Error != nil {
		return domain.Admin{}, tx.Error
	}
	// Generate typed-prefix ID before INSERT (raw SQL bypasses BeforeCreate hook).
	if admin.ID == "" {
		admin.ID = domain.NewID(domain.PrefixAdmin)
	}
	// admins_status_check only allows 'active'|'inactive'|'suspended' — the
	// Go zero value ("") isn't one of them, so every caller that doesn't
	// explicitly set Status (e.g. platform-user creation) would otherwise
	// violate the check constraint on insert.
	if admin.Status == "" {
		admin.Status = domain.AdminStatusActive
	}
	// role has a DB column default of 'super_admin' (migration 000007), and
	// this column used to be missing from the INSERT below entirely, so
	// every caller that left Role unset (e.g. seller/customer self-signup —
	// role is a platform-user-only concept, intentionally never set for
	// these) silently got 'super_admin' from that column default — a real
	// seller-to-super-admin privilege escalation bug. Now explicitly
	// inserting admin.Role (empty string for sellers/customers) sidesteps
	// the column default entirely, since DEFAULT only applies when a column
	// is omitted from the INSERT, not when explicitly set to "".

	// First insert into admins table
	query := `INSERT INTO admins (id, full_name, email, mobile, password, user_name,
		address_line1, address_line2, city, state, country, pincode,
		bank_account_number, bank_ifsc, pan, aadhaar_last4, aadhaar_verified,
		verified_seller, status, role, referral_coupon_id, latitude, longitude, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11,
		$12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25)`

	err = tx.Exec(query, admin.ID, admin.FullName, admin.Email, admin.Mobile, admin.Password, admin.UserName,
		admin.AddressLine1, admin.AddressLine2, admin.City, admin.State, admin.Country, admin.Pincode,
		encBankAccount, encBankIFSC, encPAN, admin.AadhaarLast4, admin.AadhaarVerified,
		admin.VerifiedSeller, admin.Status, admin.Role, admin.ReferralCouponID, admin.Latitude, admin.Longitude, time.Now(), time.Now()).Error
	if err != nil {
		tx.Rollback()
		return domain.Admin{}, err
	}

	// Commit transaction after admin insert only
	if err := tx.Commit().Error; err != nil {
		return domain.Admin{}, err
	}

	return admin, nil
}

func (c *adminDatabase) FindAllUser(ctx context.Context, pagination request.Pagination) (users []response.User, err error) {

	limit := pagination.Limit
	offset := pagination.Offset

	query := `SELECT * FROM users ORDER BY created_at DESC LIMIT $1 OFFSET $2`
	err = c.DB.Raw(query, limit, offset).Scan(&users).Error

	return users, err
}

// sales report from order // !add  product wise report
func (c *adminDatabase) CreateFullSalesReport(ctc context.Context, salesReq request.SalesReport) (salesReport []response.SalesReport, err error) {

	limit := salesReq.Pagination.Limit
	offset := salesReq.Pagination.Offset

	query := `SELECT u.first_name, u.email,  so.id AS shop_order_id, so.user_id, so.order_date,
	so.order_total_amount_minor AS order_total_price, so.discount_amount_minor AS discount,
	so.status AS order_status, pm.payment_type FROM shop_orders so
	INNER JOIN  payment_methods pm ON so.payment_method_id = pm.id
	INNER JOIN users u ON so.user_id = u.id
	WHERE order_date >= $1 AND order_date <= $2
	ORDER BY so.order_date LIMIT  $3 OFFSET $4`

	err = c.DB.Raw(query, salesReq.StartDate, salesReq.EndDate, limit, offset).Scan(&salesReport).Error

	return
}

// stock side
func (c *adminDatabase) FindStockBySKU(ctx context.Context, sku string) (stock response.Stock, err error) {
	query := `SELECT p.name AS product_name, vo.value AS variation_value  
	FROM product_items pi 
	INNER JOIN products p ON p.id = pi.product_id 
	INNER JOIN product_configurations pc ON pc.product_item_id = pi.id 
	INNER JOIN variation_options vo ON vo.id = pc.variation_option_id
	WHERE pi.sku = $1`

	err = c.DB.Raw(query, sku).Scan(&stock).Error

	return stock, err
}

func (c *adminDatabase) VerifyShop(ctx context.Context, shopVerification request.ShopVerification, verified bool, live bool) error {
	// The shop_details row already exists from onboarding — verification
	// updates it by its own id, not by the calling admin's id (the caller
	// is the platform admin performing verification, not the shop owner).
	//
	// shop_verification_status ($1) is the admin's Verified badge decision.
	// shop_status drives customer visibility and follows $8 (live, computed
	// in the usecase): the shop goes live ('active') when its mandatory checks
	// pass or the admin marked it verified. Otherwise it stays 'under_review'
	// (hidden). A 'suspended' shop is a separate moderation state and is never
	// silently re-activated by a verify save.
	updateQuery := `UPDATE shop_details SET
	shop_verification_status = $1,
	photo_shop_verification = $2,
	business_doc_verification = $3,
	identity_doc_verification = $4,
	address_proof_verification = $5,
	shop_status = CASE
		WHEN $8 THEN 'active'
		WHEN shop_status = 'suspended' THEN 'suspended'
		ELSE 'under_review'
	END,
	updated_at = $6
	WHERE id = $7`
	result := c.DB.Exec(updateQuery, verified, shopVerification.Photo_Shop_Verification, shopVerification.Business_Doc_Verification, shopVerification.Identity_Doc_Verification, shopVerification.Address_Proof_Verification, time.Now(), shopVerification.ShopId, live)
	if result.Error != nil {
		return fmt.Errorf("failed to update shop details for shop %s: %v", shopVerification.ShopId, result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("shop not found: %s", shopVerification.ShopId)
	}
	return nil
}

// SubmitShopForReview records the seller's self-reported document flags and
// moves shop_status to under_review. It deliberately never touches
// shop_verification_status — that flag (and shop_status = active/rejected)
// is only ever set by an admin's explicit ApproveShop/RejectShop decision.
// 'active' and 'suspended' are preserved: a resubmit must not silently
// re-open a suspended seller, nor knock an already-live shop back into review.
func (c *adminDatabase) SubmitShopForReview(ctx context.Context, shopVerification request.ShopVerification) error {
	updateQuery := `UPDATE shop_details SET
	shop_status = CASE WHEN shop_status IN ($1, $2) THEN shop_status ELSE $3 END,
	photo_shop_verification = $4,
	business_doc_verification = $5,
	identity_doc_verification = $6,
	address_proof_verification = $7,
	updated_at = $8
	WHERE id = $9`
	result := c.DB.Exec(updateQuery,
		string(domain.ShopStatusActive), string(domain.ShopStatusSuspended), string(domain.ShopStatusUnderReview),
		shopVerification.Photo_Shop_Verification, shopVerification.Business_Doc_Verification,
		shopVerification.Identity_Doc_Verification, shopVerification.Address_Proof_Verification,
		time.Now(), shopVerification.ShopId)
	if result.Error != nil {
		return fmt.Errorf("failed to submit shop %s for review: %v", shopVerification.ShopId, result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("shop not found: %s", shopVerification.ShopId)
	}
	return nil
}

// ApproveShop sets the shop live: shop_status = active, verification flags
// all true, any prior rejection remark cleared.
func (c *adminDatabase) ApproveShop(ctx context.Context, shopID string) error {
	updateQuery := `UPDATE shop_details SET
	shop_status = $1,
	shop_verification_status = TRUE,
	photo_shop_verification = TRUE,
	business_doc_verification = TRUE,
	identity_doc_verification = TRUE,
	address_proof_verification = TRUE,
	shop_verification_remarks = '',
	updated_at = $2
	WHERE id = $3`
	result := c.DB.Exec(updateQuery, string(domain.ShopStatusActive), time.Now(), shopID)
	if result.Error != nil {
		return fmt.Errorf("failed to approve shop %s: %v", shopID, result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("shop not found: %s", shopID)
	}
	return nil
}

// RejectShop records the admin's decision not to approve the shop, along
// with the remark explaining why so the seller can act on it and resubmit.
func (c *adminDatabase) RejectShop(ctx context.Context, shopID, remark string) error {
	updateQuery := `UPDATE shop_details SET
	shop_status = $1,
	shop_verification_status = FALSE,
	shop_verification_remarks = $2,
	updated_at = $3
	WHERE id = $4`
	result := c.DB.Exec(updateQuery, string(domain.ShopStatusRejected), remark, time.Now(), shopID)
	if result.Error != nil {
		return fmt.Errorf("failed to reject shop %s: %v", shopID, result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("shop not found: %s", shopID)
	}
	return nil
}

func (c *adminDatabase) CreateAdvertisement(ctx context.Context, ad domain.Advertisement) (domain.Advertisement, error) {
	ad.ID = domain.NewID(domain.PrefixAdvertisement)
	if ad.Audience == "" {
		ad.Audience = domain.AdvertisementAudienceCustomer
	}
	query := `INSERT INTO advertisements
		(id, title, content, image_url, target_url, start_date, end_date, created_at, updated_at,
		 created_by_admin, admin_id, area_targeted, pincode_targeted, phone, latitude, longitude, distance_km,
		 status, priority, audience, department_id, category_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)`

	err := c.DB.Exec(query,
		ad.ID, ad.Title, ad.Content, ad.ImageURL, ad.TargetURL,
		ad.StartDate, ad.EndDate, time.Now(), time.Now(),
		ad.CreatedByAdmin, ad.AdminID,
		ad.AreaTargeted, ad.PincodeTargeted, ad.Phone, ad.Latitude, ad.Longitude, ad.DistanceKM,
		ad.Status, ad.Priority, ad.Audience, ad.DepartmentID, ad.CategoryID,
	).Error

	return ad, err
}

func (c *adminDatabase) GetAllAdvertisements(ctx context.Context, pagination request.Pagination, filter domain.AdvertisementFilter) (ads []domain.Advertisement, err error) {
	var conditions []string
	var args []interface{}

	if filter.DepartmentID != "" {
		conditions = append(conditions, fmt.Sprintf("department_id = $%d", len(args)+1))
		args = append(args, filter.DepartmentID)
	}
	if filter.CategoryID != "" {
		conditions = append(conditions, fmt.Sprintf("category_id = $%d", len(args)+1))
		args = append(args, filter.CategoryID)
	}
	if filter.PincodeTargeted != "" {
		conditions = append(conditions, fmt.Sprintf("pincode_targeted = $%d", len(args)+1))
		args = append(args, filter.PincodeTargeted)
	}
	if filter.Status != "" {
		conditions = append(conditions, fmt.Sprintf("status = $%d", len(args)+1))
		args = append(args, string(filter.Status))
	}
	if filter.Audience != "" {
		conditions = append(conditions, fmt.Sprintf("audience = $%d", len(args)+1))
		args = append(args, string(filter.Audience))
	}
	if filter.Priority != "" {
		conditions = append(conditions, fmt.Sprintf("priority = $%d", len(args)+1))
		args = append(args, string(filter.Priority))
	}
	if filter.AdminID != "" {
		conditions = append(conditions, fmt.Sprintf("admin_id = $%d", len(args)+1))
		args = append(args, filter.AdminID)
	}
	if !filter.StartDateFrom.IsZero() {
		conditions = append(conditions, fmt.Sprintf("start_date >= $%d", len(args)+1))
		args = append(args, filter.StartDateFrom)
	}
	if !filter.EndDateTo.IsZero() {
		conditions = append(conditions, fmt.Sprintf("end_date <= $%d", len(args)+1))
		args = append(args, filter.EndDateTo)
	}
	if filter.FilterLatitude != 0 && filter.FilterLongitude != 0 && filter.DistanceKM > 0 {
		n := len(args) + 1
		conditions = append(conditions, fmt.Sprintf(
			`(6371 * acos(cos(radians($%d)) * cos(radians(latitude)) * cos(radians(longitude) - radians($%d)) + sin(radians($%d)) * sin(radians(latitude)))) <= $%d`,
			n, n+1, n+2, n+3,
		))
		args = append(args, filter.FilterLatitude, filter.FilterLongitude, filter.FilterLatitude, filter.DistanceKM)
	}

	where := ""
	if len(conditions) > 0 {
		where = "WHERE " + strings.Join(conditions, " AND ")
	}

	limitN := len(args) + 1
	offsetN := len(args) + 2
	query := fmt.Sprintf(
		`SELECT * FROM advertisements %s ORDER BY created_at DESC LIMIT $%d OFFSET $%d`,
		where, limitN, offsetN,
	)
	args = append(args, int(pagination.Limit), int(pagination.Offset))

	log.Printf("[GetAllAdvertisements] query: %s | args: %v", query, args)
	err = c.DB.WithContext(ctx).Raw(query, args...).Scan(&ads).Error
	return ads, err
}

func (c *adminDatabase) UpdateAdvertisement(ctx context.Context, ad domain.Advertisement) (domain.Advertisement, error) {
	query := `UPDATE advertisements SET
		title = $1, content = $2, image_url = $3, target_url = $4,
		start_date = $5, end_date = $6, updated_at = $7,
		area_targeted = $8, pincode_targeted = $9,
		latitude = $10, longitude = $11, distance_km = $12,
		status = $13, priority = $14,
		audience = $15, department_id = $16, category_id = $17, phone = $18
		WHERE id = $19`

	err := c.DB.Exec(query,
		ad.Title, ad.Content, ad.ImageURL, ad.TargetURL,
		ad.StartDate, ad.EndDate, time.Now(),
		ad.AreaTargeted, ad.PincodeTargeted, ad.Latitude, ad.Longitude, ad.DistanceKM,
		ad.Status, ad.Priority,
		ad.Audience, ad.DepartmentID, ad.CategoryID, ad.Phone,
		ad.ID,
	).Error

	return ad, err
}

func (c *adminDatabase) DeleteAdvertisement(ctx context.Context, advertisementID string) error {
	query := `DELETE FROM advertisements WHERE id = $1`
	err := c.DB.Exec(query, advertisementID).Error

	return err
}

func (c *adminDatabase) GetAdvertisementByID(ctx context.Context, advertisementID string) (domain.Advertisement, error) {
	var ad domain.Advertisement
	query := `SELECT * FROM advertisements WHERE id = $1`
	err := c.DB.Raw(query, advertisementID).Scan(&ad).Error
	return ad, err
}

func (c *adminDatabase) GetActiveAdvertisements(ctx context.Context) ([]domain.Advertisement, error) {
	var ads []domain.Advertisement
	// start_date must be <= NOW (ad has already started or starts today)
	// end_date must be >= today midnight (ad is still valid today — not expired yesterday)
	query := `SELECT * FROM advertisements
		WHERE status = 'active'
		  AND start_date <= NOW()
		  AND end_date   >= DATE_TRUNC('day', NOW())
		ORDER BY
		  CASE priority WHEN 'high' THEN 1 WHEN 'medium' THEN 2 ELSE 3 END,
		  created_at DESC`
	err := c.DB.Raw(query).Scan(&ads).Error
	return ads, err
}

func (c *adminDatabase) GetActiveAdvertisementsFiltered(ctx context.Context, filter domain.AdvertisementFilter) ([]domain.Advertisement, error) {
	var ads []domain.Advertisement

	// start_date <= NOW: ad has started
	// end_date >= today midnight: ad is still valid today (not expired yesterday)
	query := `SELECT * FROM advertisements
		WHERE status = 'active'
		  AND start_date <= NOW()
		  AND end_date   >= DATE_TRUNC('day', NOW())`
	args := []interface{}{}
	argIdx := 1

	// Audience filter:
	// - 'seller'   ads → only seller app
	// - 'customer' ads → customer app AND seller app (it's the default/general audience)
	// - '' / NULL  ads → everyone
	// So: seller app sees seller + customer + empty; customer app sees customer + empty.
	if filter.AppType == domain.AdvertisementAudienceSeller {
		// Seller app: show seller-targeted, customer-targeted (default/general), and untargeted ads.
		query += " AND (audience = 'seller' OR audience = 'customer' OR audience IS NULL OR audience = '')"
	} else if filter.AppType == domain.AdvertisementAudienceCustomer {
		// Customer app: show customer-targeted and untargeted ads.
		query += " AND (audience = 'customer' OR audience IS NULL OR audience = '')"
	}
	// If AppType is empty, no audience filter applied — return all.

	// Location filter logic:
	//   An ad passes if ANY of these is true:
	//   1. Ad has no geo and no pincode targeting (global ad — shown everywhere)
	//   2. Geo provided and ad is within range (Haversine)
	//   3. Pincode provided and ad's pincode_targeted matches
	//
	// This means an ad targeted by pincode will always match when the user's
	// pincode matches, even when lat/lng are also present, and vice-versa.
	hasGeo := filter.Latitude != 0 && filter.Longitude != 0 && filter.RadiusKM > 0
	hasPincode := filter.Pincode != ""

	if hasGeo && hasPincode {
		query += fmt.Sprintf(`
		  AND (
		    -- Global ad: no geo and no pincode targeting
		    ((latitude = 0 AND longitude = 0) AND (pincode_targeted IS NULL OR pincode_targeted = ''))
		    OR
		    -- Geo match: ad has a location and user is within range
		    (latitude != 0 AND longitude != 0 AND (
		      distance_km = 0
		      OR (6371 * acos(
		        cos(radians($%d)) * cos(radians(latitude)) *
		        cos(radians(longitude) - radians($%d)) +
		        sin(radians($%d)) * sin(radians(latitude))
		      )) <= LEAST(distance_km, $%d)
		    ))
		    OR
		    -- Pincode match: ad targets this pincode
		    (pincode_targeted IS NOT NULL AND pincode_targeted != '' AND pincode_targeted = $%d)
		  )`, argIdx, argIdx+1, argIdx+2, argIdx+3, argIdx+4)
		args = append(args, filter.Latitude, filter.Longitude, filter.Latitude, filter.RadiusKM, filter.Pincode)
		argIdx += 5
	} else if hasGeo {
		query += fmt.Sprintf(`
		  AND (
		    ((latitude = 0 AND longitude = 0) AND (pincode_targeted IS NULL OR pincode_targeted = ''))
		    OR (latitude != 0 AND longitude != 0 AND (
		      distance_km = 0
		      OR (6371 * acos(
		        cos(radians($%d)) * cos(radians(latitude)) *
		        cos(radians(longitude) - radians($%d)) +
		        sin(radians($%d)) * sin(radians(latitude))
		      )) <= LEAST(distance_km, $%d)
		    ))
		  )`, argIdx, argIdx+1, argIdx+2, argIdx+3)
		args = append(args, filter.Latitude, filter.Longitude, filter.Latitude, filter.RadiusKM)
		argIdx += 4
	} else if hasPincode {
		// Pincode-only: ads with no pincode AND no geo targeting are global and always included.
		query += fmt.Sprintf(`
		  AND (
		    ((pincode_targeted IS NULL OR pincode_targeted = '') AND (latitude = 0 AND longitude = 0))
		    OR pincode_targeted = $%d
		  )`, argIdx)
		args = append(args, filter.Pincode)
		argIdx++
	}
	// If neither geo nor pincode is provided, no location filter is applied.

	query += ` ORDER BY CASE priority WHEN 'high' THEN 1 WHEN 'medium' THEN 2 ELSE 3 END, created_at DESC`

	err := c.DB.Raw(query, args...).Scan(&ads).Error
	return ads, err
}

// Advertisement Requests (seller-raised)

func (c *adminDatabase) CreateAdvertisementRequest(ctx context.Context, req domain.AdvertisementRequest) (domain.AdvertisementRequest, error) {
	req.ID = domain.NewID(domain.PrefixAdvertRequest)
	if req.Status == "" {
		req.Status = domain.AdvertRequestStatusPending
	}
	query := `INSERT INTO advertisement_requests
		(id, admin_id, shop_id, title, content, start_date, end_date, plan_key, price_minor, status, admin_comment, created_at, updated_at)
		VALUES ($1,$2,$3,NULLIF($4,''),$5,$6,$7,$8,$9,$10,$11,NOW(),NOW())`
	err := c.DB.WithContext(ctx).Exec(query,
		req.ID, req.AdminID, req.ShopID, req.Title, req.Content,
		req.StartDate, req.EndDate, req.PlanKey, req.PriceMinor,
		req.Status, req.AdminComment,
	).Error
	return req, err
}

func (c *adminDatabase) GetAllAdvertisementRequests(ctx context.Context, pagination request.Pagination, adminID string) ([]domain.AdvertisementRequest, error) {
	var requests []domain.AdvertisementRequest
	query := `SELECT ar.*, COALESCE(sd.shop_name, '') AS shop_name
		FROM advertisement_requests ar
		LEFT JOIN shop_details sd ON sd.id = ar.shop_id
		WHERE ($1 = '' OR ar.admin_id = $1)
		ORDER BY ar.created_at DESC
		LIMIT $2 OFFSET $3`
	err := c.DB.WithContext(ctx).Raw(query, adminID, pagination.Limit, pagination.Offset).Scan(&requests).Error
	return requests, err
}

func (c *adminDatabase) GetAdvertisementRequestByID(ctx context.Context, requestID string) (domain.AdvertisementRequest, error) {
	var req domain.AdvertisementRequest
	query := `SELECT ar.*, COALESCE(sd.shop_name, '') AS shop_name
		FROM advertisement_requests ar
		LEFT JOIN shop_details sd ON sd.id = ar.shop_id
		WHERE ar.id = $1`
	err := c.DB.WithContext(ctx).Raw(query, requestID).Scan(&req).Error
	if err == nil && req.ID == "" {
		return req, gorm.ErrRecordNotFound
	}
	return req, err
}

func (c *adminDatabase) UpdateAdvertisementRequest(ctx context.Context, req domain.AdvertisementRequest) (domain.AdvertisementRequest, error) {
	query := `UPDATE advertisement_requests
		SET title = $2, content = $3, start_date = $4, end_date = $5,
		    plan_key = $6, price_minor = $7, status = $8, admin_comment = $9, updated_at = NOW()
		WHERE id = $1`
	result := c.DB.WithContext(ctx).Exec(query,
		req.ID, req.Title, req.Content, req.StartDate, req.EndDate,
		req.PlanKey, req.PriceMinor, req.Status, req.AdminComment,
	)
	if result.Error != nil {
		return req, result.Error
	}
	if result.RowsAffected == 0 {
		return req, gorm.ErrRecordNotFound
	}
	return c.GetAdvertisementRequestByID(ctx, req.ID)
}

func (c *adminDatabase) DeleteAdvertisementRequest(ctx context.Context, requestID string) error {
	result := c.DB.WithContext(ctx).Exec(`DELETE FROM advertisement_requests WHERE id = $1`, requestID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (c *adminDatabase) SetAdvertisementRequestPaymentOrder(ctx context.Context, requestID, orderID string) error {
	result := c.DB.WithContext(ctx).Exec(`UPDATE advertisement_requests
		SET payment_order_id = $2, payment_status = 'pending', updated_at = NOW()
		WHERE id = $1 AND payment_status <> 'paid'`, requestID, orderID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (c *adminDatabase) GetAdvertisementRequestByPaymentOrderID(ctx context.Context, orderID string) (domain.AdvertisementRequest, error) {
	var req domain.AdvertisementRequest
	err := c.DB.WithContext(ctx).Raw(
		`SELECT * FROM advertisement_requests WHERE payment_order_id = $1`, orderID,
	).Scan(&req).Error
	if err == nil && req.ID == "" {
		return req, gorm.ErrRecordNotFound
	}
	return req, err
}

func (c *adminDatabase) MarkAdvertisementRequestPaid(ctx context.Context, requestID, paymentID string) error {
	result := c.DB.WithContext(ctx).Exec(`UPDATE advertisement_requests
		SET payment_status = 'paid', payment_id = $2, paid_at = NOW(), updated_at = NOW()
		WHERE id = $1`, requestID, paymentID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (c *adminDatabase) MarkAdvertisementRequestPaymentFailed(ctx context.Context, requestID string) error {
	// Never downgrade a paid request.
	result := c.DB.WithContext(ctx).Exec(`UPDATE advertisement_requests
		SET payment_status = 'failed', updated_at = NOW()
		WHERE id = $1 AND payment_status <> 'paid'`, requestID)
	return result.Error
}

// Advertisement pricing configuration (admin-managed)

func (c *adminDatabase) ListAdvertisementPlans(ctx context.Context, activeOnly bool) ([]domain.AdvertisementPlanConfig, error) {
	var plans []domain.AdvertisementPlanConfig
	query := `SELECT * FROM advertisement_price_plans`
	if activeOnly {
		query += ` WHERE is_active = TRUE`
	}
	query += ` ORDER BY sort_order ASC, created_at ASC`
	err := c.DB.WithContext(ctx).Raw(query).Scan(&plans).Error
	return plans, err
}

func (c *adminDatabase) GetAdvertisementPlanByKey(ctx context.Context, planKey string) (domain.AdvertisementPlanConfig, error) {
	var plan domain.AdvertisementPlanConfig
	err := c.DB.WithContext(ctx).Raw(
		`SELECT * FROM advertisement_price_plans WHERE plan_key = $1`, planKey,
	).Scan(&plan).Error
	if err == nil && plan.ID == "" {
		return plan, gorm.ErrRecordNotFound
	}
	return plan, err
}

func (c *adminDatabase) CreateAdvertisementPlan(ctx context.Context, plan domain.AdvertisementPlanConfig) (domain.AdvertisementPlanConfig, error) {
	plan.ID = domain.NewID(domain.PrefixAdvertPlan)
	err := c.DB.WithContext(ctx).Exec(`INSERT INTO advertisement_price_plans
		(id, plan_key, name, description, rate_per_day_minor, sort_order, is_active, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,NOW(),NOW())`,
		plan.ID, plan.PlanKey, plan.Name, plan.Description,
		plan.RatePerDayMinor, plan.SortOrder, plan.IsActive,
	).Error
	return plan, err
}

func (c *adminDatabase) UpdateAdvertisementPlan(ctx context.Context, plan domain.AdvertisementPlanConfig) (domain.AdvertisementPlanConfig, error) {
	result := c.DB.WithContext(ctx).Exec(`UPDATE advertisement_price_plans
		SET plan_key = $2, name = $3, description = $4, rate_per_day_minor = $5,
		    sort_order = $6, is_active = $7, updated_at = NOW()
		WHERE id = $1`,
		plan.ID, plan.PlanKey, plan.Name, plan.Description,
		plan.RatePerDayMinor, plan.SortOrder, plan.IsActive,
	)
	if result.Error != nil {
		return plan, result.Error
	}
	if result.RowsAffected == 0 {
		return plan, gorm.ErrRecordNotFound
	}
	return plan, nil
}

func (c *adminDatabase) DeleteAdvertisementPlan(ctx context.Context, planID string) error {
	result := c.DB.WithContext(ctx).Exec(
		`DELETE FROM advertisement_price_plans WHERE id = $1`, planID,
	)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (c *adminDatabase) GetAdvertisementPricingConfig(ctx context.Context) (domain.AdvertisementPricingConfig, error) {
	var cfg domain.AdvertisementPricingConfig
	err := c.DB.WithContext(ctx).Raw(
		`SELECT * FROM advertisement_pricing_config ORDER BY id LIMIT 1`,
	).Scan(&cfg).Error
	if err == nil && cfg.ID == "" {
		return cfg, gorm.ErrRecordNotFound
	}
	return cfg, err
}

// Feature flags

func (c *adminDatabase) ListFeatureFlags(ctx context.Context) ([]domain.FeatureFlag, error) {
	var flags []domain.FeatureFlag
	err := c.DB.WithContext(ctx).Raw(
		`SELECT * FROM feature_flags ORDER BY flag_key ASC`,
	).Scan(&flags).Error
	return flags, err
}

func (c *adminDatabase) CreateFeatureFlag(ctx context.Context, flag domain.FeatureFlag) (domain.FeatureFlag, error) {
	flag.ID = domain.NewID(domain.PrefixFeatureFlag)
	err := c.DB.WithContext(ctx).Exec(`INSERT INTO feature_flags
		(id, flag_key, enabled, description, created_at, updated_at)
		VALUES ($1,$2,$3,$4,NOW(),NOW())`,
		flag.ID, flag.FlagKey, flag.Enabled, flag.Description,
	).Error
	return flag, err
}

func (c *adminDatabase) UpdateFeatureFlag(ctx context.Context, flag domain.FeatureFlag) (domain.FeatureFlag, error) {
	result := c.DB.WithContext(ctx).Exec(`UPDATE feature_flags
		SET flag_key = $2, enabled = $3, description = $4, updated_at = NOW()
		WHERE id = $1`,
		flag.ID, flag.FlagKey, flag.Enabled, flag.Description,
	)
	if result.Error != nil {
		return flag, result.Error
	}
	if result.RowsAffected == 0 {
		return flag, gorm.ErrRecordNotFound
	}
	return flag, nil
}

func (c *adminDatabase) DeleteFeatureFlag(ctx context.Context, flagID string) error {
	result := c.DB.WithContext(ctx).Exec(`DELETE FROM feature_flags WHERE id = $1`, flagID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// App configs

func (c *adminDatabase) ListAppConfigs(ctx context.Context) ([]domain.AppConfig, error) {
	var cfgs []domain.AppConfig
	err := c.DB.WithContext(ctx).Raw(
		`SELECT * FROM app_configs ORDER BY config_key ASC`,
	).Scan(&cfgs).Error
	return cfgs, err
}

func (c *adminDatabase) GetAppConfigByKey(ctx context.Context, configKey string) (domain.AppConfig, error) {
	var cfg domain.AppConfig
	err := c.DB.WithContext(ctx).Raw(
		`SELECT * FROM app_configs WHERE config_key = $1`, configKey,
	).Scan(&cfg).Error
	if err == nil && cfg.ID == "" {
		return cfg, gorm.ErrRecordNotFound
	}
	return cfg, err
}

func (c *adminDatabase) CreateAppConfig(ctx context.Context, cfg domain.AppConfig) (domain.AppConfig, error) {
	cfg.ID = domain.NewID(domain.PrefixAppConfig)
	err := c.DB.WithContext(ctx).Exec(`INSERT INTO app_configs
		(id, config_key, value, description, enabled, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,NOW(),NOW())`,
		cfg.ID, cfg.ConfigKey, cfg.Value, cfg.Description, cfg.Enabled,
	).Error
	return cfg, err
}

func (c *adminDatabase) UpdateAppConfig(ctx context.Context, cfg domain.AppConfig) (domain.AppConfig, error) {
	result := c.DB.WithContext(ctx).Exec(`UPDATE app_configs
		SET config_key = $2, value = $3, description = $4, enabled = $5, updated_at = NOW()
		WHERE id = $1`,
		cfg.ID, cfg.ConfigKey, cfg.Value, cfg.Description, cfg.Enabled,
	)
	if result.Error != nil {
		return cfg, result.Error
	}
	if result.RowsAffected == 0 {
		return cfg, gorm.ErrRecordNotFound
	}
	return cfg, nil
}

func (c *adminDatabase) DeleteAppConfig(ctx context.Context, configID string) error {
	result := c.DB.WithContext(ctx).Exec(`DELETE FROM app_configs WHERE id = $1`, configID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// Help center (contact settings + FAQs)

// helpSettingsSingletonID is the fixed row ID for help_settings — there is
// only ever one row, so create/update both target this ID (upsert).
const helpSettingsSingletonID = "help_settings"

func (c *adminDatabase) GetHelpSettings(ctx context.Context) (domain.HelpSettings, error) {
	var s domain.HelpSettings
	// Scan on zero rows leaves s zero-valued without an error — treated as
	// "not configured yet" defaults by the caller, so no seeded row is needed.
	err := c.DB.WithContext(ctx).Raw(
		`SELECT * FROM help_settings WHERE id = $1`, helpSettingsSingletonID,
	).Scan(&s).Error
	return s, err
}

func (c *adminDatabase) UpsertHelpSettings(ctx context.Context, s domain.HelpSettings) (domain.HelpSettings, error) {
	s.ID = helpSettingsSingletonID
	err := c.DB.WithContext(ctx).Exec(`INSERT INTO help_settings
		(id, support_phone, support_email, whatsapp_number, support_hours, about_text, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,NOW(),NOW())
		ON CONFLICT (id) DO UPDATE SET
			support_phone = EXCLUDED.support_phone,
			support_email = EXCLUDED.support_email,
			whatsapp_number = EXCLUDED.whatsapp_number,
			support_hours = EXCLUDED.support_hours,
			about_text = EXCLUDED.about_text,
			updated_at = NOW()`,
		s.ID, s.SupportPhone, s.SupportEmail, s.WhatsAppNumber, s.SupportHours, s.AboutText,
	).Error
	return s, err
}

func (c *adminDatabase) ListHelpFAQs(ctx context.Context) ([]domain.HelpFAQ, error) {
	var faqs []domain.HelpFAQ
	err := c.DB.WithContext(ctx).Raw(
		`SELECT * FROM help_faqs ORDER BY sort_order ASC, created_at ASC`,
	).Scan(&faqs).Error
	return faqs, err
}

func (c *adminDatabase) ListActiveHelpFAQs(ctx context.Context) ([]domain.HelpFAQ, error) {
	var faqs []domain.HelpFAQ
	err := c.DB.WithContext(ctx).Raw(
		`SELECT * FROM help_faqs WHERE is_active = TRUE ORDER BY sort_order ASC, created_at ASC`,
	).Scan(&faqs).Error
	return faqs, err
}

func (c *adminDatabase) CreateHelpFAQ(ctx context.Context, f domain.HelpFAQ) (domain.HelpFAQ, error) {
	f.ID = domain.NewID(domain.PrefixHelpFAQ)
	err := c.DB.WithContext(ctx).Exec(`INSERT INTO help_faqs
		(id, question, answer, sort_order, is_active, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,NOW(),NOW())`,
		f.ID, f.Question, f.Answer, f.SortOrder, f.IsActive,
	).Error
	return f, err
}

func (c *adminDatabase) UpdateHelpFAQ(ctx context.Context, f domain.HelpFAQ) (domain.HelpFAQ, error) {
	result := c.DB.WithContext(ctx).Exec(`UPDATE help_faqs
		SET question = $2, answer = $3, sort_order = $4, is_active = $5, updated_at = NOW()
		WHERE id = $1`,
		f.ID, f.Question, f.Answer, f.SortOrder, f.IsActive,
	)
	if result.Error != nil {
		return f, result.Error
	}
	if result.RowsAffected == 0 {
		return f, gorm.ErrRecordNotFound
	}
	return f, nil
}

func (c *adminDatabase) DeleteHelpFAQ(ctx context.Context, faqID string) error {
	result := c.DB.WithContext(ctx).Exec(`DELETE FROM help_faqs WHERE id = $1`, faqID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// Subscription plans (admin panel)

func (c *adminDatabase) ListSubscriptionPlans(ctx context.Context) ([]domain.SubscriptionPlan, error) {
	var plans []domain.SubscriptionPlan
	err := c.DB.WithContext(ctx).Raw(
		`SELECT * FROM subscription_plans ORDER BY duration_days ASC, name ASC`,
	).Scan(&plans).Error
	return plans, err
}

func (c *adminDatabase) CreateSubscriptionPlan(ctx context.Context, plan domain.SubscriptionPlan) (domain.SubscriptionPlan, error) {
	plan.ID = domain.NewID(domain.PrefixSubscPlan)
	if plan.PriceMonthly.Currency == "" {
		plan.PriceMonthly.Currency = "INR"
	}
	err := c.DB.WithContext(ctx).Exec(`INSERT INTO subscription_plans
		(id, name, price_monthly_amount_minor, price_monthly_currency, duration_days, is_active, description, features)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		plan.ID, plan.Name, plan.PriceMonthly.AmountMinor, plan.PriceMonthly.Currency,
		plan.DurationDays, plan.IsActive, plan.Description, plan.Features,
	).Error
	return plan, err
}

func (c *adminDatabase) UpdateSubscriptionPlan(ctx context.Context, plan domain.SubscriptionPlan) (domain.SubscriptionPlan, error) {
	if plan.PriceMonthly.Currency == "" {
		plan.PriceMonthly.Currency = "INR"
	}
	result := c.DB.WithContext(ctx).Exec(`UPDATE subscription_plans
		SET name = $2, price_monthly_amount_minor = $3, price_monthly_currency = $4,
		    duration_days = $5, is_active = $6, description = $7, features = $8
		WHERE id = $1`,
		plan.ID, plan.Name, plan.PriceMonthly.AmountMinor, plan.PriceMonthly.Currency,
		plan.DurationDays, plan.IsActive, plan.Description, plan.Features,
	)
	if result.Error != nil {
		return plan, result.Error
	}
	if result.RowsAffected == 0 {
		return plan, gorm.ErrRecordNotFound
	}
	return plan, nil
}

func (c *adminDatabase) DeleteSubscriptionPlan(ctx context.Context, planID string) error {
	// subscription_orders / user_subscriptions reference plans with
	// ON DELETE RESTRICT, so plans with history cannot be deleted — the FK
	// error is surfaced to the caller (deactivate instead).
	result := c.DB.WithContext(ctx).Exec(`DELETE FROM subscription_plans WHERE id = $1`, planID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (c *adminDatabase) UpdateAdvertisementPricingConfig(ctx context.Context, cfg domain.AdvertisementPricingConfig) (domain.AdvertisementPricingConfig, error) {
	// Upsert the singleton row.
	err := c.DB.WithContext(ctx).Exec(`INSERT INTO advertisement_pricing_config
		(id, gst_rate_percent, platform_fee_percent, updated_at)
		VALUES ('advcfg_default', $1, $2, NOW())
		ON CONFLICT (id) DO UPDATE
		SET gst_rate_percent = EXCLUDED.gst_rate_percent,
		    platform_fee_percent = EXCLUDED.platform_fee_percent,
		    updated_at = NOW()`,
		cfg.GSTRatePercent, cfg.PlatformFeePercent,
	).Error
	if err != nil {
		return cfg, err
	}
	return c.GetAdvertisementPricingConfig(ctx)
}

func (c *adminDatabase) GetSubscriptionGSTConfig(ctx context.Context) (domain.SubscriptionGSTConfig, error) {
	var cfg domain.SubscriptionGSTConfig
	err := c.DB.WithContext(ctx).Raw(
		`SELECT * FROM subscription_gst_config ORDER BY id LIMIT 1`,
	).Scan(&cfg).Error
	if err == nil && cfg.ID == "" {
		return cfg, gorm.ErrRecordNotFound
	}
	return cfg, err
}

func (c *adminDatabase) UpdateSubscriptionGSTConfig(ctx context.Context, cfg domain.SubscriptionGSTConfig) (domain.SubscriptionGSTConfig, error) {
	// Upsert the singleton row.
	err := c.DB.WithContext(ctx).Exec(`INSERT INTO subscription_gst_config
		(id, gst_rate_basis_points, updated_at)
		VALUES ('subgst_default', $1, NOW())
		ON CONFLICT (id) DO UPDATE
		SET gst_rate_basis_points = EXCLUDED.gst_rate_basis_points,
		    updated_at = NOW()`,
		cfg.GSTRateBasisPoints,
	).Error
	if err != nil {
		return cfg, err
	}
	return c.GetSubscriptionGSTConfig(ctx)
}

// Shop Details
func (c *adminDatabase) CreateShop(ctx context.Context, shop domain.ShopDetails) (domain.ShopDetails, error) {
	shop.ShopID = utils.GenerateShopID()

	encBankAccount, err := c.encrypt(shop.BankAccountNumber)
	if err != nil {
		return shop, err
	}
	encBankIFSC, err := c.encrypt(shop.BankIFSC)
	if err != nil {
		return shop, err
	}
	encPAN, err := c.encrypt(shop.PanNumber)
	if err != nil {
		return shop, err
	}
	encITR, err := c.encrypt(shop.ITRDocuments)
	if err != nil {
		return shop, err
	}
	encDocValue, err := c.encrypt(shop.Document_Value)
	if err != nil {
		return shop, err
	}

	tx := c.DB.Begin()
	if tx.Error != nil {
		return shop, tx.Error
	}

	shopID := domain.NewID(domain.PrefixShop)

	// shop_status defaulting: $17 is the raw, possibly-empty client value (no
	// caller currently populates ShopStatus). On first insert an empty value
	// becomes 'under_review'. On a conflict (e.g. the seller re-saving address
	// details after approval), an empty client value must NOT clobber an
	// already-set status (active/rejected/suspended/under_review) — only a
	// genuinely unset existing row falls back to 'under_review'.
	query := `INSERT INTO shop_details (id, admin_id, shop_name,owner_name, address_line1, address_line2, email, phone,
	city, state, country, pincode, latitude, longitude, bank_account_number, shop_type, shop_status, bank_ifsc, pan_number, itr_documents, document_type, document_value, phone_visible_consent, created_at, updated_at)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, COALESCE(NULLIF($17, ''), 'under_review'), $18, $19, $20, $21, $22, $23, $24, $25)
	ON CONFLICT (admin_id) DO UPDATE SET
		shop_name = EXCLUDED.shop_name,
		owner_name = EXCLUDED.owner_name,
		address_line1 = EXCLUDED.address_line1,
		address_line2 = EXCLUDED.address_line2,
		email = EXCLUDED.email,
		phone = EXCLUDED.phone,
		city = EXCLUDED.city,
		state = EXCLUDED.state,
		country = EXCLUDED.country,
		pincode = EXCLUDED.pincode,
		latitude = EXCLUDED.latitude,
		longitude = EXCLUDED.longitude,
		bank_account_number = EXCLUDED.bank_account_number,
		shop_type = EXCLUDED.shop_type,
		shop_status = COALESCE(NULLIF($17, ''), shop_details.shop_status, 'under_review'),
		bank_ifsc = EXCLUDED.bank_ifsc,
		pan_number = EXCLUDED.pan_number,
		itr_documents = EXCLUDED.itr_documents,
		document_type = EXCLUDED.document_type,
		document_value = EXCLUDED.document_value,
		phone_visible_consent = EXCLUDED.phone_visible_consent,
		updated_at = EXCLUDED.updated_at
	RETURNING id`

	err = tx.Raw(query, shopID, shop.AdminID, shop.ShopName, shop.OwnerName, shop.AddressLine1,
		shop.AddressLine2, shop.Email, shop.Phone, shop.City, shop.State, shop.Country, shop.Pincode, shop.Latitude, shop.Longitude,
		encBankAccount, shop.ShopType, shop.ShopStatus, encBankIFSC, encPAN, encITR, shop.Document_Type, encDocValue,
		shop.PhoneVisibleConsent, time.Now(), time.Now()).Scan(&shop.ID).Error

	if err != nil {
		tx.Rollback()
		return shop, err
	}

	// Use UPSERT to handle existing admin_id (unique constraint)
	queryVerification := `INSERT INTO shop_verifications (id, shop_id, admin_id, verification_status, remarks, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (admin_id) DO UPDATE SET
		shop_id = EXCLUDED.shop_id,
		verification_status = EXCLUDED.verification_status,
		remarks = EXCLUDED.remarks,
		updated_at = EXCLUDED.updated_at`

	adminIDStr := fmt.Sprintf("%s", shop.AdminID)
	if err := tx.Exec(queryVerification, domain.NewID(domain.PrefixShopVerif), shop.ID, adminIDStr, shop.ShopVerificationStatus, shop.ShopVerificationRemarks, time.Now(), time.Now()).Error; err != nil {
		tx.Rollback()
		return shop, err
	}

	// Insert default shop time record
	queryShopTime := `INSERT INTO shop_times (id, shop_id, status, open_time, close_time, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`

	if err := tx.Exec(queryShopTime, domain.NewID(domain.PrefixShopTime), shop.ID, "close", "09:00", "21:00", time.Now(), time.Now()).Error; err != nil {
		tx.Rollback()
		return shop, err
	}

	// Commit transaction if both inserts succeed
	if err := tx.Commit().Error; err != nil {
		return shop, err
	}

	return shop, err
}

func (c *adminDatabase) GetAllShops(ctx context.Context, pagination request.Pagination) (shops []domain.ShopDetails, err error) {
	limit := pagination.Limit
	offset := pagination.Offset

	query := `SELECT sd.*, (EXISTS (SELECT 1 FROM shop_offers so WHERE so.shop_id = sd.id)) as has_offers, a.product_limit,
		(SELECT COUNT(*) FROM product_items pi WHERE pi.shop_id = sd.id) as product_count
		FROM shop_details sd LEFT JOIN admins a ON a.id = sd.admin_id ORDER BY sd.created_at DESC LIMIT $1 OFFSET $2`
	err = c.DB.Raw(query, limit, offset).Scan(&shops).Error
	for i := range shops {
		c.decryptShopPII(&shops[i])
	}
	return shops, err
}

// SearchShops filters shops by phone, pincode, city, radius, and/or minimum
// product view count. Empty filters are ignored; all provided filters are ANDed.
func (c *adminDatabase) SearchShops(ctx context.Context, filter request.ShopSearch) (shops []domain.ShopDetails, err error) {
	// The view-count subquery is inlined so the same expression can be used in
	// both SELECT (to populate ProductViewCount) and WHERE (for the min filter)
	// without a wrapping CTE that would complicate the dynamic WHERE building.
	const viewCountExpr = `COALESCE((SELECT SUM(piv.view_count) FROM product_item_views piv
		JOIN product_items pi2 ON pi2.id = piv.product_item_id
		WHERE pi2.shop_id = sd.id), 0)`

	query := `SELECT sd.*, (EXISTS (SELECT 1 FROM shop_offers so WHERE so.shop_id = sd.id)) as has_offers,
		a.product_limit, ` + viewCountExpr + ` as product_view_count
		FROM shop_details sd LEFT JOIN admins a ON a.id = sd.admin_id WHERE 1=1`
	args := []interface{}{}
	i := 1

	if filter.Phone != "" {
		query += fmt.Sprintf(" AND sd.phone ILIKE $%d", i)
		args = append(args, "%"+filter.Phone+"%")
		i++
	}
	if filter.Pincode != "" {
		query += fmt.Sprintf(" AND sd.pincode = $%d", i)
		args = append(args, filter.Pincode)
		i++
	}
	if filter.City != "" {
		query += fmt.Sprintf(" AND sd.city ILIKE $%d", i)
		args = append(args, "%"+filter.City+"%")
		i++
	}
	if filter.Search != "" {
		query += fmt.Sprintf(" AND (sd.shop_name ILIKE $%d OR sd.owner_name ILIKE $%d)", i, i+1)
		args = append(args, "%"+filter.Search+"%", "%"+filter.Search+"%")
		i += 2
	}
	if filter.RadiusKm > 0 && filter.Latitude != 0 && filter.Longitude != 0 {
		// Haversine distance in km
		query += fmt.Sprintf(` AND sd.latitude != 0 AND sd.longitude != 0 AND (
			6371 * acos(least(1.0,
				cos(radians($%d)) * cos(radians(sd.latitude)) *
				cos(radians(sd.longitude) - radians($%d)) +
				sin(radians($%d)) * sin(radians(sd.latitude))
			))
		) <= $%d`, i, i+1, i+2, i+3)
		args = append(args, filter.Latitude, filter.Longitude, filter.Latitude, filter.RadiusKm)
		i += 4
	}
	if filter.MinProductViews > 0 {
		query += fmt.Sprintf(" AND "+viewCountExpr+" >= $%d", i)
		args = append(args, filter.MinProductViews)
		i++
	}

	query += fmt.Sprintf(" ORDER BY sd.created_at DESC LIMIT $%d", i)
	args = append(args, filter.Limit)

	err = c.DB.Raw(query, args...).Scan(&shops).Error
	for j := range shops {
		c.decryptShopPII(&shops[j])
	}
	return shops, err
}

// GetShopConflicts finds pairs of onboarded shops whose pinned locations sit
// within radiusMeters of each other. Distance uses the equirectangular
// approximation (accurate enough at this scale) rather than full haversine,
// since candidate pairs are pre-filtered to the same pincode to keep the
// self-join cheap.
func (c *adminDatabase) GetShopConflicts(ctx context.Context, radiusMeters float64) (conflicts []domain.ShopConflict, err error) {
	query := `
		SELECT
			a.id AS shop_a_id, a.shop_name AS shop_a_name, a.admin_id AS shop_a_admin,
			b.id AS shop_b_id, b.shop_name AS shop_b_name, b.admin_id AS shop_b_admin,
			a.city AS city, a.pincode AS pincode,
			(6371000 * acos(least(1.0,
				cos(radians(a.latitude)) * cos(radians(b.latitude)) *
				cos(radians(b.longitude) - radians(a.longitude)) +
				sin(radians(a.latitude)) * sin(radians(b.latitude))
			))) AS distance_m,
			GREATEST(a.created_at, b.created_at) AS detected_at
		FROM shop_details a
		JOIN shop_details b
			ON a.id < b.id
			AND a.pincode = b.pincode
		WHERE a.latitude != 0 AND a.longitude != 0
			AND b.latitude != 0 AND b.longitude != 0
			AND a.deleted_at IS NULL AND b.deleted_at IS NULL
			AND (6371000 * acos(least(1.0,
				cos(radians(a.latitude)) * cos(radians(b.latitude)) *
				cos(radians(b.longitude) - radians(a.longitude)) +
				sin(radians(a.latitude)) * sin(radians(b.latitude))
			))) <= $1
		ORDER BY detected_at DESC`

	err = c.DB.Raw(query, radiusMeters).Scan(&conflicts).Error
	return conflicts, err
}

// resourceOwnerQueries returns, for each kind of shop-scoped record, up to two
// admin ids allowed to manage it. A product item counts as the caller's when
// either the account that created it or the owner of its shop matches, so
// older items with only one of the two filled in stay editable.
var resourceOwnerQueries = map[domain.OwnedResource]string{
	domain.OwnedShop: `SELECT COALESCE(sd.admin_id, '') AS a, '' AS b
		FROM shop_details sd WHERE sd.id = ?`,
	domain.OwnedProductItem: `SELECT COALESCE(pi.admin_id, '') AS a, COALESCE(sd.admin_id, '') AS b
		FROM product_items pi LEFT JOIN shop_details sd ON sd.id = pi.shop_id WHERE pi.id = ?`,
	domain.OwnedPromotion: `SELECT COALESCE(sd.admin_id, '') AS a, '' AS b
		FROM promotions p LEFT JOIN shop_details sd ON sd.id = p.shop_id WHERE p.id = ?`,
}

func (c *adminDatabase) ResourceOwners(ctx context.Context, kind domain.OwnedResource, id string) ([]string, bool, error) {
	query, ok := resourceOwnerQueries[kind]
	if !ok {
		return nil, false, fmt.Errorf("unknown resource kind %q", kind)
	}
	var rows []struct {
		A string
		B string
	}
	if err := c.DB.WithContext(ctx).Raw(query, id).Scan(&rows).Error; err != nil {
		return nil, false, err
	}
	if len(rows) == 0 {
		return nil, false, nil
	}
	owners := make([]string, 0, 2)
	for _, v := range []string{rows[0].A, rows[0].B} {
		if v != "" {
			owners = append(owners, v)
		}
	}
	return owners, true, nil
}

func (c *adminDatabase) GetShopByID(ctx context.Context, shopID string) (shop domain.ShopDetails, err error) {
	query := `SELECT sd.*, (EXISTS (SELECT 1 FROM shop_offers so WHERE so.shop_id = sd.id)) as has_offers FROM shop_details sd WHERE sd.id = $1`
	err = c.DB.Raw(query, shopID).Scan(&shop).Error
	c.decryptShopPII(&shop)
	return shop, err
}

func (c *adminDatabase) UpdateShop(ctx context.Context, shop map[string]interface{}, shopId string) (map[string]interface{}, error) {
	// Build dynamic SET clause
	setClauses := []string{}
	values := []interface{}{}
	paramCount := 1

	// Map API keys to DB column names and build SET clause
	for k, v := range shop {
		var columnName string

		switch k {
		case "AdminID":
			columnName = "admin_id"
		case "ShopName":
			columnName = "shop_name"
		case "OwnerName":
			columnName = "owner_name"
		case "AddressLine1":
			columnName = "address_line1"
		case "AddressLine2":
			columnName = "address_line2"
		case "City":
			columnName = "city"
		case "State":
			columnName = "state"
		case "Country":
			columnName = "country"
		case "Pincode":
			columnName = "pincode"
		case "Email":
			columnName = "email"
		case "Phone", "phone", "mobile", "Mobile":
			// Phone number changes must go through the OTP-gated flow
			// (SendShopPhoneChangeOtp / VerifyShopPhoneChangeOtp) so a phone
			// can never be swapped in without proving ownership of it first.
			// Callers (e.g. seller-app) send lowercase "phone" — the default
			// fallthrough below would otherwise use it as a literal column
			// name, and shop_details does have a real "phone" column, so
			// this must be excluded by name, not just "Phone".
			continue
		case "BankAccountNumber":
			columnName = "bank_account_number"
		case "ShopType":
			columnName = "shop_type"
		case "ShopStatus":
			columnName = "shop_status"
		case "BankIFSC":
			columnName = "bank_ifsc"
		case "PanNumber":
			columnName = "pan"
		case "ITRDocuments":
			columnName = "itr_documents"
		case "Document_Type":
			columnName = "document_type"
		case "Document_Value":
			columnName = "document_value"
		default:
			// k is caller-controlled and becomes a raw SQL identifier below
			// (values are parameterized, but column names can't be) — only
			// ever accept it if it's a known-safe column, never as-is.
			if !validShopUpdateColumns[k] {
				continue
			}
			columnName = k
		}

		// Encrypt PII fields at rest before persisting.
		if shopPIIKeys[k] {
			if s, ok := v.(string); ok {
				enc, encErr := c.encrypt(s)
				if encErr != nil {
					return nil, encErr
				}
				v = enc
			}
		}

		setClauses = append(setClauses, fmt.Sprintf("%s = $%d", columnName, paramCount))
		values = append(values, v)
		paramCount++
	}

	// Add updated_at
	setClauses = append(setClauses, fmt.Sprintf("updated_at = $%d", paramCount))
	values = append(values, time.Now())
	paramCount++

	query := fmt.Sprintf("UPDATE shop_details SET %s WHERE id = $%d",
		strings.Join(setClauses, ", "), paramCount)
	values = append(values, shopId)

	result := c.DB.Exec(query, values...)
	if result.Error != nil {
		return nil, result.Error
	}

	return shop, nil
}

func (c *adminDatabase) GetShopByOwnerID(ctx context.Context, ownerID string) (shop domain.ShopDetails, err error) {
	query := `SELECT * FROM shop_details WHERE admin_id = $1`
	err = c.DB.Raw(query, ownerID).Scan(&shop).Error
	if err != nil {
		return shop, err
	}
	if shop.ID == "" {
		return shop, gorm.ErrRecordNotFound
	}
	c.decryptShopPII(&shop)
	return shop, nil
}

// UpdateAdminMobile and UpdateShopPhoneByAdminID together back the
// OTP-gated phone-change flow (see AdminUseCase.VerifyShopPhoneChangeOtp).
// Both the admins.mobile and shop_details.phone columns are kept in sync —
// CreateShop originally copies mobile into shop phone at creation time, and
// nothing else should be able to make them drift apart.
func (c *adminDatabase) UpdateAdminMobile(ctx context.Context, adminID, phone string) error {
	result := c.DB.WithContext(ctx).Exec(
		`UPDATE admins SET mobile = $1, updated_at = NOW() WHERE id = $2`, phone, adminID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (c *adminDatabase) UpdateShopPhoneByAdminID(ctx context.Context, adminID, phone string) error {
	result := c.DB.WithContext(ctx).Exec(
		`UPDATE shop_details SET phone = $1, updated_at = NOW() WHERE admin_id = $2`, phone, adminID)
	if result.Error != nil {
		return result.Error
	}
	// No matching shop yet is fine — the admin may not have created a shop.
	return nil
}

func (c *adminDatabase) SendNotificationToUser(ctx context.Context, userID string, message string) error {
	// Here, you would integrate with your notification service to send a notification to the userID
	// For example:
	err := notificationService.SendNotification(userID, message)
	if err != nil {
		return err
	}
	return nil
}

func (c *adminDatabase) UploadAdminProfileImage(ctx context.Context, adminID string, imagePath string, shopId string) (string, error) {
	var idToUpdate string
	if shopId != "" {
		idToUpdate = shopId
	} else {
		idToUpdate = adminID
	}

	query := `UPDATE shop_details SET shop_image_url = $1, updated_at = $2 WHERE id = $3`
	err := c.DB.Exec(query, imagePath, time.Now(), idToUpdate).Error
	return imagePath, err
}

func (c *adminDatabase) UploadShopDocument(ctx context.Context, shopID string, documentType string, documentValue string) error {
	encDocValue, err := c.encrypt(documentValue)
	if err != nil {
		return err
	}
	query := `UPDATE shop_details SET document_type = $1, document_value = $2, updated_at = $3 WHERE admin_id = $4`
	return c.DB.Exec(query, documentType, encDocValue, time.Now(), shopID).Error
}

// VerifyBusinessPAN stores a format-checked PAN number against the shop's
// dedicated pan_number column (distinct from the generic document_value used
// by the other OTP-based document types). No third-party lookup happens
// here — an admin still approves it manually via identity_doc_verification.
func (c *adminDatabase) VerifyBusinessPAN(ctx context.Context, shopID string, panNumber string) error {
	encPAN, err := c.encrypt(panNumber)
	if err != nil {
		return err
	}
	query := `UPDATE shop_details SET pan_number = $1, document_type = 'pan', updated_at = $2 WHERE admin_id = $3`
	return c.DB.Exec(query, encPAN, time.Now(), shopID).Error
}

// SavePANImages stores the seller-uploaded PAN card front/back image URLs
// against the shop, for admin review alongside the PAN number itself.
func (c *adminDatabase) SavePANImages(ctx context.Context, shopID string, frontURL string, backURL string) error {
	query := `UPDATE shop_details SET pan_front_image_url = $1, pan_back_image_url = $2, updated_at = $3 WHERE admin_id = $4`
	return c.DB.Exec(query, frontURL, backURL, time.Now(), shopID).Error
}

func (c *adminDatabase) UploadAddress(ctx context.Context, adminId string, address request.AddressRequest) error {
	// Parse latitude and longitude from string to float64
	latitude, err := strconv.ParseFloat(address.Latitude, 64)
	if err != nil {
		return fmt.Errorf("invalid latitude format: %v", err)
	}

	longitude, err := strconv.ParseFloat(address.Longitude, 64)
	if err != nil {
		return fmt.Errorf("invalid longitude format: %v", err)
	}

	//insert or update address in shop_details table
	query := `INSERT INTO shop_details (id, admin_id, shop_name, owner_name, phone, address_line1, address_line2, city, state, pincode, latitude, longitude, preferred_language, created_at, updated_at)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
	ON CONFLICT (admin_id) DO UPDATE SET
		shop_name = EXCLUDED.shop_name,
		owner_name = EXCLUDED.owner_name,
		phone = EXCLUDED.phone,
		address_line1 = EXCLUDED.address_line1,
		address_line2 = EXCLUDED.address_line2,
		city = EXCLUDED.city,
		state = EXCLUDED.state,
		pincode = EXCLUDED.pincode,
		latitude = EXCLUDED.latitude,
		longitude = EXCLUDED.longitude,
		-- Don't clobber a previously-chosen language with an empty value.
		preferred_language = COALESCE(NULLIF(EXCLUDED.preferred_language, ''), shop_details.preferred_language),
		updated_at = EXCLUDED.updated_at`

	err = c.DB.Exec(query, domain.NewID(domain.PrefixShop), adminId, address.ShopName, address.OwnerName, address.Phone, address.AddressLine1, address.AddressLine2, address.City, address.State, address.Pincode,
		latitude, longitude, address.PreferredLanguage, time.Now(), time.Now()).Error

	return err
}

// UploadAdminDocumentOtpSend stages an identity document on the admin row
// pending OTP verification.
//
// documentType selects the column, so it is resolved through a fixed whitelist
// rather than interpolated. It arrives from the request body, and concatenating
// it into the statement made the column name caller-controlled. The previous
// version also bound the *type* instead of the value, and named columns
// ("pan_card"/"aadhar_card") that do not exist on admins, so it could only ever
// error. Aadhaar is minimized per DPDP (see domain.Admin): only the last four
// digits are persisted, never the full number.
func (c *adminDatabase) UploadAdminDocumentOtpSend(ctx context.Context, adminID string, documentType string, documentValue string) error {
	documentValue = strings.TrimSpace(documentValue)
	if documentValue == "" {
		return fmt.Errorf("document value is required")
	}

	switch strings.ToLower(strings.TrimSpace(documentType)) {
	case "pan", "pan_card":
		encPAN, err := c.encrypt(documentValue)
		if err != nil {
			return err
		}
		return c.DB.Exec(
			`UPDATE admins SET pan = $1, updated_at = $2 WHERE id = $3`,
			encPAN, time.Now(), adminID,
		).Error

	case "aadhaar", "aadhar", "aadhaar_card", "aadhar_card":
		digits := strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, documentValue)
		if len(digits) < 4 {
			return fmt.Errorf("invalid aadhaar number")
		}
		return c.DB.Exec(
			`UPDATE admins SET aadhaar_last4 = $1, updated_at = $2 WHERE id = $3`,
			digits[len(digits)-4:], time.Now(), adminID,
		).Error

	default:
		return fmt.Errorf("unsupported document type: %q", documentType)
	}
}

func (c *adminDatabase) GetVerificationStatus(ctx context.Context, adminId string) (domain.Admin, domain.ShopVerification, error) {
	var admin domain.Admin
	var shopVerification domain.ShopVerification

	// Get admin verification status
	adminQuery := `SELECT verified_seller FROM admins WHERE id = $1`
	err := c.DB.Raw(adminQuery, adminId).Scan(&admin).Error
	if err != nil {
		return admin, shopVerification, err
	}

	// Get shop details (shop_verification_status and document_type)
	var shopDetails struct {
		ShopVerificationStatus bool   `gorm:"column:shop_verification_status"`
		DocumentType           string `gorm:"column:document_type"`
	}
	shopDetailsQuery := `SELECT shop_verification_status, document_type FROM shop_details WHERE admin_id = $1`
	shopDetailsErr := c.DB.Raw(shopDetailsQuery, adminId).Scan(&shopDetails).Error
	if shopDetailsErr != nil && !errors.Is(shopDetailsErr, gorm.ErrRecordNotFound) {
		return admin, shopVerification, shopDetailsErr
	}

	// Get shop verification status
	shopQuery := `SELECT verification_status FROM shop_verifications WHERE admin_id = $1`
	err = c.DB.Raw(shopQuery, adminId).Scan(&shopVerification).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return admin, shopVerification, err
	}

	// Set the shop details values in the shopVerification struct if found
	if shopDetailsErr == nil {
		shopVerification.VerificationStatus = shopDetails.ShopVerificationStatus
	}

	return admin, shopVerification, nil
}

func (c *adminDatabase) GetShopProfileImageById(ctx context.Context, shopId string) (string, error) {
	var shopProfileImage string
	query := `SELECT COALESCE(shop_image_url, '') FROM shop_details WHERE id = $1`
	err := c.DB.Raw(query, shopId).Scan(&shopProfileImage).Error
	if err != nil {
		return "", err
	}
	return shopProfileImage, nil
}

func (c *adminDatabase) DeleteRefreshSessionByUserID(ctx context.Context, adminId string) error {
	query := `DELETE FROM refresh_sessions WHERE user_id = $1`
	err := c.DB.Exec(query, adminId).Error
	return err
}

func (c *adminDatabase) GetShopSocialDetails(ctx context.Context, shopID string) ([]domain.ShopSocial, error) {
	var details []domain.ShopSocial
	if err := c.DB.WithContext(ctx).Where("shop_id = ?", shopID).Find(&details).Error; err != nil {
		return nil, err
	}
	return details, nil
}

func (c *adminDatabase) GetAdminByID(ctx context.Context, adminID string) (domain.Admin, error) {
	var admin domain.Admin
	err := c.DB.Raw("SELECT * FROM admins WHERE id = $1", adminID).Scan(&admin).Error
	if err != nil {
		return admin, err
	}
	c.decryptAdminPII(&admin)
	return admin, nil
}

// UpdateSellerProductLimit sets the max product-item quota (admins.product_limit)
// for a seller, enforced in ProductUseCase.SaveProductItem.
func (c *adminDatabase) UpdateSellerProductLimit(ctx context.Context, adminID string, limit int) error {
	result := c.DB.WithContext(ctx).Model(&domain.Admin{}).Where("id = ?", adminID).Update("product_limit", limit)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return domain.NotFoundError("seller not found")
	}
	return nil
}

func (a *adminDatabase) GetDashboardStats(ctx context.Context) (domain.DashboardStats, error) {
	var stats domain.DashboardStats

	if err := a.DB.WithContext(ctx).Model(&domain.Admin{}).Count(&stats.TotalSellers).Error; err != nil {
		return stats, err
	}
	if err := a.DB.WithContext(ctx).Model(&domain.Admin{}).Where("status = ?", domain.AdminStatusActive).Count(&stats.ActiveSellers).Error; err != nil {
		return stats, err
	}
	if err := a.DB.WithContext(ctx).Model(&domain.ShopDetails{}).Count(&stats.TotalShops).Error; err != nil {
		return stats, err
	}
	if err := a.DB.WithContext(ctx).Model(&domain.ShopDetails{}).Where("shop_verification_status = ?", true).Count(&stats.VerifiedShops).Error; err != nil {
		return stats, err
	}
	if err := a.DB.WithContext(ctx).Model(&domain.ShopVerification{}).Where("verification_status = ?", false).Count(&stats.PendingVerifications).Error; err != nil {
		return stats, err
	}
	if err := a.DB.WithContext(ctx).Model(&domain.ShopOrder{}).Count(&stats.TotalOrders).Error; err != nil {
		return stats, err
	}
	if err := a.DB.WithContext(ctx).Model(&domain.User{}).Count(&stats.TotalCustomers).Error; err != nil {
		return stats, err
	}

	var revenue *int64
	if err := a.DB.WithContext(ctx).Model(&domain.ShopOrder{}).
		Where("status = ?", domain.StatusOrderDelivered).
		Select("COALESCE(SUM(order_total_amount_minor), 0)").
		Scan(&revenue).Error; err != nil {
		return stats, err
	}
	if revenue != nil {
		stats.TotalRevenue = float64(*revenue)
	}

	if err := a.DB.WithContext(ctx).Model(&domain.ProductItem{}).Count(&stats.TotalProducts).Error; err != nil {
		return stats, err
	}

	return stats, nil
}

// GetDashboardGrowth returns one row per calendar day for the last `days` days
// (inclusive of today, oldest first) with new sign-ups that day and the running
// cumulative totals as of end of that day, for both sellers (admins) and
// customers (users). generate_series fills days with zero sign-ups so the
// series is always exactly `days` long with no gaps.
func (a *adminDatabase) GetDashboardGrowth(ctx context.Context, days int) ([]domain.DashboardGrowthDay, error) {
	if days < 1 {
		days = 7
	}

	const query = `
WITH day_series AS (
    SELECT generate_series(
        date_trunc('day', now()) - make_interval(days => $1 - 1),
        date_trunc('day', now()),
        interval '1 day'
    ) AS d
)
SELECT
    to_char(ds.d, 'YYYY-MM-DD') AS date,
    (SELECT count(*) FROM admins a WHERE a.created_at >= ds.d AND a.created_at < ds.d + interval '1 day') AS new_sellers,
    (SELECT count(*) FROM admins a WHERE a.created_at <  ds.d + interval '1 day')                          AS sellers_total,
    (SELECT count(*) FROM users  u WHERE u.created_at >= ds.d AND u.created_at < ds.d + interval '1 day') AS new_customers,
    (SELECT count(*) FROM users  u WHERE u.created_at <  ds.d + interval '1 day')                          AS customers_total
FROM day_series ds
ORDER BY ds.d ASC`

	var out []domain.DashboardGrowthDay
	if err := a.DB.WithContext(ctx).Raw(query, days).Scan(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// ── Roles & permissions ─────────────────────────────────────────────────────

func (c *adminDatabase) CreateRole(ctx context.Context, role domain.Role, permissions []domain.RolePermissionGrant) (domain.Role, error) {
	tx := c.DB.WithContext(ctx).Begin()
	if tx.Error != nil {
		return domain.Role{}, tx.Error
	}

	if err := tx.Create(&role).Error; err != nil {
		tx.Rollback()
		return domain.Role{}, err
	}

	for _, grant := range permissions {
		rp := domain.RolePermission{RoleID: role.ID, PermissionKey: grant.PermissionKey, AccessLevel: grant.AccessLevel}
		if err := tx.Create(&rp).Error; err != nil {
			tx.Rollback()
			return domain.Role{}, err
		}
	}

	if err := tx.Commit().Error; err != nil {
		return domain.Role{}, err
	}

	role.Permissions = permissions
	return role, nil
}

func (c *adminDatabase) rolePermissionsByRoleIDs(ctx context.Context, roleIDs []string) (map[string][]domain.RolePermissionGrant, error) {
	if len(roleIDs) == 0 {
		return map[string][]domain.RolePermissionGrant{}, nil
	}
	var rows []domain.RolePermission
	if err := c.DB.WithContext(ctx).Where("role_id IN ?", roleIDs).Find(&rows).Error; err != nil {
		return nil, err
	}
	byRole := map[string][]domain.RolePermissionGrant{}
	for _, row := range rows {
		byRole[row.RoleID] = append(byRole[row.RoleID], domain.RolePermissionGrant{
			PermissionKey: row.PermissionKey,
			AccessLevel:   row.AccessLevel,
		})
	}
	return byRole, nil
}

func (c *adminDatabase) ListRoles(ctx context.Context) ([]domain.Role, error) {
	var roles []domain.Role
	if err := c.DB.WithContext(ctx).Order("created_at ASC").Find(&roles).Error; err != nil {
		return nil, err
	}
	ids := make([]string, len(roles))
	for i, r := range roles {
		ids[i] = r.ID
	}
	byRole, err := c.rolePermissionsByRoleIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range roles {
		roles[i].Permissions = byRole[roles[i].ID]
	}
	return roles, nil
}

func (c *adminDatabase) GetRoleByID(ctx context.Context, roleID string) (domain.Role, error) {
	var role domain.Role
	if err := c.DB.WithContext(ctx).Where("id = ?", roleID).First(&role).Error; err != nil {
		return domain.Role{}, err
	}
	byRole, err := c.rolePermissionsByRoleIDs(ctx, []string{role.ID})
	if err != nil {
		return domain.Role{}, err
	}
	role.Permissions = byRole[role.ID]
	return role, nil
}

func (c *adminDatabase) GetRoleByName(ctx context.Context, name string) (domain.Role, error) {
	var role domain.Role
	err := c.DB.WithContext(ctx).Where("name = ?", name).First(&role).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.Role{}, nil
	}
	if err != nil {
		return domain.Role{}, err
	}
	byRole, err := c.rolePermissionsByRoleIDs(ctx, []string{role.ID})
	if err != nil {
		return domain.Role{}, err
	}
	role.Permissions = byRole[role.ID]
	return role, nil
}

func (c *adminDatabase) UpdateRole(ctx context.Context, roleID string, label *string, permissions *[]domain.RolePermissionGrant) (domain.Role, error) {
	tx := c.DB.WithContext(ctx).Begin()
	if tx.Error != nil {
		return domain.Role{}, tx.Error
	}

	if label != nil {
		if err := tx.Model(&domain.Role{}).Where("id = ?", roleID).Update("label", *label).Error; err != nil {
			tx.Rollback()
			return domain.Role{}, err
		}
	}

	if permissions != nil {
		if err := tx.Where("role_id = ?", roleID).Delete(&domain.RolePermission{}).Error; err != nil {
			tx.Rollback()
			return domain.Role{}, err
		}
		for _, grant := range *permissions {
			rp := domain.RolePermission{RoleID: roleID, PermissionKey: grant.PermissionKey, AccessLevel: grant.AccessLevel}
			if err := tx.Create(&rp).Error; err != nil {
				tx.Rollback()
				return domain.Role{}, err
			}
		}
	}

	if err := tx.Commit().Error; err != nil {
		return domain.Role{}, err
	}

	return c.GetRoleByID(ctx, roleID)
}

func (c *adminDatabase) DeleteRole(ctx context.Context, roleID string) error {
	result := c.DB.WithContext(ctx).Where("id = ?", roleID).Delete(&domain.Role{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (c *adminDatabase) CountAdminsWithRole(ctx context.Context, roleName string) (int64, error) {
	var count int64
	err := c.DB.WithContext(ctx).Model(&domain.Admin{}).Where("role = ?", roleName).Count(&count).Error
	return count, err
}

// ── Sales Executive referral program ───────────────────────────────────────

// FindAdminByReferralCouponID looks up the platform user (Sales Executive)
// that owns the given referral coupon ID. Returns a zero-value Admin (ID ==
// "") with a nil error when no admin holds this code — callers treat that as
// "invalid referral" rather than a hard failure.
func (c *adminDatabase) FindAdminByReferralCouponID(ctx context.Context, referralCouponID string) (domain.Admin, error) {
	var admin domain.Admin
	// Case/whitespace-insensitive: the code is free text end-to-end (admin
	// portal entry, seller-app entry), so an exact "=" match spuriously
	// rejects otherwise-correct codes typed in different casing.
	err := c.DB.WithContext(ctx).
		Where("UPPER(TRIM(referral_coupon_id)) = UPPER(TRIM(?))", referralCouponID).
		First(&admin).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.Admin{}, nil
	}
	if err != nil {
		return domain.Admin{}, err
	}
	return admin, nil
}

func (c *adminDatabase) CreateShopReferral(ctx context.Context, referral domain.ShopReferral) (domain.ShopReferral, error) {
	if err := c.DB.WithContext(ctx).Create(&referral).Error; err != nil {
		return domain.ShopReferral{}, err
	}
	return referral, nil
}

func (c *adminDatabase) GetShopReferralByID(ctx context.Context, referralID string) (domain.ShopReferral, error) {
	var referral domain.ShopReferral
	err := c.DB.WithContext(ctx).Where("id = ?", referralID).First(&referral).Error
	if err != nil {
		return domain.ShopReferral{}, err
	}
	return referral, nil
}

func (c *adminDatabase) GetShopReferralByShopID(ctx context.Context, shopID string) (domain.ShopReferral, error) {
	var referral domain.ShopReferral
	err := c.DB.WithContext(ctx).Where("shop_id = ?", shopID).First(&referral).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.ShopReferral{}, nil
	}
	if err != nil {
		return domain.ShopReferral{}, err
	}
	return referral, nil
}

func (c *adminDatabase) ListShopReferrals(ctx context.Context, pagination request.Pagination) ([]domain.ShopReferral, error) {
	var referrals []domain.ShopReferral
	err := c.DB.WithContext(ctx).
		Order("created_at DESC").
		Offset(int(pagination.Offset)).
		Limit(int(pagination.Limit)).
		Find(&referrals).Error
	return referrals, err
}

func (c *adminDatabase) ListShopReferralsByPlatformUser(ctx context.Context, platformUserID string, pagination request.Pagination) ([]domain.ShopReferral, error) {
	var referrals []domain.ShopReferral
	err := c.DB.WithContext(ctx).
		Where("platform_user_id = ?", platformUserID).
		Order("created_at DESC").
		Offset(int(pagination.Offset)).
		Limit(int(pagination.Limit)).
		Find(&referrals).Error
	return referrals, err
}

func (c *adminDatabase) CountShopReferralsByPlatformUser(ctx context.Context, platformUserID string) (int64, error) {
	var count int64
	err := c.DB.WithContext(ctx).Model(&domain.ShopReferral{}).
		Where("platform_user_id = ? AND status = ?", platformUserID, domain.ShopReferralStatusActive).
		Count(&count).Error
	return count, err
}

func (c *adminDatabase) UpdateShopReferral(ctx context.Context, referralID string, updates map[string]interface{}) error {
	result := c.DB.WithContext(ctx).
		Model(&domain.ShopReferral{}).
		Where("id = ?", referralID).
		Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (c *adminDatabase) DeleteShopReferral(ctx context.Context, referralID string) error {
	result := c.DB.WithContext(ctx).Where("id = ?", referralID).Delete(&domain.ShopReferral{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// ── Category requests ────────────────────────────────────────────────────

func (c *adminDatabase) CreateCategoryRequest(ctx context.Context, req domain.CategoryRequest) (domain.CategoryRequest, error) {
	if err := c.DB.WithContext(ctx).Create(&req).Error; err != nil {
		return domain.CategoryRequest{}, err
	}
	return req, nil
}

func (c *adminDatabase) ListCategoryRequests(ctx context.Context, status string, pagination request.Pagination) ([]domain.CategoryRequest, error) {
	var requests []domain.CategoryRequest
	query := c.DB.WithContext(ctx).Model(&domain.CategoryRequest{})
	if status != "" {
		query = query.Where("status = ?", status)
	}
	if err := query.
		Order("created_at DESC").
		Offset(int(pagination.Offset)).
		Limit(int(pagination.Limit)).
		Find(&requests).Error; err != nil {
		return nil, err
	}
	c.attachCategoryRequestNames(ctx, requests)
	return requests, nil
}

func (c *adminDatabase) ListCategoryRequestsByAdmin(ctx context.Context, adminID string, pagination request.Pagination) ([]domain.CategoryRequest, error) {
	var requests []domain.CategoryRequest
	if err := c.DB.WithContext(ctx).
		Where("admin_id = ?", adminID).
		Order("created_at DESC").
		Offset(int(pagination.Offset)).
		Limit(int(pagination.Limit)).
		Find(&requests).Error; err != nil {
		return nil, err
	}
	return requests, nil
}

func (c *adminDatabase) GetCategoryRequestByID(ctx context.Context, id string) (domain.CategoryRequest, error) {
	var req domain.CategoryRequest
	if err := c.DB.WithContext(ctx).Where("id = ?", id).First(&req).Error; err != nil {
		return domain.CategoryRequest{}, err
	}
	return req, nil
}

func (c *adminDatabase) UpdateCategoryRequestStatus(ctx context.Context, id string, status domain.CategoryRequestStatus, adminResponse string) error {
	result := c.DB.WithContext(ctx).Model(&domain.CategoryRequest{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":         status,
			"admin_response": adminResponse,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// attachCategoryRequestNames batch-populates the transient SellerName/ShopName
// display fields for admin-portal's list view — two grouped queries instead
// of N+1 per-row lookups.
func (c *adminDatabase) attachCategoryRequestNames(ctx context.Context, requests []domain.CategoryRequest) {
	if len(requests) == 0 {
		return
	}
	adminIDs := make([]string, 0, len(requests))
	shopIDs := make([]string, 0, len(requests))
	for _, r := range requests {
		adminIDs = append(adminIDs, r.AdminID)
		if r.ShopID != "" {
			shopIDs = append(shopIDs, r.ShopID)
		}
	}

	adminNames := map[string]string{}
	var admins []struct {
		ID       string
		FullName string
	}
	if err := c.DB.WithContext(ctx).Table("admins").
		Select("id, full_name").Where("id IN ?", adminIDs).Find(&admins).Error; err == nil {
		for _, a := range admins {
			adminNames[a.ID] = a.FullName
		}
	}

	shopNames := map[string]string{}
	if len(shopIDs) > 0 {
		var shops []struct {
			ID       string
			ShopName string
		}
		if err := c.DB.WithContext(ctx).Table("shop_details").
			Select("id, shop_name").Where("id IN ?", shopIDs).Find(&shops).Error; err == nil {
			for _, s := range shops {
				shopNames[s.ID] = s.ShopName
			}
		}
	}

	for i := range requests {
		requests[i].SellerName = adminNames[requests[i].AdminID]
		if requests[i].ShopID != "" {
			requests[i].ShopName = shopNames[requests[i].ShopID]
		}
	}
}

func (c *adminDatabase) GetStoreDiscount(ctx context.Context, shopID string) (domain.StoreDiscount, bool, error) {
	var d domain.StoreDiscount
	err := c.DB.WithContext(ctx).Where("shop_id = ?", shopID).First(&d).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.StoreDiscount{}, false, nil
		}
		return domain.StoreDiscount{}, false, err
	}
	return d, true, nil
}

func (c *adminDatabase) UpsertStoreDiscount(ctx context.Context, d domain.StoreDiscount) (domain.StoreDiscount, error) {
	err := c.DB.WithContext(ctx).
		Where(domain.StoreDiscount{ShopID: d.ShopID}).
		Assign(domain.StoreDiscount{
			Kind:      d.Kind,
			ValueUnit: d.ValueUnit,
			Value:     d.Value,
			IsActive:  d.IsActive,
		}).
		FirstOrCreate(&d).Error
	if err != nil {
		return domain.StoreDiscount{}, err
	}
	// If already existed, update the mutable fields.
	err = c.DB.WithContext(ctx).Model(&d).Where("shop_id = ?", d.ShopID).Updates(map[string]interface{}{
		"kind":       d.Kind,
		"value_unit": d.ValueUnit,
		"value":      d.Value,
		"is_active":  d.IsActive,
	}).Error
	return d, err
}

func (c *adminDatabase) DeleteStoreDiscount(ctx context.Context, shopID string) error {
	return c.DB.WithContext(ctx).Where("shop_id = ?", shopID).Delete(&domain.StoreDiscount{}).Error
}

// ---- Promotion-product assignment ----

func (c *adminDatabase) GetPromotionProductByProductItemID(ctx context.Context, productItemID string) (domain.PromotionProduct, bool, error) {
	var pp domain.PromotionProduct
	err := c.DB.WithContext(ctx).Where("product_item_id = ?", productItemID).First(&pp).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.PromotionProduct{}, false, nil
		}
		return domain.PromotionProduct{}, false, err
	}
	return pp, true, nil
}

func (c *adminDatabase) ApplyPromotionToProduct(ctx context.Context, pp domain.PromotionProduct) error {
	// UPSERT: replace any existing assignment for this product item.
	return c.DB.WithContext(ctx).
		Where("product_item_id = ?", pp.ProductItemID).
		Assign(map[string]interface{}{
			"id":           pp.ID,
			"promotion_id": pp.PromotionID,
			"shop_id":      pp.ShopID,
			"seller_id":    pp.SellerID,
		}).
		FirstOrCreate(&pp).Error
}

func (c *adminDatabase) RemovePromotionFromProduct(ctx context.Context, productItemID string) error {
	return c.DB.WithContext(ctx).
		Where("product_item_id = ?", productItemID).
		Delete(&domain.PromotionProduct{}).Error
}

func (c *adminDatabase) VerifyProductBelongsToShop(ctx context.Context, productItemID, shopID string) (bool, error) {
	var count int64
	err := c.DB.WithContext(ctx).Model(&domain.ProductItem{}).
		Where("id = ? AND shop_id = ?", productItemID, shopID).
		Count(&count).Error
	return count > 0, err
}

func (c *adminDatabase) VerifyPromotionBelongsToShop(ctx context.Context, promotionID, shopID string) (bool, error) {
	var count int64
	err := c.DB.WithContext(ctx).Model(&domain.Promotion{}).
		Where("id = ? AND shop_id = ?", promotionID, shopID).
		Count(&count).Error
	return count > 0, err
}

func (c *adminDatabase) GetShopSubscriptions(ctx context.Context, status string, limit, offset int) ([]domain.ShopSubscriptionSummary, int64, error) {
	type row struct {
		ShopID             string     `gorm:"column:shop_id"`
		AdminID            string     `gorm:"column:admin_id"`
		ShopName           string     `gorm:"column:shop_name"`
		OwnerName          string     `gorm:"column:owner_name"`
		City               string     `gorm:"column:city"`
		Phone              string     `gorm:"column:phone"`
		SubscriptionID     *string    `gorm:"column:subscription_id"`
		IsActive           *bool      `gorm:"column:is_active"`
		StartDate          *time.Time `gorm:"column:start_date"`
		EndDate            *time.Time `gorm:"column:end_date"`
		SubscriptionStatus string     `gorm:"column:subscription_status"`
		TotalCount         int64      `gorm:"column:total_count"`
	}

	const baseSQL = `
		SELECT sub.*, COUNT(*) OVER() AS total_count
		FROM (
			SELECT
				sd.id AS shop_id,
				sd.admin_id,
				sd.shop_name,
				sd.owner_name,
				sd.city,
				sd.phone,
				us.id AS subscription_id,
				us.is_active,
				us.start_date,
				us.end_date,
				CASE
					WHEN us.id IS NULL THEN 'none'
					WHEN us.is_active = true AND us.end_date > NOW() THEN 'active'
					ELSE 'expired'
				END AS subscription_status
			FROM shop_details sd
			LEFT JOIN LATERAL (
				SELECT id, is_active, start_date, end_date
				FROM user_subscriptions
				WHERE user_id = sd.admin_id
				ORDER BY end_date DESC NULLS LAST
				LIMIT 1
			) us ON true
		) sub
	`

	var rows []row
	var err error
	if status == "" || status == "all" {
		err = c.DB.WithContext(ctx).Raw(baseSQL+`
			ORDER BY
				CASE sub.subscription_status WHEN 'expired' THEN 0 WHEN 'none' THEN 1 WHEN 'active' THEN 2 END,
				sub.end_date ASC NULLS LAST,
				sub.shop_id ASC
			LIMIT ? OFFSET ?`, limit, offset).Scan(&rows).Error
	} else {
		err = c.DB.WithContext(ctx).Raw(baseSQL+`
			WHERE sub.subscription_status = ?
			ORDER BY
				CASE sub.subscription_status WHEN 'expired' THEN 0 WHEN 'none' THEN 1 WHEN 'active' THEN 2 END,
				sub.end_date ASC NULLS LAST,
				sub.shop_id ASC
			LIMIT ? OFFSET ?`, status, limit, offset).Scan(&rows).Error
	}
	if err != nil {
		return nil, 0, err
	}

	summaries := make([]domain.ShopSubscriptionSummary, len(rows))
	var total int64
	if len(rows) > 0 {
		total = rows[0].TotalCount
	}
	for i, r := range rows {
		summaries[i] = domain.ShopSubscriptionSummary{
			ShopID:             r.ShopID,
			AdminID:            r.AdminID,
			ShopName:           r.ShopName,
			OwnerName:          r.OwnerName,
			City:               r.City,
			Phone:              r.Phone,
			SubscriptionID:     r.SubscriptionID,
			IsActive:           r.IsActive,
			StartDate:          r.StartDate,
			EndDate:            r.EndDate,
			SubscriptionStatus: r.SubscriptionStatus,
		}
	}
	return summaries, total, nil
}

func (c *adminDatabase) GrantShopSubscription(ctx context.Context, shopID, planID string, days int) (domain.UserSubscription, error) {
	var shop domain.ShopDetails
	if err := c.DB.WithContext(ctx).Where("id = ?", shopID).First(&shop).Error; err != nil {
		return domain.UserSubscription{}, fmt.Errorf("shop not found: %w", err)
	}

	var plan domain.SubscriptionPlan
	if planID != "" {
		if err := c.DB.WithContext(ctx).Where("id = ?", planID).First(&plan).Error; err != nil {
			return domain.UserSubscription{}, fmt.Errorf("plan not found: %w", err)
		}
	} else {
		if err := c.DB.WithContext(ctx).Where("name = ?", "Free Trial").First(&plan).Error; err != nil {
			return domain.UserSubscription{}, fmt.Errorf("Free Trial plan not found — create it first or pass a plan_id")
		}
	}

	if days <= 0 {
		days = int(plan.DurationDays)
	}

	// Deactivate any existing active subscriptions for this user.
	c.DB.WithContext(ctx).Model(&domain.UserSubscription{}).
		Where("user_id = ? AND is_active = true", shop.AdminID).
		Update("is_active", false)

	now := time.Now()
	sub := domain.UserSubscription{
		ID:        strings.ReplaceAll(uuid.New().String(), "-", ""),
		UserID:    shop.AdminID,
		PlanID:    plan.ID,
		IsTrial:   plan.Name == "Free Trial",
		StartDate: now,
		EndDate:   now.AddDate(0, 0, days),
		IsActive:  true,
	}
	if err := c.DB.WithContext(ctx).Create(&sub).Error; err != nil {
		return domain.UserSubscription{}, err
	}
	return sub, nil
}
