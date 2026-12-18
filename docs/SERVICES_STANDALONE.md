# Services without products

A seller can add a bookable service (haircut, facial) from a list, without registering a product first. It is a paid feature: `services_standalone`.

## What a "service type" is
A sub-category of the department named **Services** (case and spaces ignored). This is the same department the seller app already treats as the home of bookable services, so there is one list, not two. The admin manages it in the normal Catalog: add a sub-category under Services and it becomes available.

## Flow
1. **Admin portal → Catalog**: add sub-categories under the Services department (Haircut, Facial, ...).
2. **Admin portal → Shop Features**: switch "Add services without products" on per shop, or per subscription plan (By plan tab).
3. **Seller app → Appointments → Services**: a card under the list.
   - Plan includes the feature: "Add more services" opens the list, then duration, price and place.
   - Plan does not: a locked card with "See plans" (opens Subscription).
   - Older server, no connection, or nothing left to add: the card is not drawn and the tab is unchanged.
4. `POST /api/seller/service-types/:sub_category_id` links the shop to the type (`shop_departments`, the same row the app writes for a registered sub-category) and calls the existing `EnableService`. The result is an ordinary booking service, so slots, bookings, photos and the customer page all work as before.
5. **Customer web**: the shop page's Services section already lists every active booking service, product or not, so no web change was needed.

A seller can still add a product under Services in the Add Products screen (now split into Products and Services tabs); that is the older route and still works.

## API
- `GET /api/seller/service-types`: `feature_enabled` plus the list, each with `added` / `enabled`.
- `POST /api/seller/service-types/:sub_category_id`: `name`, `menu_duration_min` (5-1440), `price_minor`, `location`, `active`.
- Both need the feature; `POST` also needs appointment booking enabled for the shop.
- No database migration is needed.

## Rules
- Adding twice is harmless (both steps are idempotent), so a retry after a dropped connection is safe.
- A plan that lapses keeps its existing services bookable; the seller just cannot add new ones.
- Adding does not check the Services list again at the app; the server re-reads the chosen type from the database, so a type the admin has just switched off cannot be added even if the app still shows it.
- Not built (decided for a later release): admin-defined attributes per service, services in search or the home feed, a per-plan service limit, an Enquire button.

## Cache
No Redis; the same in-process style as the rest of the backend.
- Service types list: 5 minutes (`servicetypes.CatalogTTL`). It follows the catalog, so a new sub-category under Services can take up to 5 minutes to appear in sellers' lists.
- A shop's public service list (`GET /api/booking/shops/:id/services`): 30 seconds per shop, cleared on a seller save or photo change. Only lists with at least one service are kept, so made-up shop ids cannot fill the cache.
- With more than one API server, the others catch up when the time limit ends.
- Not cached: slot availability, the seller's own lists, and the feature check beyond its existing 30 seconds.

## Deploy
1. Deploy the backend (no migration).
2. Deploy the seller app.
3. In the admin portal add sub-categories under Services if the department is empty, then tick the feature on a plan (or one shop) and check it from the seller app.
Rollback: deploy the previous images. Nothing is stored that needs cleaning up.
