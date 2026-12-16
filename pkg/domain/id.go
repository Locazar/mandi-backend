package domain

import (
	"strings"

	"github.com/nrednav/cuid2"
)

// IDPrefix is the per-entity prefix component of a typed-prefix identifier.
// Every persisted entity uses an opaque, non-enumerable string PK of the form
// "<prefix>_<cuid2>" (e.g. "usr_x7k2q9m4p3..."), generated application-side.
type IDPrefix string

const idSeparator = "_"

const (
	PrefixUser             IDPrefix = "usr"
	PrefixAddress          IDPrefix = "addr"
	PrefixUserAddress      IDPrefix = "uaddr"
	PrefixCountry          IDPrefix = "ctry"
	PrefixAdmin            IDPrefix = "adm"
	PrefixShopVerif        IDPrefix = "shvf"
	PrefixShopVerifHist    IDPrefix = "shvh"
	PrefixCategory         IDPrefix = "cat"
	PrefixCategoryImage    IDPrefix = "catim"
	PrefixSubCategory      IDPrefix = "scat"
	PrefixDepartment       IDPrefix = "dept"
	PrefixProduct          IDPrefix = "prd"
	PrefixProductItem      IDPrefix = "pri"
	PrefixProductItemView  IDPrefix = "priv"
	PrefixProductImage     IDPrefix = "pimg"
	PrefixProductFilter    IDPrefix = "prift"
	PrefixBrand            IDPrefix = "brnd"
	PrefixVariation        IDPrefix = "var"
	PrefixVariationOption  IDPrefix = "varo"
	PrefixSubTypeAttr      IDPrefix = "sta"
	PrefixSubTypeAttrOpt   IDPrefix = "stao"
	PrefixWishList         IDPrefix = "wsh"
	PrefixCart             IDPrefix = "cart"
	PrefixCartItem         IDPrefix = "citm"
	PrefixOrder            IDPrefix = "ord"
	PrefixOrderLine        IDPrefix = "ordl"
	PrefixOrderReturn      IDPrefix = "oret"
	PrefixFeedback         IDPrefix = "fbk"
	PrefixOffer            IDPrefix = "ofr"
	PrefixOfferCategory    IDPrefix = "ofrc"
	PrefixOfferProduct     IDPrefix = "ofrp"
	PrefixCoupon           IDPrefix = "cpn"
	PrefixCouponUses       IDPrefix = "cpnu"
	PrefixWallet           IDPrefix = "wal"
	PrefixTransaction      IDPrefix = "txn"
	PrefixAdvertisement    IDPrefix = "adv"
	PrefixAdvertRequest    IDPrefix = "advr"
	PrefixAdvertPlan       IDPrefix = "advp"
	PrefixFeatureFlag      IDPrefix = "ff"
	PrefixAppConfig        IDPrefix = "cfg"
	PrefixHelpFAQ          IDPrefix = "faq"
	PrefixNotification     IDPrefix = "ntf"
	PrefixDeviceToken      IDPrefix = "ndt"
	PrefixShop             IDPrefix = "shp"
	PrefixShopReferral     IDPrefix = "shrf"
	PrefixRole             IDPrefix = "role"
	PrefixRolePermission   IDPrefix = "rolp"
	PrefixShopOffer        IDPrefix = "shof"
	PrefixShopDepartment   IDPrefix = "shdp"
	PrefixShopTime         IDPrefix = "shtm"
	PrefixShopSocial       IDPrefix = "shsoc"
	PrefixPaymentMethod    IDPrefix = "pay"
	PrefixAlert            IDPrefix = "alt"
	PrefixAlertAction      IDPrefix = "alta"
	PrefixAlertTemplate    IDPrefix = "altt"
	PrefixSellerAlertLog   IDPrefix = "salg"
	PrefixPromotion        IDPrefix = "prm"
	PrefixPromotionType    IDPrefix = "prmt"
	PrefixPromotionCat     IDPrefix = "prmc"
	PrefixPromotionProduct IDPrefix = "prmp"
	PrefixBanner           IDPrefix = "bnr"
	PrefixSubscPlan        IDPrefix = "subp"
	PrefixSubscOrder       IDPrefix = "subo"
	PrefixUserSubsc        IDPrefix = "usub"
	PrefixOTPRequest       IDPrefix = "otpr"
	PrefixLoginAudit       IDPrefix = "lal"
	PrefixUserConsent      IDPrefix = "cnst"
	PrefixAuditLog         IDPrefix = "aud"
	PrefixMobileUser       IDPrefix = "musr"
	PrefixOtpSession       IDPrefix = "otps"
	// PrefixGuest identifies the synthetic, no-login user id minted by
	// POST /auth/guest for anonymous browse (customer-web-app and similar).
	// It belongs to no row in `users` — see GuestLogin in auth.go — but it
	// still has to obey the same VARCHAR(32) id budget every real entity id
	// does, because it flows into nullable admin_id/user_id columns like
	// product_item_views.admin_id wherever a guest views something.
	PrefixRewardAccount         IDPrefix = "rwa"
	PrefixRewardLedger          IDPrefix = "rwl"
	PrefixShopPurchase          IDPrefix = "spur"
	PrefixRewardAdjust          IDPrefix = "rwadj"
	PrefixGuest                 IDPrefix = "gst"
	PrefixJob                   IDPrefix = "job"
	PrefixJobCategory           IDPrefix = "jcat"
	PrefixJobSubCategory        IDPrefix = "jscat"
	PrefixJobLocation           IDPrefix = "jloc"
	PrefixJobFilter             IDPrefix = "jflt"
	PrefixJobCategoryFilter     IDPrefix = "jcflt"
	PrefixJobCategoryLocation   IDPrefix = "jcloc"
	PrefixCategoryRequest       IDPrefix = "catrq"
	PrefixInvoice               IDPrefix = "inv"
	PrefixCompanyProfile        IDPrefix = "cbp"
	PrefixShopUpdate            IDPrefix = "shupd"
	PrefixShopUpdateProduct     IDPrefix = "shupp"
	PrefixLanguage              IDPrefix = "lang"
	PrefixQRCode                IDPrefix = "qr"
	PrefixQRScanEvent           IDPrefix = "qrsc"
	PrefixFollowerNotifDelivery IDPrefix = "fnd"
	PrefixStoreDiscount         IDPrefix = "sdsc"

	// Booking & appointment system (additive, isolated — see BOOKING_PLAN.md).
	PrefixBookingService      IDPrefix = "bsvc"
	PrefixBookingResource     IDPrefix = "bres"
	PrefixBooking             IDPrefix = "bkg"
	PrefixBookingEvent        IDPrefix = "bevt"
	PrefixBookingWaitlist     IDPrefix = "bwl"
	PrefixBookingConfigOvr    IDPrefix = "bcfg"
	PrefixBookingAvailRule    IDPrefix = "bavr"
	PrefixBookingAvailExc     IDPrefix = "bave"
	PrefixBookingNotifSub     IDPrefix = "bns"
	PrefixBookingBlock        IDPrefix = "bblk"
	PrefixBlockedCustomer     IDPrefix = "bcus"
	PrefixBookingNotifLog     IDPrefix = "bnl"
	PrefixCustomerBookingProf IDPrefix = "cbkp"
)

