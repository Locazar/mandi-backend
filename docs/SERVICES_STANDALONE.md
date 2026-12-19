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
- Migration `000088_service_attributes` is needed (see Attributes).

## Attributes (details per service)
- The questions are the attributes already used for products (`sub_type_attributes` / `sub_type_attribute_options`), read per sub-category. Types: dropdown, number, text. The admin can edit them in the existing Catalog attribute screens.
- Migration `000088_service_attributes` adds `booking_services.attributes` (an ordered list of `{name, value}`, default `[]`) and seeds 186 attributes for 41 Services sub-categories, from `scripts/gen_service_attributes_migration.py`. **Spa & Massage gets none.** Anything that already exists (Repair's Inspection Fee, Fee per day, Fee per hour, Booking Fee) is kept and never duplicated. All seeded attributes are optional.
- Seeded rows have ids starting `sta_svcattr_` / `stao_svcopt_`, so the down migration removes exactly those. Sub-categories are matched by name inside the Services department; a name that is not found is skipped.
- Migration `000095_service_attributes_remaining` (from `scripts/gen_service_attributes_migration_95.py`) fills the Services sub-categories that still had no questions: Tour & Travel, Solar & Battries, Eye (Testing Labs, Spectacles), Services & SIMs, Home Decor, and the categories 000091 added (Photography, Halwai, Catering, Painting, Tailor, Clinic & Healthcare). 47 sub-categories, up to 324 optional questions, written for tier 1 and tier 2 city service shops. A sub-category that already has any question is skipped. Not touched: Delivery, Spa & Massage, Restaurant / Restaurant, Sun Glasses, Women Sunglasses. Ids start `sta_svcat3_` / `stao_svcop3_`.
- The seller's add form asks the type's questions; answers are checked on the server (option must be listed, number must be a number, text at most 200 characters, required ones present) before anything is written. Unknown names are ignored.
- **Existing services get the same questions.** The Services tab's own add, open and edit forms ask them too, matched by sub-category, with the saved answers filled in. `GET /api/seller/service-attributes` returns every type's questions with this shop's answers; `PUT /api/seller/service-attributes/:sub_category_id` saves them (checked the same way, empty clears, 404 if the shop does not have that service yet). These two are **not** part of the paid add-without-product feature: the questions are the product attributes every seller already sees.
- The customer shop page shows up to 4 details on each service card, then "+N more". Customer API: `GET /api/booking/shops/:id/services` now includes `attributes`.
- Because these live in the product attribute tables, a product added under a Services sub-category through Add Products is asked the same questions.

## Rules
- Adding twice is harmless (both steps are idempotent), so a retry after a dropped connection is safe.
- A plan that lapses keeps its existing services bookable; the seller just cannot add new ones.
- Adding does not check the Services list again at the app; the server re-reads the chosen type from the database, so a type the admin has just switched off cannot be added even if the app still shows it.
- Not built (decided for a later release): editing a service's details after it is added, services in search or the home feed, a per-plan service limit, an Enquire button.

## Cache
No Redis; the same in-process style as the rest of the backend.
- Service types list: 5 minutes (`servicetypes.CatalogTTL`). It follows the catalog, so a new sub-category under Services can take up to 5 minutes to appear in sellers' lists.
- A shop's public service list (`GET /api/booking/shops/:id/services`): 30 seconds per shop, cleared on a seller save or photo change. Only lists with at least one service are kept, so made-up shop ids cannot fill the cache.
- With more than one API server, the others catch up when the time limit ends.
- Not cached: slot availability, the seller's own lists, and the feature check beyond its existing 30 seconds.

## Deploy
1. Run migration `000088_service_attributes` (adds one column, seeds attributes; safe to run twice).
2. Deploy the backend.
3. Deploy the seller app and the customer web app.
4. In the admin portal add sub-categories under Services if the department is empty, then tick the feature on a plan (or one shop) and check it from the seller app.
Rollback: deploy the previous images. The migration's down file removes the seeded attributes and the column (values sellers entered go with it).
