# Product bulk orders — migration 000099

Services keep their per-service bulk switch (`booking_bulk_services`). Ordinary products get one switch each:
`product_bulk_orders (product_item_id PK, shop_id, enabled)`. Additive; nothing existing changes.

| Method / path | Auth | Purpose |
|---|---|---|
| `GET /api/seller/product-bulk/:product_item_id` | seller | `{"data":{"enabled":bool}}`; 404 if the product is not the seller's shop's |
| `PUT /api/seller/product-bulk/:product_item_id` | seller | body `{"enabled":bool}` |
| `GET /api/product-bulk?ids=a,b,c` | none | `{"data":{"product_item_ids":[...]}}` — which of the ids take bulk orders (max 100) |

Also: `POST /api/admin/items` (add product item) now returns `{"data":{"id":"<new item id>"}}` instead of `null`,
so the seller app can save the switch right after an add.

Deploy: apply 000099, deploy backend, then the app. Customer apps do not show this yet.
