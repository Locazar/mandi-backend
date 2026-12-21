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

## Shop and walk-in QR (kinds) — migration 000098
Every shop QR now maps a short code to the shop id. `qr_codes.kind` is `booking`, `shop` or `walkin`;
one live row per (shop, kind). Camera target: booking -> `/shop/<slug>/book`, shop -> the shop page (same link as
"Share my shop": admin WhatsApp link, else name-based), walkin -> `<shop page>/walk-in`.
- `GET /api/seller/shop/qr?kind=shop|booking|walkin` (seller auth, default `shop`): get-or-create, same response as `/api/seller/booking/qr` plus `kind`.
- `GET /api/booking/public/qr/:code` now resolves any kind and returns `kind` too. Old printed QRs (plain links or raw ids) keep working.
Deploy: apply 000098 (after 000097), deploy backend, then ship the apps.
