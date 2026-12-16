-- 000068_booking_rules_phase1.up.sql
-- Booking rules (seller-app/docs "Locazar booking scenarios and rules.md"), phase 1.
-- Additive only: new columns are nullable or have defaults, so existing rows and
-- running app versions keep working unchanged.

-- 1. Status set: add EXPIRED, WAITING, INCOMPLETE, CANCELLED_LATE.
ALTER TABLE bookings DROP CONSTRAINT IF EXISTS bookings_status_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_status_check
    CHECK (status IN ('REQUESTED','CONFIRMED','CHECKED_IN','IN_SERVICE','COMPLETED',
                      'CANCELLED_BY_CUSTOMER','CANCELLED_BY_SELLER','NO_SHOW',
                      'AUTO_RELEASED','DECLINED',
                      'EXPIRED','WAITING','INCOMPLETE','CANCELLED_LATE'));

-- 2. New booking columns.
ALTER TABLE bookings
    ADD COLUMN IF NOT EXISTS version               INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS idempotency_key       VARCHAR(80),
    ADD COLUMN IF NOT EXISTS equipment_id          VARCHAR(32),
    ADD COLUMN IF NOT EXISTS expires_at            TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS confirmed_by_customer BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS at_risk               BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS late_minutes          INT NOT NULL DEFAULT 0;

-- One booking per (shop, idempotency key): a retried request returns the
-- original instead of creating a second booking.
CREATE UNIQUE INDEX IF NOT EXISTS uidx_bookings_idempotency
    ON bookings (shop_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;

-- 3. Shared equipment (a chair, a machine) cannot be sold twice at one time.
ALTER TABLE bookings ADD CONSTRAINT bookings_no_overlap_equipment
    EXCLUDE USING gist (
        equipment_id WITH =,
        tstzrange(start_at, end_at) WITH &&
    ) WHERE (
        equipment_id IS NOT NULL AND start_at IS NOT NULL AND end_at IS NOT NULL
        AND status IN ('REQUESTED','CONFIRMED','CHECKED_IN','IN_SERVICE')
    );

CREATE INDEX IF NOT EXISTS idx_bookings_equipment ON bookings (equipment_id) WHERE equipment_id IS NOT NULL;

-- 4. Per-provider price and duration for a service (e.g. senior 600, junior 400).
CREATE TABLE IF NOT EXISTS booking_provider_prices (
    resource_id        VARCHAR(32) NOT NULL REFERENCES booking_resources (id) ON DELETE CASCADE,
    service_id         VARCHAR(32) NOT NULL REFERENCES booking_services (id) ON DELETE CASCADE,
    price_amount_minor BIGINT NOT NULL CHECK (price_amount_minor >= 0),
    duration_min       INT,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (resource_id, service_id)
);

-- 5. A shop's own list of customers it refuses to take bookings from.
--    Keyed on the phone number so it also covers guests; customer_id is kept
--    when known.
CREATE TABLE IF NOT EXISTS booking_blocked_customers (
    id          VARCHAR(32) PRIMARY KEY,
    shop_id     VARCHAR(32) NOT NULL REFERENCES shop_details (id) ON DELETE CASCADE,
    customer_id VARCHAR(32),
    phone       VARCHAR(20),
    reason      VARCHAR(200),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (customer_id IS NOT NULL OR phone IS NOT NULL)
);
CREATE INDEX IF NOT EXISTS idx_booking_blocked_shop_phone    ON booking_blocked_customers (shop_id, phone);
CREATE INDEX IF NOT EXISTS idx_booking_blocked_shop_customer ON booking_blocked_customers (shop_id, customer_id);
