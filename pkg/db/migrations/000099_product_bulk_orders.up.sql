-- Bulk orders per product. A seller switches bulk orders on for a product in
-- the product's add / edit form. (Services keep their own per-service switch in
-- booking_bulk_services.) Additive: a new table, nothing existing is touched.
CREATE TABLE IF NOT EXISTS product_bulk_orders (
    product_item_id VARCHAR(32) PRIMARY KEY,
    shop_id         VARCHAR(32) NOT NULL,
    enabled         BOOLEAN     NOT NULL DEFAULT FALSE,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS product_bulk_orders_shop_enabled
    ON product_bulk_orders (shop_id) WHERE enabled;
