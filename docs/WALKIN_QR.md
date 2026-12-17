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
