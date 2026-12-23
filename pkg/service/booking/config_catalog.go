// Package booking holds the pure (DB-free) engine for the booking system:
// the config catalog + resolver, slot generation, and duration statistics.
// Everything here is unit-testable without a database.
package booking

// ConfigType is the value type of a config key.
type ConfigType string

const (
	TypeInt      ConfigType = "int"
	TypeNumber   ConfigType = "number"
	TypeBool     ConfigType = "bool"
	TypeString   ConfigType = "string"
	TypeEnum     ConfigType = "enum"
	TypeJSON     ConfigType = "json"
	TypeDuration ConfigType = "duration_min"
)

// Level mirrors domain.ConfigLevel but kept local so this package has no
// dependency on domain (keeps the engine pure/portable).
const (
	LevelPlatform = "PLATFORM"
	LevelCategory = "CATEGORY"
	LevelShop     = "SHOP"
	LevelService  = "SERVICE"
	LevelResource = "RESOURCE"
)

// ConfigKeyDef is the schema + platform default for one config key. This is the
// authoritative platform-default layer and the validation source of truth.
type ConfigKeyDef struct {
	Key            string
	Type           ConfigType
	Default        any
	Min            *float64
	Max            *float64
	Enum           []string
	LevelsAllowed  []string
	SellerEditable bool
	Description    string
}

func f(v float64) *float64 { return &v }

// allLevels / opsLevels / shopLevels are common level sets.
var (
	allLevels      = []string{LevelPlatform, LevelCategory, LevelShop, LevelService, LevelResource}
	svcLevels      = []string{LevelPlatform, LevelCategory, LevelShop, LevelService}
	shopLevels     = []string{LevelPlatform, LevelCategory, LevelShop}
	platformLevels = []string{LevelPlatform}
)

