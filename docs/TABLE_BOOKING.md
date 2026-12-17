# Restaurant table booking

Guests (covers) reserve a fixed time slot at a restaurant. Separate from the
appointment engine: a table slot has a seat capacity, an appointment has one
staff member's time. Everything is additive (new tables, new routes) and off
for every shop until the admin enables it.

## Decisions

| Decision | Why |
| --- | --- |
| Own tables and package (`pkg/service/tablebooking`), routes under `/table-booking` | Cannot touch or collide with the live appointment system (`/booking`). |
| Capacity taken with one conditional `UPDATE ... WHERE capacity - booked - held >= party`, in the same transaction as the booking, event and outbox row | Zero double bookings; no read-then-write. |
| Idempotency: advisory lock per key + unique index; a repeat returns the original booking (200), another customer reusing a key gets 409 | 5 parallel same-key requests make exactly 1 booking. |
| Restaurant = existing shop; admin switch in `table_booking_shop_access` | Reuses shops, auth and shop resolution. No new seller/staff role system yet. |
| Slot times stored restaurant-local (`DATE` + `TIME`), zone per restaurant (default `Asia/Kolkata`), converted in SQL | Local wall-clock slots survive DST/zone rules. |
| Slots are spaced `slot_minutes + buffer_minutes` apart | Buffer is turnover time between sittings. |
| Template edit rebuilds only future slots with no bookings | A template edit can never strand a guest. Overrides on rebuilt empty slots are reset. |
| Jobs run from the existing in-process ticker (single replica) | Each step re-checks state in its own transaction, so a double run changes nothing. |
| No-show flag is computed (3 in 90 days, by phone), not stored | No counter to drift. |
| Customer phone masked to the last 4 digits in seller views once 24 h past the slot | Spec privacy rule. |
| Errors: `{"error":{"code","message","details"}}`; success: `{"data":...}` | One format for the whole module. |

## Rules implemented

States: `PENDING_SELLER`(manual) → `CONFIRMED` → `ARRIVED` → `SEATED` → `COMPLETED`; exits
`CANCELLED_BY_CUSTOMER`, `CANCELLED_BY_SELLER`, `DECLINED`, `EXPIRED`, `NO_SHOW`. `HELD` is reserved (V2).
Every exit before `SEATED` returns the seats (never below 0). Every transition writes a
`table_booking_events` row and a `table_outbox_events` row. Disallowed moves → `INVALID_TRANSITION`.

* Party 1–20; bookable from 30 min ahead to 30 days ahead.
* Manual mode: unanswered after 10 min → `EXPIRED`, seats returned.
* Auto `NO_SHOW` at slot + grace (default 15 min, allowed 5–20) unless `ARRIVED`/`SEATED`; the covers return at once so the next guest never waits more than 20 min for a no-show's table.
* Seller can mark no-show only after the slot time.
* Customer cancel is free up to 1 h before; later is recorded `late_cancel` and still frees seats.
* Seller who cancels more than 2 confirmed bookings in 30 days gets `cancellation_penalty: true`.
* Overrides: pause/resume slot, block/unblock date, set capacity (refused below booked) — all audited.
* Daily job generates 30 days of slots (idempotent, never touches `booked`); nightly reconcile reports drift.

## API (base `/api`)

Customer: `GET /table-booking/shops/:shop_id/config | dates?party | availability?date&party`;
signed in: `POST /table-booking/bookings` (`Idempotency-Key` header or `idempotency_key`; body
`shop_id, slot_id, party_size, name, phone, special_request, occasion`), `GET /table-booking/me/bookings?status=upcoming|past`,
`PATCH /table-booking/bookings/:id` (`slot_id`, `party_size`), `POST /table-booking/bookings/:id/cancel`.
`SLOT_FULL` (409) carries `details.alternatives` (3 nearest open slots).

Seller (`/seller/table-booking`): `access`, `settings` (GET/PUT), `templates` (GET/PUT), `slots?date`,
`bookings?date`, `bookings/:id/:action` (`accept decline arrived seated completed no_show cancel`),
`walk-ins`, `overrides`, `reports?from&to`.

Admin (`/admin/table-booking`, needs `canManageSettings`): `GET shops`, `PUT shops/:shop_id/access {allowed}`.

## Deploy order

1. Apply migrations `000075_table_booking` (new tables) `000076_table_booking_notifications` (one new column on `table_bookings`, one new table) and `000077_table_booking_reviews` (new table), `000078_table_booking_walkin_reserve` (one new column, default 0 = off) `000079_table_booking_bill` (one new column), `000080_booking_service_photos` (new table, appointments) and `000081_table_slot_meal` (one new column; relabels existing windows and slots by the hour they start) and `000082_shop_features` (feature entitlements; shops that already have table booking or appointments keep every feature).
2. Deploy backend. Nothing is visible until a shop is enabled.
3. Enable a shop in the admin portal (Configuration → Table Booking), or `PUT /api/admin/table-booking/shops/<shop_id>/access {"allowed":true}`.
4. Release the seller app and customer web app.

## Tests

`go test -tags integration ./pkg/service/tablebooking ./pkg/api/handler` with `DATABASE_URL` pointing at a
throwaway Postgres: 50 parallel requests on capacity 10 / party 2 → exactly 5 succeed, 45 `SLOT_FULL`,
`booked = 10`; 5 parallel same-key requests → 1 booking; every allowed/disallowed transition; seats returned
on every exit; expiry, no-show, grace, late-cancel, modify (new before old), overrides, generation
idempotency, reconcile drift, masking, no-show flag, HTTP flow and error format.

## Notifications (push)

