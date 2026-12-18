# Walk-in QR

A shop (restaurant, salon, beauty parlour, anything) shows a QR code. A customer scans it, leaves their details on a short page, and appears on the seller's walk-in list.

## Flow
1. Seller app → Home → **Walk-ins** → QR icon → **Walk-in QR** (share/print). The code encodes `https://locazar.in/shop/<shopId>/walk-in`.
2. The customer page (`customer-web-app/src/app/shop/[slug]/walk-in`) shows the shop name and photos on top, then the form. Only the **phone number** is required; name, occasion and request are optional.
   - Restaurant (table booking on, or a "Restaurant" service): only the Restaurant service's photos.
   - Salon / parlour / other bookable shop: its services' photos (else the services' own pictures).
3. `POST /api/walk-in-checkins/shops/:shop_id` (public) stores a row in `walkin_checkins`.
4. Seller app **Walk-in list** (`GET /api/seller/walk-in-checkins?status=waiting|done`, `POST /api/seller/walk-in-checkins/:id/{attend|dismiss|reopen}`) refreshes every 20 s; the seller can call, WhatsApp, mark attended or dismiss.

## Rules
- Same phone scanning again within 12 h updates the waiting entry instead of adding a second.
- At most 300 new check-ins per shop per hour (guards the public endpoint).
- Additive: own table (`000085_walkin_checkins`), own routes, no change to appointment or table-booking engines.
- Run migration `000085` **before** releasing the seller app / web page.

## Staff board (feature `walkin_staff`)
Restaurant staff without the seller app open a private link: `https://locazar.in/staff/<token>`.
- The manager makes it in the seller app (Table setup → Staff access): how long it works (1 h to 90 days) and an optional 4-6 digit PIN. Making a new one replaces the old; "Switch off" revokes it.
- Staff see waiting walk-ins and today's bookings, **Seat now** a walk-in (takes a seat from today's capacity through the normal table-booking walk-in path) and mark bookings Arrived / Seated / Done. Dismiss, no-show, cancel and billing stay with the manager.
- Admin portal: turn on per shop or per subscription plan under Shop Features → "Staff board". Off by default.
- PIN goes in `Authorization: Pin <pin>` (the server's CORS list allows Authorization, not custom headers). 5 wrong PINs lock the link for 10 minutes.
- Migration `000086` must run before release (after `000085`).

## Load notes (10,000 check-ins a day)
- Measured locally with a 10-connection pool: 10,000 check-ins in about 1.8 s with 0 failures while lists refreshed. Lists read in under 1 ms.
- Public form: per-network limit of 60 per 10 min per shop (a dining room shares one Wi-Fi address), shop cap of 1,000 an hour.
- Staff board: each restaurant's board is cached for 4 s, so many staff phones cost one read.
- "Waiting" only counts guests from the last 12 hours; old rows are purged daily (check-ins and activity after 90 days, dead links after 30).
- Seller app and staff page stop refreshing while in the background.
