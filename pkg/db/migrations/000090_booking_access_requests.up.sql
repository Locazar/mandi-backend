-- A seller asking Locazar to switch on booking management for their shop.
-- The admin approves (which turns booking_shop_access on) or declines it from
-- the admin portal. Only one request per shop can be pending at a time.
CREATE TABLE IF NOT EXISTS booking_access_requests (
    id          BIGSERIAL    PRIMARY KEY,
    shop_id     VARCHAR(32)  NOT NULL,
    note        TEXT         NOT NULL DEFAULT '',
    status      VARCHAR(16)  NOT NULL DEFAULT 'pending'
                CHECK (status IN ('pending', 'approved', 'declined')),
    admin_note  TEXT         NOT NULL DEFAULT '',
    decided_by  VARCHAR(64)  NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    decided_at  TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_booking_access_requests_one_pending
    ON booking_access_requests (shop_id) WHERE status = 'pending';

CREATE INDEX IF NOT EXISTS idx_booking_access_requests_status_created
    ON booking_access_requests (status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_booking_access_requests_shop_created
    ON booking_access_requests (shop_id, created_at DESC);
