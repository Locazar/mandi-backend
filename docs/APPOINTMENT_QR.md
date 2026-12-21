# Appointment QR

A shop's "Book appointment" QR encodes the branded short link `https://locazar.com/r/<code>`
(base overridable with `QR_REDIRECT_BASE_URL`). It reuses the dynamic QR system (`qr_codes`).

- Phone camera: `GET /r/:code` is unchanged and 302s to the shop's web booking page (`https://locazar.in/shop/<slug|id>/book`).
- Customer-app scanner: reads the code from the scanned link and resolves it to the shop.

## Endpoints
| Method / path | Auth | Purpose |
|---|---|---|
| `GET /api/seller/booking/qr` | seller (AuthenticateAdmin) | Get-or-create the shop's QR. `{"data":{"code","short_url","shop_id","shop_name"}}` |
| `GET /api/booking/public/qr/:code` | none | Resolve code -> `{"data":{"shop_id","shop_name","slug"?}}`; 404 for unknown / inactive / expired / deleted / non-appointment codes |

Get-or-create is race-safe (unique partial index + `ON CONFLICT DO NOTHING`; concurrent calls return the same code).
The stored target URL is refreshed on each seller call if the shop's address changed.
Disabling or expiring the row in admin QR CRUD makes both the redirect and the lookup fail.

## Migration
`000097_qr_codes_shop_id` (pkg/db/migrations): nullable `qr_codes.shop_id` + unique partial index
`uidx_qr_codes_shop_id (shop_id) WHERE shop_id IS NOT NULL AND deleted_at IS NULL`. Idempotent, additive.

## Deploy order
1. Apply migration 000097 (runs at startup via golang-migrate) — new code reads/writes `shop_id`, so the column must exist first.
2. Deploy the backend.
3. Ship seller/customer app changes.

## Tests
`go test ./pkg/api/routes/` (gin registration); `go test ./pkg/service/bookingqr/`;
DB-backed: `BOOKINGQR_TEST_DSN="host=... dbname=<empty throwaway db>" go test -tags integration ./pkg/service/bookingqr/`.