// catalogList is the ordered catalog. Defaults come straight from
// LOCAZAR_BOOKING_SPEC.md §3.2 — this is the single place those numbers live.
var catalogList = []ConfigKeyDef{
	// ── General ──────────────────────────────────────────────────────────
	{Key: "booking.enabled", Type: TypeBool, Default: false, LevelsAllowed: shopLevels, SellerEditable: true, Description: "Per-shop ON/OFF switch"},
	{Key: "booking.pausedUntil", Type: TypeString, Default: nil, LevelsAllowed: shopLevels, SellerEditable: true, Description: "Band for today — ISO-8601 timestamp or null"},
	{Key: "booking.enabledModes", Type: TypeJSON, Default: []any{"SLOT", "TOKEN"}, LevelsAllowed: shopLevels, SellerEditable: false, Description: "Which modes a shop may use"},
	{Key: "booking.approvalMode", Type: TypeEnum, Default: "AUTO_CONFIRM", Enum: []string{"AUTO_CONFIRM", "REQUEST"}, LevelsAllowed: svcLevels, SellerEditable: true, Description: "AUTO_CONFIRM or REQUEST"},
	{Key: "booking.maxAdvanceDays", Type: TypeInt, Default: 14, Min: f(0), Max: f(365), LevelsAllowed: svcLevels, SellerEditable: true, Description: "How far ahead a customer may book"},
	{Key: "booking.minLeadMin", Type: TypeDuration, Default: 30, Min: f(0), Max: f(1440), LevelsAllowed: svcLevels, SellerEditable: true, Description: "Earliest bookable time from now"},
	{Key: "booking.timezone", Type: TypeString, Default: "Asia/Kolkata", LevelsAllowed: shopLevels, SellerEditable: false, Description: "Store UTC, display local"},
	{Key: "booking.showProviderNames", Type: TypeBool, Default: true, LevelsAllowed: shopLevels, SellerEditable: false, Description: "Show service provider names to customers (the \"Who would you like?\" choice and the provider on a booking). Off hides them in the customer apps"},
	{Key: "booking.priceDisplay", Type: TypeBool, Default: true, LevelsAllowed: svcLevels, SellerEditable: true, Description: "Show price, pay at shop"},
	{Key: "slot.holdMin", Type: TypeDuration, Default: 5, Min: f(0), Max: f(60), LevelsAllowed: svcLevels, SellerEditable: false, Description: "Optional hold while on confirm screen"},

	// ── Availability fallback (used when a shop has no working-hours rules) ──
	{Key: "availability.defaultOpen", Type: TypeString, Default: "10:00", LevelsAllowed: shopLevels, SellerEditable: true, Description: "Default opening time (HH:MM) when no working-hours rule is set"},
	{Key: "availability.defaultClose", Type: TypeString, Default: "21:00", LevelsAllowed: shopLevels, SellerEditable: true, Description: "Default closing time (HH:MM) when no working-hours rule is set"},

	// ── Cancellation ─────────────────────────────────────────────────────
	// Platform-only (not seller-editable): the admin portal curates one shared
	// list of quick-pick cancel reasons every seller sees. A seller may still
	// type a free-text note instead of picking one.
	{Key: "booking.cancelReasons", Type: TypeJSON, Default: []any{
		"Seller unavailable", "Shop closed today", "Customer requested reschedule",
		"Resource unavailable", "Weather / unavoidable circumstances", "Other",
	}, LevelsAllowed: platformLevels, SellerEditable: false, Description: "Default quick-pick reasons shown to a seller cancelling a booking"},

	// ── Service booking requests ─────────────────────────────────────────
	// Set in the admin portal (Booking Types page). A request the seller has
	// not answered by then is marked expired and the customer is told.
	{Key: "serviceRequest.expiryHours", Type: TypeInt, Default: 48, Min: f(1), Max: f(720), LevelsAllowed: platformLevels, SellerEditable: false, Description: "Hours a booking request waits for the seller before it expires"},

	// ── Slots & durations ────────────────────────────────────────────────
	{Key: "slot.stepMin", Type: TypeDuration, Default: 15, Min: f(1), Max: f(240), LevelsAllowed: svcLevels, SellerEditable: true, Description: "Slot granularity"},
	{Key: "slot.bufferMin", Type: TypeDuration, Default: 5, Min: f(0), Max: f(120), LevelsAllowed: svcLevels, SellerEditable: true, Description: "Buffer added after each booking"},
	{Key: "slot.planningPercentile", Type: TypeInt, Default: 80, Min: f(1), Max: f(100), LevelsAllowed: svcLevels, SellerEditable: false, Description: "Percentile used to hand out slots"},
	{Key: "duration.predictionPercentile", Type: TypeInt, Default: 50, Min: f(1), Max: f(100), LevelsAllowed: svcLevels, SellerEditable: false, Description: "Percentile used for live ETA"},
	{Key: "duration.historySamples", Type: TypeInt, Default: 20, Min: f(1), Max: f(500), LevelsAllowed: allLevels, SellerEditable: false, Description: "How many samples to keep"},
	{Key: "duration.minSamples", Type: TypeInt, Default: 5, Min: f(1), Max: f(100), LevelsAllowed: allLevels, SellerEditable: false, Description: "Samples before stats replace fallback"},
	{Key: "duration.fallbackMultiplier", Type: TypeNumber, Default: 1.2, Min: f(0.1), Max: f(5), LevelsAllowed: allLevels, SellerEditable: false, Description: "menu duration x this until enough samples"},
	{Key: "slack.mode", Type: TypeEnum, Default: "NONE", Enum: []string{"ABSORBER_BLOCKS", "UTILIZATION_CAP", "NONE"}, LevelsAllowed: svcLevels, SellerEditable: false, Description: "Slack-absorption strategy. NONE by default: ABSORBER_BLOCKS holds back a block every few hours, which cut the day into pieces too short for longer services"},
	{Key: "slack.absorberBlockMin", Type: TypeDuration, Default: 15, Min: f(0), Max: f(240), LevelsAllowed: svcLevels, SellerEditable: false, Description: "Length of each absorber block"},
	{Key: "slack.absorberEveryMin", Type: TypeDuration, Default: 120, Min: f(1), Max: f(1440), LevelsAllowed: svcLevels, SellerEditable: false, Description: "Interval between absorber blocks"},
	{Key: "slack.utilizationCap", Type: TypeNumber, Default: 0.85, Min: f(0), Max: f(1), LevelsAllowed: svcLevels, SellerEditable: false, Description: "Max utilization when slack.mode=UTILIZATION_CAP"},

	// ── Wait-time / ETA engine ───────────────────────────────────────────
	{Key: "wait.targetMedianMin", Type: TypeDuration, Default: 5, Min: f(0), Max: f(240), LevelsAllowed: shopLevels, SellerEditable: false, Description: "Target median wait"},
	{Key: "wait.targetP90Min", Type: TypeDuration, Default: 15, Min: f(0), Max: f(480), LevelsAllowed: shopLevels, SellerEditable: false, Description: "Target P90 wait"},
	{Key: "eta.recomputeIntervalSec", Type: TypeInt, Default: 120, Min: f(10), Max: f(3600), LevelsAllowed: shopLevels, SellerEditable: false, Description: "ETA recompute cadence"},
	{Key: "eta.minRemainingMin", Type: TypeDuration, Default: 2, Min: f(0), Max: f(120), LevelsAllowed: shopLevels, SellerEditable: false, Description: "Floor on remaining time for in-service job"},
	{Key: "eta.notifyOnChangeMin", Type: TypeDuration, Default: 3, Min: f(0), Max: f(120), LevelsAllowed: shopLevels, SellerEditable: false, Description: "Delay change before re-notifying"},
	{Key: "eta.arriveLaterThresholdMin", Type: TypeDuration, Default: 5, Min: f(0), Max: f(120), LevelsAllowed: shopLevels, SellerEditable: false, Description: "Above this, give a new arrival time"},
	{Key: "eta.majorDelayMin", Type: TypeDuration, Default: 10, Min: f(0), Max: f(240), LevelsAllowed: shopLevels, SellerEditable: false, Description: "Escalate channel above this delay"},
	{Key: "eta.yourTurnLeadMin", Type: TypeDuration, Default: 5, Min: f(0), Max: f(120), LevelsAllowed: shopLevels, SellerEditable: true, Description: "Lead time for YOUR_TURN notice"},
	{Key: "reassign.enabled", Type: TypeBool, Default: true, LevelsAllowed: svcLevels, SellerEditable: false, Description: "Allow auto-reassignment"},
	{Key: "reassign.delayThresholdMin", Type: TypeDuration, Default: 10, Min: f(0), Max: f(240), LevelsAllowed: svcLevels, SellerEditable: false, Description: "Delay that triggers reassign attempt"},
	{Key: "reassign.askIfSpecificStylist", Type: TypeBool, Default: true, LevelsAllowed: svcLevels, SellerEditable: false, Description: "Ask before moving a specific-staff booking"},
	{Key: "walkin.enabled", Type: TypeBool, Default: true, LevelsAllowed: shopLevels, SellerEditable: true, Description: "Allow walk-ins"},
	{Key: "walkin.maxAddedDelayMin", Type: TypeDuration, Default: 5, Min: f(0), Max: f(120), LevelsAllowed: shopLevels, SellerEditable: false, Description: "Max delay a walk-in may add to booked customers"},
	{Key: "late.graceMin", Type: TypeDuration, Default: 10, Min: f(0), Max: f(120), LevelsAllowed: svcLevels, SellerEditable: true, Description: "Grace period before no-show allowed"},
	{Key: "late.allowSwapWithNextPresent", Type: TypeBool, Default: true, LevelsAllowed: svcLevels, SellerEditable: false, Description: "Serve a present customer if one is late"},

	// ── No-show controls (no payments) ───────────────────────────────────
	{Key: "otp.requiredForFirstBooking", Type: TypeBool, Default: true, LevelsAllowed: shopLevels, SellerEditable: false, Description: "Require OTP on a customer's first booking"},
	{Key: "confirm.askBeforeMin", Type: TypeDuration, Default: 60, Min: f(0), Max: f(10080), LevelsAllowed: svcLevels, SellerEditable: false, Description: "When to ask for confirmation before start"},
	{Key: "confirm.autoReleaseBeforeMin", Type: TypeDuration, Default: 30, Min: f(0), Max: f(10080), LevelsAllowed: svcLevels, SellerEditable: false, Description: "Auto-release if unconfirmed by this lead"},
	{Key: "confirm.autoReleaseEnabled", Type: TypeBool, Default: true, LevelsAllowed: svcLevels, SellerEditable: false, Description: "Enable auto-release of unconfirmed bookings"},
	{Key: "waitlist.enabled", Type: TypeBool, Default: true, LevelsAllowed: svcLevels, SellerEditable: true, Description: "Enable waitlist"},
	{Key: "waitlist.holdMin", Type: TypeDuration, Default: 10, Min: f(0), Max: f(240), LevelsAllowed: svcLevels, SellerEditable: false, Description: "How long a waitlist offer is held"},
	{Key: "customer.maxActivePerShop", Type: TypeInt, Default: 2, Min: f(1), Max: f(50), LevelsAllowed: shopLevels, SellerEditable: false, Description: "Max active bookings per customer per shop"},
	{Key: "reliability.restrictAfterNoShows", Type: TypeInt, Default: 2, Min: f(1), Max: f(50), LevelsAllowed: shopLevels, SellerEditable: false, Description: "No-shows before max-active is reduced"},
	{Key: "reliability.restrictedMaxActive", Type: TypeInt, Default: 1, Min: f(0), Max: f(50), LevelsAllowed: shopLevels, SellerEditable: false, Description: "Max active after restriction"},
	{Key: "reliability.sameDayOnlyAfterNoShows", Type: TypeInt, Default: 3, Min: f(1), Max: f(50), LevelsAllowed: shopLevels, SellerEditable: false, Description: "Same-day-only after this many no-shows"},
	{Key: "reliability.decayDays", Type: TypeInt, Default: 90, Min: f(1), Max: f(3650), LevelsAllowed: shopLevels, SellerEditable: false, Description: "No-shows older than this stop counting"},
	{Key: "reliability.regularBadgeAfterCompleted", Type: TypeInt, Default: 5, Min: f(1), Max: f(1000), LevelsAllowed: shopLevels, SellerEditable: false, Description: "Completed bookings for Regular badge"},
	{Key: "overbook.enabled", Type: TypeBool, Default: false, LevelsAllowed: svcLevels, SellerEditable: false, Description: "Enable overbooking"},
	{Key: "overbook.extraPerNSlots", Type: TypeInt, Default: 1, Min: f(0), Max: f(100), LevelsAllowed: svcLevels, SellerEditable: false, Description: "Extra bookings per N slots"},
	{Key: "overbook.nSlots", Type: TypeInt, Default: 10, Min: f(1), Max: f(1000), LevelsAllowed: svcLevels, SellerEditable: false, Description: "N in overbook.extraPerNSlots"},
	{Key: "cancel.lateCancelMin", Type: TypeDuration, Default: 120, Min: f(0), Max: f(10080), LevelsAllowed: svcLevels, SellerEditable: false, Description: "Cancel inside this window counts against reliability"},

	// ── Booking rules (seller-app/docs booking scenarios and rules) ──────
	{Key: "payments.enabled", Type: TypeBool, Default: false, LevelsAllowed: shopLevels, SellerEditable: false, Description: "Online payments (deposits, fees, refunds). Off: customers book free and pay at the shop; owner approval, strikes and notifications apply instead"},
	{Key: "customer.maxActivePerShopPerDay", Type: TypeInt, Default: 2, Min: f(1), Max: f(50), LevelsAllowed: shopLevels, SellerEditable: false, Description: "Max active bookings one customer may hold at a shop on the same day (stops slot hoarding)"},
	{Key: "customer.noShowWindowDays", Type: TypeInt, Default: 180, Min: f(1), Max: f(3650), LevelsAllowed: shopLevels, SellerEditable: false, Description: "No-shows older than this stop counting (6 months)"},
	{Key: "customer.noShowsNeedConfirmAt", Type: TypeInt, Default: 2, Min: f(1), Max: f(50), LevelsAllowed: shopLevels, SellerEditable: false, Description: "At this many recent no-shows a booking is never auto-accepted and needs a reminder confirmation"},
	{Key: "customer.noShowsNeedApprovalAt", Type: TypeInt, Default: 3, Min: f(1), Max: f(50), LevelsAllowed: shopLevels, SellerEditable: true, Description: "At this many recent no-shows the owner must approve (or the customer is refused, see customer.noShowPolicy)"},
	{Key: "customer.noShowPolicy", Type: TypeEnum, Default: "REQUIRE_APPROVAL", Enum: []string{"REQUIRE_APPROVAL", "BLOCK"}, LevelsAllowed: shopLevels, SellerEditable: true, Description: "What happens to a customer at or over the no-show limit when payments are off"},
	{Key: "slot.lowPriorityEnabled", Type: TypeBool, Default: true, LevelsAllowed: svcLevels, SellerEditable: false, Description: "Mark starts that leave an unbookable gap as low priority"},
	{Key: "slot.lowPriorityShowBelow", Type: TypeInt, Default: 3, Min: f(0), Max: f(100), LevelsAllowed: svcLevels, SellerEditable: false, Description: "Show low-priority starts only when fewer normal starts than this remain"},
	{Key: "slot.alternatives", Type: TypeInt, Default: 3, Min: f(0), Max: f(10), LevelsAllowed: shopLevels, SellerEditable: false, Description: "How many other free times to suggest when a slot was just taken"},

	{Key: "request.replyWindowMin", Type: TypeDuration, Default: 15, Min: f(5), Max: f(60), LevelsAllowed: svcLevels, SellerEditable: true, Description: "Minutes the owner has to answer a request (starts at opening time when it arrives outside working hours)"},
	{Key: "request.expiryEnabled", Type: TypeBool, Default: false, LevelsAllowed: shopLevels, SellerEditable: true, Description: "Expire unanswered requests after the reply window and release the slot"},
	{Key: "booking.maxReschedules", Type: TypeInt, Default: 2, Min: f(0), Max: f(5), LevelsAllowed: svcLevels, SellerEditable: true, Description: "How many times a customer may reschedule one booking (0 = not allowed)"},
	{Key: "reschedule.proposalWindowMin", Type: TypeDuration, Default: 120, Min: f(5), Max: f(1440), LevelsAllowed: shopLevels, SellerEditable: false, Description: "How long a customer has to answer a time the owner proposed"},
	{Key: "customer.lateCancelCountsAsStrike", Type: TypeBool, Default: false, LevelsAllowed: shopLevels, SellerEditable: true, Description: "A late cancellation adds to the customer's strikes, like a no-show"},

	{Key: "arrival.automationEnabled", Type: TypeBool, Default: false, LevelsAllowed: shopLevels, SellerEditable: true, Description: "Let the system act on late and missing customers: no-show prompts, automatic no-show, automatic completion and overrun messages"},
	{Key: "arrival.promptEnabled", Type: TypeBool, Default: true, LevelsAllowed: shopLevels, SellerEditable: true, Description: "Tell the owner once when a booked customer hasn't arrived (so they can mark a no-show and free the slot). Never changes a booking; the automatic actions stay under arrival.automationEnabled"},
	{Key: "late.limitMin", Type: TypeDuration, Default: 15, Min: f(5), Max: f(60), LevelsAllowed: svcLevels, SellerEditable: true, Description: "Minutes after the start with no check-in before the owner is asked to mark a no-show"},
	{Key: "late.action", Type: TypeEnum, Default: "ASK", Enum: []string{"ASK", "SHORTEN", "FULL"}, LevelsAllowed: svcLevels, SellerEditable: true, Description: "What happens to a customer who arrives past the grace period: ask the owner each time, shorten the service to fit, or serve in full"},
	{Key: "late.waitMoreMin", Type: TypeDuration, Default: 10, Min: f(1), Max: f(60), LevelsAllowed: shopLevels, SellerEditable: false, Description: "How long \"Wait\" holds off the no-show prompt"},
	{Key: "noshow.autoAfterHours", Type: TypeInt, Default: 2, Min: f(0), Max: f(24), LevelsAllowed: shopLevels, SellerEditable: true, Description: "Hours after the end time when a booking nobody marked becomes a no-show (0 = off)"},
	{Key: "noshow.undoWindowMin", Type: TypeDuration, Default: 120, Min: f(0), Max: f(1440), LevelsAllowed: shopLevels, SellerEditable: false, Description: "How long after marking a no-show it can be undone (removes the strike)"},
	{Key: "noshow.completeWindowHours", Type: TypeInt, Default: 24, Min: f(0), Max: f(168), LevelsAllowed: shopLevels, SellerEditable: false, Description: "How long after a no-show it can still be changed to completed"},
	{Key: "service.autoCompleteAfterMin", Type: TypeDuration, Default: 30, Min: f(0), Max: f(1440), LevelsAllowed: shopLevels, SellerEditable: true, Description: "Minutes after the planned end when a started service is completed automatically (0 = off)"},
	{Key: "overrun.notifyAfterMin", Type: TypeDuration, Default: 10, Min: f(0), Max: f(30), LevelsAllowed: shopLevels, SellerEditable: true, Description: "Tell the next customer when the service before them runs this many minutes over (0 = off)"},

	// ── Request mode (seller approval) ───────────────────────────────────
	{Key: "request.sellerReminderAfterMin", Type: TypeDuration, Default: 10, Min: f(0), Max: f(1440), LevelsAllowed: svcLevels, SellerEditable: false, Description: "Remind seller after this long"},
	{Key: "request.autoReplyAfterMin", Type: TypeDuration, Default: 20, Min: f(0), Max: f(1440), LevelsAllowed: svcLevels, SellerEditable: false, Description: "Auto-reply busy + alternatives after this long"},

	// ── Mode-specific ────────────────────────────────────────────────────
	{Key: "token.serviceTimeSource", Type: TypeEnum, Default: "HISTORY", Enum: []string{"HISTORY", "FIXED"}, LevelsAllowed: svcLevels, SellerEditable: false, Description: "How TOKEN service time is derived"},
	{Key: "token.fixedServiceMin", Type: TypeDuration, Default: 15, Min: f(1), Max: f(480), LevelsAllowed: svcLevels, SellerEditable: true, Description: "Fixed TOKEN service time"},
	{Key: "token.maxQueueLength", Type: TypeInt, Default: 30, Min: f(1), Max: f(1000), LevelsAllowed: svcLevels, SellerEditable: true, Description: "Max TOKEN queue length"},
	{Key: "window.lengthMin", Type: TypeDuration, Default: 120, Min: f(15), Max: f(1440), LevelsAllowed: svcLevels, SellerEditable: true, Description: "WINDOW length"},
	{Key: "window.travelBufferMin", Type: TypeDuration, Default: 30, Min: f(0), Max: f(480), LevelsAllowed: svcLevels, SellerEditable: false, Description: "Travel buffer between home visits"},
	{Key: "window.capacityPerResource", Type: TypeInt, Default: 1, Min: f(1), Max: f(100), LevelsAllowed: allLevels, SellerEditable: false, Description: "Jobs per window per resource"},
	{Key: "turnaround.days", Type: TypeInt, Default: 5, Min: f(0), Max: f(365), LevelsAllowed: svcLevels, SellerEditable: true, Description: "Turnaround days"},
	{Key: "turnaround.dailyCapacity", Type: TypeInt, Default: 10, Min: f(1), Max: f(10000), LevelsAllowed: svcLevels, SellerEditable: true, Description: "Drop-offs accepted per day"},
	{Key: "rental.blockMin", Type: TypeDuration, Default: 60, Min: f(5), Max: f(1440), LevelsAllowed: svcLevels, SellerEditable: true, Description: "Rental block length"},
	{Key: "pickup.prepLeadMin", Type: TypeDuration, Default: 120, Min: f(0), Max: f(10080), LevelsAllowed: svcLevels, SellerEditable: true, Description: "Minimum prep lead before pickup"},
	{Key: "pickup.perSlotCapacity", Type: TypeInt, Default: 5, Min: f(1), Max: f(1000), LevelsAllowed: svcLevels, SellerEditable: true, Description: "Orders per pickup slot"},

	// ── Notifications ────────────────────────────────────────────────────
	{Key: "notify.channelOrder", Type: TypeJSON, Default: []any{"APP_PUSH", "WEB_PUSH", "WHATSAPP", "SMS"}, LevelsAllowed: shopLevels, SellerEditable: false, Description: "Channel preference order"},
	{Key: "notify.quietHours", Type: TypeJSON, Default: map[string]any{"start": "22:00", "end": "07:00", "exceptEvents": []any{"YOUR_TURN"}}, LevelsAllowed: shopLevels, SellerEditable: false, Description: "Quiet hours window + exceptions"},
	{Key: "notify.whatsapp.enabled", Type: TypeBool, Default: false, LevelsAllowed: shopLevels, SellerEditable: false, Description: "WhatsApp channel (off until templates approved)"},
	{Key: "notify.sms.enabled", Type: TypeBool, Default: false, LevelsAllowed: shopLevels, SellerEditable: false, Description: "SMS channel (off until DLT registration done)"},
	{Key: "notify.language", Type: TypeString, Default: "hi-Latn", LevelsAllowed: shopLevels, SellerEditable: true, Description: "Template language"},
	{Key: "seller.alertSound", Type: TypeString, Default: "booking_alert", LevelsAllowed: shopLevels, SellerEditable: true, Description: "Seller new-booking alert sound"},
	{Key: "seller.whatsappEscalateAfterMin", Type: TypeDuration, Default: 5, Min: f(0), Max: f(240), LevelsAllowed: shopLevels, SellerEditable: false, Description: "Escalate to WhatsApp if unseen this long"},
	{Key: "seller.weeklySummaryEnabled", Type: TypeBool, Default: true, LevelsAllowed: shopLevels, SellerEditable: true, Description: "Send weekly summary"},
}

// catalogByKey indexes catalogList for O(1) lookup. Built once at init.
var catalogByKey = func() map[string]ConfigKeyDef {
	m := make(map[string]ConfigKeyDef, len(catalogList))
	for _, d := range catalogList {
		m[d.Key] = d
	}
	return m
}()

// Catalog returns the full ordered catalog (defensive copy of the slice).
func Catalog() []ConfigKeyDef {
	out := make([]ConfigKeyDef, len(catalogList))
	copy(out, catalogList)
	return out
}

// Lookup returns the definition for a key and whether it exists.
func Lookup(key string) (ConfigKeyDef, bool) {
	d, ok := catalogByKey[key]
	return d, ok
}
