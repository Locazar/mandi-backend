# Services without products

A seller can add a bookable service (haircut, facial) from a list the admin keeps, without registering a product first. It is a paid feature: `services_standalone`.

## Flow
1. **Admin portal → Service Types**: mark sub-categories as services (`sub_categories.kind = 'service'`). Everything defaults to `product`, so nothing changes until the admin marks one.
2. **Admin portal → Shop Features**: switch "Add services without products" on per shop, or per subscription plan (By plan tab).
3. **Seller app → Appointments → Services**: a card under the list.
   - Plan includes the feature: "Add more services" opens the list, then duration, price and place.
   - Plan does not: a locked card with "See plans" (opens Subscription).
   - Older server, no connection, or nothing left to add: the card is not drawn and the tab is unchanged.
4. `POST /api/seller/service-types/:sub_category_id` links the shop to the type (`shop_departments`, same row the app writes for a registered sub-category) and calls the existing `EnableService`. The result is an ordinary booking service, so slots, bookings, photos and the customer page all work as before.
5. **Customer web**: the shop page's Services section already lists every active booking service, whether or not a product exists, so no web change was needed.

## API
- Seller: `GET /api/seller/service-types` (`feature_enabled` + list with `added`/`enabled`), `POST /api/seller/service-types/:sub_category_id` (`name`, `menu_duration_min`, `price_minor`, `location`, `active`).
- Admin (`canManageCatalog`): `GET /api/admin/service-types?q=&kind=&limit=`, `PUT /api/admin/service-types/:sub_category_id` `{kind}`.
- Both seller calls need the feature; `POST` also needs appointment booking enabled for the shop.

## Rules
- Adding twice is harmless (both steps are idempotent), so a retry after a dropped connection is safe.
- A plan that lapses keeps its existing services bookable; the seller just cannot add new ones.
- A sub-category that stops being a service only leaves the seller's list; shops that added it keep it.
- Not built (decided for a later release): admin-defined attributes per service, services in search or the home feed, a per-plan service limit, an Enquire button.

## Cache
No Redis; the same in-process style as the rest of the backend.
- Service types list: 5 minutes (`servicetypes.CatalogTTL`), cleared on an admin save.
- A shop's public service list (`GET /api/booking/shops/:id/services`): 30 seconds per shop, cleared on a seller save or photo change. Only lists with at least one service are kept, so made-up shop ids cannot fill the cache.
- With more than one API server, the others catch up when the time limit ends.
- Not cached: slot availability, the seller's own lists, and the feature check beyond its existing 30 seconds.

## Deploy
1. Run migration `000087_service_kind` (adds `sub_categories.kind`, default `product`; safe to run twice).
2. Deploy the backend.
3. Deploy the admin portal, then the seller app.
4. In the admin portal mark a few sub-categories as services, then tick the feature on a plan (or one shop) and check it from the seller app.
Rollback: deploy the previous images. The column is harmless if unused; `000087_service_kind.down.sql` removes it.