// allPrefixes is the authoritative registry of every entity prefix. Used by
// tests to guarantee uniqueness and bounded length.
var allPrefixes = []IDPrefix{
	PrefixUser, PrefixAddress, PrefixUserAddress, PrefixCountry, PrefixAdmin,
	PrefixShopVerif, PrefixShopVerifHist, PrefixCategory,
	PrefixCategoryImage, PrefixSubCategory, PrefixDepartment,
	PrefixProduct, PrefixProductItem, PrefixProductItemView, PrefixProductImage,
	PrefixProductFilter, PrefixBrand, PrefixVariation,
	PrefixVariationOption, PrefixSubTypeAttr, PrefixSubTypeAttrOpt, PrefixWishList,
	PrefixCart, PrefixCartItem, PrefixOrder, PrefixOrderLine, PrefixOrderReturn,
	PrefixFeedback, PrefixOffer, PrefixOfferCategory, PrefixOfferProduct,
	PrefixCoupon, PrefixCouponUses, PrefixWallet, PrefixTransaction,
	PrefixAdvertisement, PrefixAdvertRequest, PrefixNotification, PrefixDeviceToken, PrefixShop,
	PrefixShopReferral, PrefixRole, PrefixRolePermission, PrefixShopOffer, PrefixShopDepartment, PrefixShopTime, PrefixShopSocial,
	PrefixPaymentMethod, PrefixAlert, PrefixAlertAction, PrefixAlertTemplate,
	PrefixSellerAlertLog, PrefixPromotion, PrefixPromotionType, PrefixPromotionCat,
	PrefixBanner, PrefixSubscPlan, PrefixSubscOrder, PrefixUserSubsc,
	PrefixOTPRequest, PrefixLoginAudit, PrefixUserConsent, PrefixAuditLog,
	PrefixMobileUser, PrefixOtpSession, PrefixGuest,
	PrefixJob, PrefixJobCategory, PrefixJobSubCategory, PrefixJobLocation,
	PrefixJobFilter, PrefixJobCategoryFilter, PrefixJobCategoryLocation,
	PrefixCategoryRequest, PrefixInvoice, PrefixCompanyProfile,
	PrefixShopUpdate, PrefixShopUpdateProduct,
	PrefixLanguage, PrefixQRCode, PrefixQRScanEvent,
	PrefixRewardAccount, PrefixRewardLedger, PrefixShopPurchase, PrefixRewardAdjust,
	PrefixFollowerNotifDelivery,
	PrefixStoreDiscount,
	PrefixPromotionProduct,
	PrefixBookingService, PrefixBookingResource, PrefixBooking, PrefixBookingEvent,
	PrefixBookingWaitlist, PrefixBookingConfigOvr, PrefixBookingAvailRule,
	PrefixBookingAvailExc, PrefixBookingNotifSub, PrefixBookingNotifLog,
	PrefixCustomerBookingProf, PrefixBookingBlock, PrefixBlockedCustomer,
}

// NewID returns a fresh typed-prefix identifier, e.g. "usr_x7k2q9m4p3...".
func NewID(p IDPrefix) string {
	return string(p) + idSeparator + cuid2.Generate()
}

// PrefixOf extracts the prefix portion of an id, or "" if it is unprefixed.
func PrefixOf(id string) IDPrefix {
	if i := strings.Index(id, idSeparator); i > 0 {
		return IDPrefix(id[:i])
	}
	return ""
}

// HasPrefix reports whether id carries the given entity prefix.
func HasPrefix(id string, p IDPrefix) bool {
	return strings.HasPrefix(id, string(p)+idSeparator)
}
