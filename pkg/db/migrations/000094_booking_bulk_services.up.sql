-- Bulk orders per service.
--
-- A seller switches bulk orders on for a service (a Services sub-category) in
-- the service's form, and picks which bulk order types they take (the types
-- in booking_request_types, plus their own). Customers can only send a bulk
-- order request for a service whose switch is on. No admin approval is
-- needed, so this does not depend on booking_shop_access.

CREATE TABLE IF NOT EXISTS booking_bulk_services (
    shop_id         VARCHAR(32) NOT NULL,
    sub_category_id VARCHAR(32) NOT NULL REFERENCES sub_categories (id) ON DELETE CASCADE,
    enabled         BOOLEAN     NOT NULL DEFAULT FALSE,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (shop_id, sub_category_id)
);
CREATE INDEX IF NOT EXISTS booking_bulk_services_enabled
    ON booking_bulk_services (shop_id)
    WHERE enabled;
