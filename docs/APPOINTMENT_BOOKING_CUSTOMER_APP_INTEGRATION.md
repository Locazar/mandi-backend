# Appointment booking: integrating the Locazar customer app

**Audience:** developers of the Locazar customer apps (Android/Kotlin, iOS) who need to add
appointment booking by calling the `mandi-backend` APIs.
**Status of this document:** describes the API as it is in the repository today. The customer
web app (`customer-web-app`) already implements everything below and is the reference
implementation (file pointers in [§14](#14-reference-implementation-and-test-checklist)).

---

## 1. What this feature is

A customer picks a **service** at a **shop** (for example *Haircut* at a salon), optionally a
**staff member**, a **day and time**, gives their **name and mobile number**, and the shop gets
a booking. There is **no online payment**: the customer pays at the shop (cash or UPI).

Key ideas:

| Term | Meaning |
|---|---|
| Shop | A seller's shop. Identified by `shop_id` (e.g. `shp_jh6s7akia6shai4z20j1jya0`). |
| Service | Something bookable at a shop (`id` like `bsvc_…`), with a duration and an optional display price. |
| Staff | A person at the shop who performs services (`id` like `bres_…`). "Any available" is allowed. |
| Slot | A free start time for a service on a day. Returned by the availability API. |
| Booking | The reservation. Identified by `id` and by a short public **`code`** used in all customer actions. |
| Mode | `SLOT` (fixed time, covered in detail here) or `TOKEN` (queue number, [§6.7](#67-queue-token-booking-token-mode)). |

A shop only offers booking if **an admin enabled it for that shop** *and* the seller turned it on.
A shop that is not enabled behaves as "booking off" everywhere (config says `enabled:false`,
no slots, create is refused). The app must hide the booking UI for such shops ([§5](#5-showing-the-book-button)).

---

## 2. Conventions

### Base URL
`https://api.locazar.com` (production). All paths below start with `/api/booking`.

### Authentication

| Calls | Auth |
|---|---|
| Reading shop booking info (`bookable`, `config`, `services`, `staff`, `availability`) | **None** |
| By-code actions (`/public/b/:code/...`: status, cancel, check-in, running-late, reschedule, proposals, feedback) | **None.** The unguessable booking `code` is the credential. |
| **Create a booking** (`POST /create`, `POST /token`) | **Bearer access token** of the signed-in customer: `Authorization: Bearer <access_token>`. Same token as the rest of the customer app. |
| Linking a push token to the customer ([§11](#11-push-notifications)) | Bearer access token |

A guest (not signed in) must sign in with the existing phone + OTP flow **before** the create
call. Collect the booking details first, run sign-in, then submit, so the customer loses nothing.

### Response envelope
Every response is JSON in this shape:

```json
{ "success": true,  "message": "Availability", "data": [ ... ] }
{ "success": false, "message": "Failed to create booking", "error": ["that slot has just been taken"], "data": { "alternatives": [ ... ] } }
```

* `error` is an array of strings; **`error[0]` is the specific reason**, `message` is generic.
* On some errors `data` carries extra help ([§9](#9-errors)).

### Times and time zones
* All timestamps are **RFC 3339 in UTC** (`2030-06-04T04:30:00Z`).
* The shop's time zone is `config.timezone` (default `Asia/Kolkata`). **Display and group times in
  the shop's zone, not the phone's.**
* Dates in query strings are `YYYY-MM-DD` and mean the **shop's local day**.
* Money is in **minor units** (paise): `price_display_amount_minor: 30000` = ₹300, with
  `price_display_currency: "INR"`.

### IDs
Strings with a prefix (`shp_`, `bsvc_`, `bres_`, `bkg_`). Treat them as opaque.

---

## 3. The customer journey and which API each screen uses

```
Shop page / product page
  └─ "Book appointment" button ........ GET /bookable   (+ GET /shops/:id/config)
       │
Booking screen
  ├─ 1 Choose a service ................ GET /shops/:id/services
  ├─ 2 Who would you like? ............. GET /shops/:id/staff
  ├─ 3 Pick a day and time ............. GET /shops/:id/availability   (one call per day)
  └─ 4 Name + mobile number ............ (local validation)
       │  [guest → phone + OTP sign-in, then continue]
       ▼
  Request booking ...................... POST /create
       │      ├─ 201 → confirmation screen
       │      └─ 409 slot taken → show alternatives, refresh availability
       ▼
Confirmation (code, add to calendar, directions)

My bookings
  ├─ each saved booking .................. GET  /public/b/:code
  ├─ Cancel ............................ POST /public/b/:code/cancel
  ├─ "I'm running late" ................ POST /public/b/:code/running-late
  ├─ Change time ....................... POST /public/b/:code/reschedule
  ├─ Shop proposed a new time .......... POST /public/b/:code/proposal/accept | decline
  ├─ "I've arrived" .................... POST /public/b/:code/checkin
  └─ Rate the visit .................... GET/POST /public/b/:code/feedback
```

---

## 4. Quick start (curl)

```bash
BASE=https://api.locazar.com

# Which of these shops can be booked right now?
curl "$BASE/api/booking/bookable?shop_ids=shp_a,shp_b"

# Shop booking settings, services, staff
curl "$BASE/api/booking/shops/shp_a/config"
curl "$BASE/api/booking/shops/shp_a/services"
curl "$BASE/api/booking/shops/shp_a/staff"

# Free times for one service on one day (any staff)
curl "$BASE/api/booking/shops/shp_a/availability?date=2030-06-04&serviceIds=bsvc_x"

# Create a booking (needs the customer's token)
curl -X POST "$BASE/api/booking/create" \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H "Idempotency-Key: 6f1c0f0e-3f1e-4a1d-9d6b-2c7a4b8d9e10" \
  -H "Content-Type: application/json" \
  -d '{"shop_id":"shp_a","service_ids":["bsvc_x"],"start":"2030-06-04T04:30:00Z",
       "name":"Asha Verma","phone":"9876543210","note":""}'

# Check / cancel by code
curl "$BASE/api/booking/public/b/Ab3xY9kQ"
curl -X POST "$BASE/api/booking/public/b/Ab3xY9kQ/cancel"
```

---

## 5. Showing the Book button

Never show booking UI for a shop that cannot take bookings.

**On lists (home, search, category pages)**: one batch call for all shops on screen.

`GET /api/booking/bookable?shop_ids=<id>,<id>,...` → shops/services that are bookable **now**
(enabled by admin, turned on by the seller, not paused today):

```json
{ "success": true, "message": "Bookable services", "data": [
  { "shop_id": "shp_a", "sub_category_id": "scat_00811", "service_id": "bsvc_x", "mode": "SLOT", "name": "Salon" }
] }
```

A shop with no entry has no booking. A product is a bookable service when its **category name equals
a service `name`** of that shop (case-insensitive); use that to show "Book appointment" on a
service's own page and pre-select that service.

**On the shop page**: call `GET /shops/:shop_id/config` and show the button only when
`enabled == true` and the shop is not paused (`paused` is an RFC 3339 time in the future →
paused; empty string → not paused).

---

## 6. Endpoint reference

### 6.1 Shop booking config
`GET /api/booking/shops/:shop_id/config` · no auth

```json
{ "success": true, "message": "Booking config", "data": {
  "enabled": true,
  "paused": "",
  "enabledModes": ["SLOT", "TOKEN"],
  "approvalMode": "REQUEST",
  "priceDisplay": true,
  "timezone": "Asia/Kolkata",
  "minLeadMin": 30,
  "maxAdvanceDays": 14,
  "cancelCutoffMin": 120,
  "graceMin": 10,
  "slotStepMin": 15
} }
```

| Field | Use in the app |
|---|---|
| `enabled` | Show booking only if `true`. (Also `false` when the admin has not enabled the shop.) |
| `paused` | RFC 3339 time; if in the future the shop paused bookings for today. |
| `approvalMode` | `AUTO_CONFIRM` → booking is **confirmed** immediately. `REQUEST` → status is **REQUESTED** until the shop confirms. Drives the wording: "Booking confirmed" vs "Booking requested". |
| `priceDisplay` | If `false`, never show a price; show "Price at shop". |
| `timezone` | Shop time zone for all display. |
| `minLeadMin` | Earliest bookable start = now + this. |
| `maxAdvanceDays` | How many days ahead can be booked (number of days in the day strip, max 7 shown). |
| `cancelCutoffMin` | Free cancel/change until this many minutes before the start. Show "Free to cancel until …". |
| `graceMin` | Minutes a late customer is waited for; use in the "slot held for N minutes" copy. |

Older servers may omit `cancelCutoffMin`, `graceMin`, `slotStepMin`: default to 120, 10, 15.

### 6.2 Services
`GET /api/booking/shops/:shop_id/services` · no auth

```json
{ "success": true, "message": "Booking services", "data": [
  { "id": "bsvc_x", "shop_id": "shp_a", "sub_category_id": "scat_00811", "name": "Haircut",
    "mode": "SLOT", "menu_duration_min": 30,
    "price_display_amount_minor": 30000, "price_display_currency": "INR",
    "active": true, "sort_order": 0, "slot_step_min": 0,
    "appointment_type": "SALON",
    "image_url": "https://innoida.utho.io/locazar/sub-categories/3f4c….jpg" }
] }
```

* Offer services with `active == true`. For the slot-booking screen use `mode == "SLOT"`.
* `menu_duration_min` is the *menu* time. The real time reserved can be longer (padded for safety), so
  **use `end - start` of the chosen slot as "Takes"**.
* `image_url` is the service's photo. It is a full URL; if it ever starts with `/uploads/`, prefix the
  API base URL. May be empty → show a placeholder.
* `appointment_type` (e.g. `SALON`, `RESTAURANT`) is informational; the customer app does not need to
  filter on it.

### 6.3 Staff
`GET /api/booking/shops/:shop_id/staff` · no auth

```json
{ "success": true, "message": "Booking staff", "data": [
  { "id": "bres_a", "name": "Amit Sharma", "role": "", "service_ids": [] },
  { "id": "bres_b", "name": "Pooja Verma", "role": "", "service_ids": ["bsvc_x"] }
] }
```

* An empty `service_ids` means the person does **all** services; otherwise only those listed. Show a
  person for the chosen service only if `service_ids` is empty or contains it.
* Chairs/equipment are never returned. The list is empty for a shop with booking off or no staff
  (then just offer "Any available").
* Always offer **"Any available"** first (it gets the earliest time).

### 6.4 Availability (free slots)
`GET /api/booking/shops/:shop_id/availability` · no auth

| Query | Required | Meaning |
|---|---|---|
| `date` | yes | `YYYY-MM-DD`, the shop's local day |
| `serviceIds` | yes | comma separated service ids (use one for the single-service flow) |
| `resourceId` | no | a staff id; omit for **any available** |

```json
{ "success": true, "message": "Availability", "data": [
  { "start": "2030-06-04T03:30:00Z", "end": "2030-06-04T04:11:00Z", "resource_id": "bres_a" },
  { "start": "2030-06-04T03:45:00Z", "end": "2030-06-04T04:26:00Z", "resource_id": "bres_b" }
] }
```

Rules the client must respect:

* The list contains **only free start times**. Taken times are simply absent.
* For *any available*, each time appears **once** (the first staff member listed is the one the server
  would assign, least busy first). With a named staff member you get only their times.
* `resource_id` can be sent back as `resource_id` in the create call to pin that person; leave it empty
  for "Any available" and let the server assign.
* The result for a day can be **up to 3 seconds old** (shared cache). It is only a display; the create
  call re-checks the real state ([§6.5](#65-create-a-booking)).
* Empty list = nothing free that day (closed, fully booked, or outside the booking window).
* One call per day. The day strip loads 7 calls in parallel; a failed day must not break the others.
* Hide times that start earlier than `now + minLeadMin` (the server already does; do it again so a screen
  that has been open for a while stays correct).
* Group by the shop's local hour: **Morning** before 12:00, **Afternoon** 12:00–16:59, **Evening** 17:00+.
* Optional `low_priority: true` may appear on a slot; it is already filtered, so ignore it.

### 6.5 Create a booking
`POST /api/booking/create` · **Bearer token required** · optional header `Idempotency-Key`

Request body:

```json
{
  "shop_id": "shp_a",
  "service_ids": ["bsvc_x"],
  "resource_id": "",
  "start": "2030-06-04T04:30:00Z",
  "name": "Asha Verma",
  "phone": "9876543210",
  "note": "First time customer",
  "confirm_overlap": false
}
```

| Field | Rules |
|---|---|
| `shop_id`, `service_ids`, `start` | required. `start` must be one of the start times from availability. |
| `resource_id` | optional. Empty = any available (server assigns, least busy first). |
| `name` | **required**, 1–100 characters. Extra spaces are collapsed. |
| `phone` | **required**, a valid **Indian mobile**: 10 digits starting 6–9. Accepts `98765 43210`, `+91 98765-43210`, `919876543210`, `09876543210`; the server stores `+919876543210`. |
| `note` | optional |
| `confirm_overlap` | send `true` only after the customer said yes to the "you already have a booking at this time" warning |

For a signed-in customer, send the **verified phone of their account** (read it from the profile and show
it read-only). A guest enters a number, then signs in; use the number verified at sign-in.

**`Idempotency-Key` header:** generate a UUID **per booking attempt** and reuse the *same* key for every
retry of that attempt (double tap, network retry). Duplicates return the **original booking** with
`201`, never a second one.

Success `201`:

```json
{ "success": true, "message": "Booking created", "data": {
  "id": "bkg_9x2…", "code": "Ab3xY9kQ", "shop_id": "shp_a",
  "service_ids": ["bsvc_x"], "resource_id": "bres_a", "any_resource": true, "mode": "SLOT",
  "customer_name": "Asha Verma", "customer_phone": "+919876543210",
  "status": "REQUESTED",
  "start_at": "2030-06-04T04:30:00Z", "end_at": "2030-06-04T05:11:00Z",
  "planned_duration_min": 41,
  "price_display_amount_minor": 30000, "price_display_currency": "INR",
  "note": "First time customer", "created_at": "…", "updated_at": "…"
} }
```

* `status` is `CONFIRMED` (auto-confirm shops) or `REQUESTED` (the shop must confirm).
* **Save `code` on the device immediately** (together with shop name and service name). There is no
  "list my bookings" endpoint ([§12](#12-known-gaps)). This list powers *My bookings*.
* `resource_id` tells you who was assigned; resolve the name from the staff list.

### 6.6 Booking status and customer actions (by code)

All use the booking `code`; no auth.

| Action | Request | Notes |
|---|---|---|
| **Get status** | `GET /api/booking/public/b/:code` | Returns the booking (same shape as above). `404` if unknown. |
| **Cancel** | `POST /api/booking/public/b/:code/cancel` | → `CANCELLED_BY_CUSTOMER`, or `CANCELLED_LATE` when cancelled inside the free-cancel window. Returns the updated booking. |
| **I've arrived** | `POST /api/booking/public/b/:code/checkin` | → `CHECKED_IN` |
| **Running late** | `POST …/running-late` body `{"minutes": 15}` | Tells the shop. `409` if not actually late / not allowed. |
| **Change time** | `POST …/reschedule` body `{"start": "<RFC3339>"}` | Moves to another free time. Limited count (default 2) and only outside the free-change window. On `409` the `data.alternatives` lists free times. |
| **Accept the shop's proposed time** | `POST …/proposal/accept` | Use when `proposed_start_at` is set on the booking. |
| **Decline the proposal** | `POST …/proposal/decline` | |
| **Feedback form** | `GET …/feedback` | `{code,status,eligible,submitted,shop_name,services,provider_name,customer_name,completed_at,rating}` |
| **Submit rating** | `POST …/feedback` body `{"rating": 1-5, "tags": ["on_time"], "comment": "…"}` | One per booking; only after `COMPLETED`. |

**Which buttons to show on a booking** (use `status`, `start_at`, `config.cancelCutoffMin`):

| Status | Show |
|---|---|
| `REQUESTED` | Cancel (if before cutoff), "Call the shop" otherwise |
| `CONFIRMED` | Cancel / Change time (before cutoff), Add to calendar, Directions, I'm running late, I've arrived |
| `proposed_start_at` set | "The shop suggested a new time": Accept / Decline |
| `CHECKED_IN`, `IN_SERVICE` | Status only (and "Call the shop") |
| `COMPLETED` | Rate this visit, Book again |
| Cancelled / declined / expired / no-show | Reason (`cancel_reason`), Book again |

Free cancel/change is allowed while `start_at - now >= cancelCutoffMin`. After that, show the shop's
phone number instead of a cancel button (the shop phone is in the shop detail API).

### 6.7 Queue token booking (TOKEN mode)
For services with `mode == "TOKEN"` (no fixed time; the customer takes a number):
`POST /api/booking/token` · Bearer token · body `{"shop_id","service_id","name","phone"}` (same name/phone
rules as above). Response is a booking with `token_number` and `queue_date`; `start_at` is `null`.
Status checks and cancel use the same by-code endpoints.

---

## 7. Data models

### Booking
| Field | Type | Notes |
|---|---|---|
| `id`, `code` | string | `code` is what the app stores and sends. |
| `shop_id`, `service_ids[]`, `resource_id` | | `resource_id` may be `null` for tokens. |
| `mode` | `SLOT` \| `TOKEN` | |
| `status` | string | See [§8](#8-status-lifecycle). Treat **unknown statuses as "not active"** and show a neutral label; new ones can be added. |
| `start_at`, `end_at` | RFC 3339 \| null | null for tokens |
| `token_number`, `queue_date` | | tokens only |
| `customer_name`, `customer_phone` | string | |
| `planned_duration_min` | int | |
| `price_display_amount_minor`, `price_display_currency` | | estimate only; final price is set at the shop |
| `note` | string | the customer's own note |
| `cancel_reason` | string \| null | set on cancel / decline |
| `proposed_start_at`, `proposed_end_at`, `proposal_expires_at` | | the shop suggested a new time |
| `running_late_min`, `late_minutes`, `delay_min`, `predicted_start` | | lateness info |
| `reschedule_count` | int | |
| `created_at`, `updated_at` | | |

### Slot
`{ "start": RFC3339, "end": RFC3339, "resource_id": string }`

### Staff
`{ "id", "name", "role", "service_ids": [] }`

---

## 8. Status lifecycle

```
            ┌──────── shop declines / no reply ──► DECLINED / EXPIRED
REQUESTED ──┤
            └──────── shop confirms ─────────────► CONFIRMED
CONFIRMED ──► CHECKED_IN ──► IN_SERVICE ──► COMPLETED
     │                                          
     ├── customer cancels ─► CANCELLED_BY_CUSTOMER   (CANCELLED_LATE if inside the free window)
     ├── shop cancels ─────► CANCELLED_BY_SELLER
     └── customer never comes ─► NO_SHOW  (can be undone by the shop)
```

| Status | Meaning | Active? |
|---|---|---|
| `REQUESTED` | Waiting for the shop to confirm | yes |
| `CONFIRMED` | Booked | yes |
| `CHECKED_IN` | Customer arrived | yes |
| `IN_SERVICE` | Service under way | yes |
| `COMPLETED` | Done | no |
| `CANCELLED_BY_CUSTOMER`, `CANCELLED_LATE` | Customer cancelled (late = inside the free window) | no |
| `CANCELLED_BY_SELLER` | Shop cancelled (see `cancel_reason`) | no |
| `DECLINED` | Shop declined the request | no |
| `EXPIRED` | The shop did not reply in time (when the shop uses reply deadlines) | no |
| `NO_SHOW` | Customer did not come | no |
| `AUTO_RELEASED`, `INCOMPLETE` | Released automatically / stopped midway | no |

**Upcoming** tab = active statuses; **Past** tab = the rest. Poll `GET /public/b/:code` about every
30 s while any booking is `REQUESTED`, on app foreground, and when a booking push arrives.

---

## 9. Errors

HTTP status → meaning → what the app should do. Always show `error[0]` rewritten into friendly text.

| HTTP | Typical `error[0]` | What to do |
|---|---|---|
| `400` | `Please enter your name` / `Please enter your mobile number` / `Enter a valid 10-digit mobile number` / `Name is too long (100 characters at most)` | Show next to the field. |
| `400` | `requested time is outside the bookable window` | "This time can no longer be booked": go back to times. |
| `400` | `customer has too many active bookings at this shop` | "You already have the maximum number of upcoming bookings here. Cancel one to book another." (Default limit: 2 active, 2 per day.) |
| `400` | `invalid status transition` | The action isn't allowed in the booking's current state: refresh it. |
| `401` | Sign in required | Run phone sign-in, then retry. |
| `403` | `this booking can't be made right now` | Neutral message; do not explain. (The shop's block list.) Offer "Call the shop". |
| `404` | Booking not found | Remove it from My bookings or ask the user to check the code. |
| `409` | `that slot has just been taken` | **Expected under load.** `data.alternatives` = nearest free slots (same shape as availability). Show "That time was just taken. Here are the nearest free times." and **refresh availability**. The lost time should now show as *taken*. |
| `409` | `you already have a booking at this time` | `data.overlapping[]` (`shop_id,start,end`) and `data.can_confirm: true`. Ask the customer; if they confirm, repeat the call with `confirm_overlap: true`. |
| `409` | `booking is not enabled for this shop` / `booking is paused for today` | Hide the booking UI for this shop / tell them to try another day. |
| `409` | reschedule limit reached / too late / same time | Explain; offer "Call the shop". |
| `500` | | "Something went wrong. Please try again." Retry **with the same `Idempotency-Key`**. |

Network failure while creating: retry with the **same** `Idempotency-Key`; if the retry returns a booking,
it is the original one.

---

## 10. Business rules the app should know

| Rule | Value (defaults; each shop can change some) |
|---|---|
| Earliest booking | now + **30 min** (`minLeadMin`) |
| How far ahead | **14 days** (`maxAdvanceDays`); the strip shows at most 7 |
| Slot spacing | every **15 min** (`slotStepMin`); sellers can set a per-service gap (5–240 min) |
| Free cancel/change | until **120 min** before start (`cancelCutoffMin`) |
| Reschedules per booking | **2** |
| Active bookings per customer per shop | **2**; **2** on the same day |
| Late arrival | the shop waits about `graceMin` minutes, then may mark a no-show and free the slot |
| Repeated no-shows | the shop may require confirmation or approval for that customer (shows as `REQUESTED`) |
| Reply deadline (request mode) | the shop has ~15 min to answer, only for shops that turned this on |
| Payment | none online. "Pay at the shop". Price shown is an estimate. |

A booking holds the staff member for `planned_duration_min` (longer than the menu time). Two customers can
never hold the same staff member at overlapping times; this is enforced by the database.

---

## 11. Push notifications

**Register the device** with the customer-app's existing endpoint (same one used for other push types):
`POST /api/notifications/register-token` (Bearer) with `{ "owner_id": "<user id>", "owner_type": "user", "token": "<FCM token>", "platform": "android" | "ios" }`.

Booking pushes use FCM `data` keys:

| Key | Example |
|---|---|
| `event_type` | see table |
| `booking_code` | `Ab3xY9kQ` |
| `booking_status` | `CONFIRMED` |
| `document_id` | booking id |
| `link` | `/b/Ab3xY9kQ` (open the booking screen for this code) |

| `event_type` | When | Suggested screen |
|---|---|---|
| `booking_confirmed` | the shop confirmed | booking details |
| `booking_declined` / `booking_cancelled` | the shop declined or cancelled (title/body include the reason and the next free times) | booking details + "Book again" |
| `booking_time_proposed` | the shop suggested a new time | accept/decline |
| `booking_moved`, `booking_late_allowed`, `booking_late_reschedule` | lateness decisions | booking details |
| `booking_running_behind` | the shop is running a little behind | booking details |

On receiving any `booking_*` push: refresh that booking by `booking_code` and refresh My bookings.

---

## 12. Known gaps

* **No "list my bookings" API.** The app must remember each booking `code` on the device
  (with shop name, service name, `shop_id`) and fetch status per code. A new device starts empty.
  A server-side list would need a new endpoint.
* **No waitlist API** yet: do not show a "Join the waitlist" link.
* **No SMS/WhatsApp promise**: the shop is told through the seller app; the customer through push and
  the status screen.
* Service names are single-language (`name`); there is no Hindi name field.
* Only Indian mobile numbers are accepted for booking.

---

## 13. Suggested implementation plan for the app

1. **Gating:** call `bookable` for shops on screen; show "Book appointment" only for returned shops. Add the
   button to the shop screen and to a service's product screen (category == service name).
2. **Booking screen** (single screen, numbered cards or steps): service → staff → day/time → details.
   Keep all selections in the screen's state so a sign-in interruption loses nothing.
3. **Availability:** load the day strip (7 parallel calls). Cancel in-flight requests when the service or staff
   changes. Clear the selected time when staff or day changes; when the service changes keep the day and
   drop the time only if it is no longer free.
4. **Taken times:** remember every start you showed for a day. If a refresh no longer lists one (and it is not in
   the past) render it disabled with a strikethrough and an accessibility label that says "taken".
5. **Submit:** validate name + mobile locally with the same rules as the server, sign in if needed, then `POST /create`
   with an `Idempotency-Key`. On `409` show alternatives and refresh.
6. **Confirmation:** show code, service, when, who, "Pay at the shop"; buttons for directions (shop lat/lng from the
   shop detail API) and add-to-calendar (create a calendar event with a reminder 2 h before).
7. **My bookings:** Upcoming/Past tabs from the local code list; refresh on foreground and on push; actions per
   [§6.6](#66-booking-status-and-customer-actions-by-code).
8. **Accessibility/UX:** all tap targets ≥ 44 dp, text at 200 % font scale must not clip, announce slot state
   (selected/taken) to screen readers.

---

## 14. Reference implementation and test checklist

**Web reference (read these to see the exact calls and edge cases):**

| What | File |
|---|---|
| API client (all endpoints, error mapping) | `customer-web-app/src/lib/booking.ts` |
| Slot grouping, lead time, taken/free, any-available de-dupe | `customer-web-app/src/lib/bookingRules.ts` |
| Load a week, submit, handle 409 | `customer-web-app/src/lib/bookingFlow.ts` |
| Name/phone rules (mirror of the server) | `customer-web-app/src/lib/bookingContact.ts` |
| My bookings rules (tabs, cancel cut-off) | `customer-web-app/src/lib/myBookings.ts` |
| Booking screen | `customer-web-app/src/app/shop/[slug]/book/BookPageClient.tsx` |
| My bookings screen | `customer-web-app/src/app/bookings/MyBookingsClient.tsx` |

**Server code:**

| What | File |
|---|---|
| Routes | `pkg/api/routes/booking.go` |
| Handlers, error → HTTP mapping | `pkg/api/handler/booking_public.go`, `booking_public_feedback.go`, `booking_contact.go` |
| Rules and slot engine | `pkg/usecase/booking.go`, `booking_rules.go`, `booking_lifecycle.go`, `booking_arrival.go` |
| Config keys and defaults | `pkg/service/booking/config_catalog.go` |

**Test checklist for the app:**

- [ ] Book at an auto-confirm shop → status `CONFIRMED`; at a request-mode shop → `REQUESTED`.
- [ ] "Any available" and a named staff member both book; the chosen person appears on the confirmation.
- [ ] Two phones book the same time: the second gets `409`, sees the alternatives, and the lost time shows as taken.
- [ ] Double tap on Request booking creates exactly one booking (same `Idempotency-Key`).
- [ ] Empty name, empty phone, 9-digit phone, phone starting with 5 are each rejected with the right message,
      both on the device and (by bypassing the check) from the server.
- [ ] Guest flow: details → sign-in → booking continues without re-entering anything.
- [ ] A time inside the lead time, and days beyond the window, are not offered.
- [ ] Shop with booking off / paused: no button, and a deep link shows "booking isn't available".
- [ ] Cancel before the cut-off works; after it the shop's phone number is shown instead.
- [ ] Reschedule to a free time works; to a taken one shows alternatives; after the limit it explains.
- [ ] Push arrives for confirm/decline/propose; tapping opens the booking; the status refreshes.
- [ ] App handles an **unknown** `status` string without crashing.
- [ ] Times are shown in the shop's time zone with the phone set to a different zone.
