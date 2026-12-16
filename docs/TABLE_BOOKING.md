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
* Auto `NO_SHOW` at slot + max(30 min, grace + 15 min) unless `ARRIVED`/`SEATED`.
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

1. Apply migrations `000075_table_booking` (new tables) `000076_table_booking_notifications` (one new column on `table_bookings`, one new table) and `000077_table_booking_reviews` (new table).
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

`notify.go` drains `table_outbox_events` each minute through the existing FCM path (`SendPushNotification`):
new request / new booking / change / cancel → restaurant; confirmed / declined / expired / cancelled by the
restaurant → customer. Walk-ins and phone bookings notify nobody. A failed send is retried on the next tick, up
to 5 attempts, then dropped (at-least-once). A customer gets one reminder when a booking made at least 3 hours
ahead is within 2 hours; each restaurant gets one "Today's tables" summary from 9:00 local time. Reminders and
summaries are claimed with a conditional write, so a restart or second replica never repeats them.
WhatsApp/SMS are not wired: the WhatsApp service stays standalone and is not called from here.

Seller pushes carry `route=/table-bookings?date=<booking day>`; the seller app opens the Today screen on that day.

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
