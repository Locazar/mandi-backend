DROP TABLE IF EXISTS booking_blocked_customers;
DROP TABLE IF EXISTS booking_provider_prices;
ALTER TABLE bookings DROP CONSTRAINT IF EXISTS bookings_no_overlap_equipment;
DROP INDEX IF EXISTS idx_bookings_equipment;
DROP INDEX IF EXISTS uidx_bookings_idempotency;
ALTER TABLE bookings
    DROP COLUMN IF EXISTS late_minutes,
    DROP COLUMN IF EXISTS at_risk,
    DROP COLUMN IF EXISTS confirmed_by_customer,
    DROP COLUMN IF EXISTS expires_at,
    DROP COLUMN IF EXISTS equipment_id,
    DROP COLUMN IF EXISTS idempotency_key,
    DROP COLUMN IF EXISTS version;
-- Rows already in a new status would violate the old check; map them first.
UPDATE bookings SET status = 'AUTO_RELEASED' WHERE status IN ('EXPIRED');
UPDATE bookings SET status = 'CANCELLED_BY_CUSTOMER' WHERE status = 'CANCELLED_LATE';
UPDATE bookings SET status = 'CONFIRMED' WHERE status = 'WAITING';
UPDATE bookings SET status = 'COMPLETED' WHERE status = 'INCOMPLETE';
ALTER TABLE bookings DROP CONSTRAINT IF EXISTS bookings_status_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_status_check
    CHECK (status IN ('REQUESTED','CONFIRMED','CHECKED_IN','IN_SERVICE','COMPLETED',
                      'CANCELLED_BY_CUSTOMER','CANCELLED_BY_SELLER','NO_SHOW',
                      'AUTO_RELEASED','DECLINED'));
