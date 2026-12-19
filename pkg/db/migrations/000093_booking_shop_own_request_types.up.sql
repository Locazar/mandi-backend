-- Sellers' own booking options.
--
-- A seller can add their own booking options to any of their services
-- ("Wedding clothes", "Hotel linen" for a laundry), next to the types the
-- admin manages. They live in booking_request_types with shop_id set; rows
-- with shop_id NULL are the admin's types, unchanged. A shop's own option is
-- only ever offered by that shop.
--
-- The name rule becomes two partial unique indexes: admin types stay unique
-- per service; a shop's own options are unique per shop and service.

ALTER TABLE booking_request_types ADD COLUMN IF NOT EXISTS shop_id VARCHAR(32);

DROP INDEX IF EXISTS booking_request_types_sub_name;
CREATE UNIQUE INDEX IF NOT EXISTS booking_request_types_sub_name
    ON booking_request_types (sub_category_id, LOWER(name))
    WHERE shop_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS booking_request_types_shop_sub_name
    ON booking_request_types (shop_id, sub_category_id, LOWER(name))
    WHERE shop_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS booking_request_types_shop
    ON booking_request_types (shop_id)
    WHERE shop_id IS NOT NULL;