`notify.go` sends the push as soon as a booking changes (the way appointments do) and drains `table_outbox_events` each minute through the existing FCM path (`SendPushNotification`). The seller push carries the same data as an appointment push (`event_type` starting `booking_`, `android_channel_id=booking_channel_v2`, `sound=booking_alert`, `route`), so the seller app plays the booking alert and counts it on the Appointments badge. The once-a-minute sweep is the safety net:
new request / new booking / change / cancel → restaurant; confirmed / declined / expired / cancelled by the
restaurant → customer. Walk-ins and phone bookings notify nobody. A failed send is retried on the next tick, up
to 5 attempts, then dropped (at-least-once). A customer gets one reminder when a booking made at least 3 hours
ahead is within 2 hours; each restaurant gets one "Today's tables" summary from 9:00 local time. Reminders and
summaries are claimed with a conditional write, so a restart or second replica never repeats them.
WhatsApp/SMS are not wired: the WhatsApp service stays standalone and is not called from here.

Seller pushes carry `route=/table-bookings?date=<booking day>`; the seller app opens the Today screen on that day.

## Sellable features (subscription)

`pkg/service/shopfeatures`: `table_booking`, `table_billing`, `table_reviews`, `table_walkin_reserve`, `service_photos`. A feature is on for a shop when the admin set it for that shop (`shop_feature_overrides`, on or off), otherwise when the shop's active subscription plan includes it (`plan_feature_entitlements`). Plans include nothing until the admin attaches features, so nothing changes by itself; the migration switches on every feature for shops that already had table booking or appointments. The server enforces each one (403 `FEATURE_DISABLED`); `GET /seller/table-booking/features` tells the seller app what to show. Admin: Configuration → Shop Features (`/api/admin/shop-features/*`): per-shop On / Off / Follow plan, and per-plan feature lists. The older Table Booking switch still works and now sets the same overrides. Switching a feature off hides it at once; data is kept and returns when it is switched back on (a saved walk-in reserve simply stops applying while the feature is off).

## Meals

Each time window the seller saves is for one meal (breakfast, lunch, snacks or dinner); every slot it creates carries that meal, and `Slot.meal` / `Booking.meal` return it. In the seller app each meal has a switch and a start and end time (Setup → Meal hours), and a day's availability is one row per meal (pause it, or set its seats, for that day: overrides `pause_meal`, `resume_meal`, `set_meal_capacity`). The customer page shows Meal tabs and only the chosen meal's times; "nearest times" prefer the same meal. When windows change: unbooked future slots are rebuilt, slots that hold bookings but fall outside the new hours stop taking new guests (the bookings stay; `PUT /seller/table-booking/templates` returns `bookings_outside_windows`), and a window that comes back reopens them.

## Walk-ins, no-shows and waiting

* A confirmed guest who has not arrived keeps the table for the restaurant's grace period (10, 15 or 20 min, default 15; never more than 20). The minute sweep then marks the booking `NO_SHOW` and returns the covers at once, so the next guest never waits longer than that for a table nobody is coming to.
* "Keep seats for walk-ins" (`walk_in_reserve_pct`, 0–50, default 0 = off) holds that share of every slot back from online booking. Online guests, `SLOT_FULL` alternatives and the open-days list all see the reduced number; walk-ins and the restaurant itself use the full capacity.
* Walk-ins take the nearest slot with room; `scenario_integration_test.go` replays a day (100 online guests booking in parallel, 23 no-shows, 40 walk-ins, minute-by-minute clock) and checks: nobody is turned away while the day has room, no slot is over-booked, every no-show is released within 15 minutes of its slot, no walk-in waits more than 20 minutes, and the books balance.

## Bills

The seller can enter what a visit was billed (`POST /seller/table-booking/bookings/:id/bill {"amount": 1250.5}`, rupees; stored in paise, up to ₹10,00,000) while the guests are seated or after the visit is completed, and correct it later. The Today response carries `billed_minor` for the day.

## Reviews

A guest reviews a COMPLETED booking once, within 30 days (`POST /table-booking/bookings/:id/review`, rating 1–5,
comment ≤ 1000 chars). Public `GET /table-booking/shops/:shop_id/reviews` returns the average, count, per-star
breakdown and reviews (names shortened to "Asha K."). The restaurant lists its reviews and sets or edits one reply
(≤ 500 chars): `GET /seller/table-booking/reviews`, `POST /seller/table-booking/reviews/:id/reply`.
`GET /table-booking/me/bookings` marks `reviewed` so the web shows "Rate your visit" only once.
No moderation or report flow yet.

## Not built yet (from the original brief)

WhatsApp/SMS channels and the reply webhook, review moderation, staff invites/roles, media upload, restaurant search filters
(cuisine, veg, cost), account deletion (DPDP), rate limits, load-test script, seeded demo data.

## Auto booking and one table a day

* `booking_mode = auto` (migration 000084): every online booking is `CONFIRMED` at once, there is no seat limit (`take` skips the capacity check; availability, open dates and the full-day view never mark a time full), and nothing is left to accept or decline. A closed or paused time is still refused. Walk-ins keep the normal seat limit. `instant` and `manual` behave as before.
* One table a day: a guest (online booking) cannot hold two live bookings (`HELD`, `PENDING_SELLER`, `CONFIRMED`, `ARRIVED`, `SEATED`) at the same restaurant on the same date. The second attempt gets `409 ALREADY_BOOKED_TODAY` with `details.existing = {id, code, date, time}`; cancelling the first allows the next. Checked inside the booking transaction under an advisory lock (`tbday:`), after the idempotency replay, so a retry of the first booking is still a clean replay. Other guests, other days and seller walk-ins are unaffected.
