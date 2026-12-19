-- Removes sellers' own booking options. Booking requests already sent for
-- one keep their snapshot of the name (request_type_id becomes NULL).
DELETE FROM booking_request_types WHERE shop_id IS NOT NULL;

DROP INDEX IF EXISTS booking_request_types_shop;
DROP INDEX IF EXISTS booking_request_types_shop_sub_name;
DROP INDEX IF EXISTS booking_request_types_sub_name;
CREATE UNIQUE INDEX IF NOT EXISTS booking_request_types_sub_name
    ON booking_request_types (sub_category_id, LOWER(name));

ALTER TABLE booking_request_types DROP COLUMN IF EXISTS shop_id;
