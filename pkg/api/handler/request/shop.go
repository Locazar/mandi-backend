package request

import "time"

type ShopVerification struct {
	ShopId                     string `json:"shop_id" binding:"required"`
	Photo_Shop_Verification    bool   `json:"photo_shop_verification" gorm:"type:text;" binding:"omitempty"`
	Business_Doc_Verification  bool   `json:"business_doc_verification" gorm:"type:text;" binding:"omitempty"`
	Identity_Doc_Verification  bool   `json:"identity_doc_verification" gorm:"type:text;" binding:"omitempty"`
	Address_Proof_Verification bool   `json:"address_proof_verification" gorm:"type:text;" binding:"omitempty"`
	// ShopVerificationStatus is the admin's explicit Verified / Not verified
	// decision (the customer-facing ✓ Verified badge). Optional: when it is
	// omitted (older admin-portal builds) the shop is verified exactly when
	// both mandatory checks pass, as before.
	ShopVerificationStatus *bool     `json:"shop_verification_status,omitempty"`
	UpdatedAt              time.Time `json:"updated_at" gorm:"autoUpdateTime"`
}

// ShopRejection is the admin's remark when rejecting a shop's verification.
type ShopRejection struct {
	Remark string `json:"remark" binding:"required"`
}

// ShopSearch filters for the admin shop search endpoint.
// All fields are optional; provided filters are combined with AND.
type ShopSearch struct {
	Phone           string  `form:"phone"`
	Pincode         string  `form:"pincode"`
	City            string  `form:"city"`
	Search          string  `form:"search"` // matches shop name or owner name
	Latitude        float64 `form:"lat"`
	Longitude       float64 `form:"lng"`
	RadiusKm        float64 `form:"radius_km"`
	MinProductViews int     `form:"min_product_views"` // filter shops whose total product view count >= this value
	Limit           int     `form:"limit"`
}

type SetShopTimeRequest struct {
	Status    bool   `json:"status"`
	OpenTime  string `json:"open_time" binding:"required"`
	CloseTime string `json:"close_time" binding:"required"`
}
