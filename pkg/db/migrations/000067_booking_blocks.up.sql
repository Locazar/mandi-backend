-- Time the seller has blocked off (supplier visit, lunch, a private errand).
-- No new bookings can be made inside a block. resource_id NULL = the whole
-- shop; set = one provider only. Additive: touches no existing table.

CREATE TABLE IF NOT EXISTS booking_blocks (
    id          VARCHAR(32) PRIMARY KEY,
    shop_id     VARCHAR(32) NOT NULL,
    resource_id VARCHAR(32),
    start_at    TIMESTAMPTZ NOT NULL,
    end_at      TIMESTAMPTZ NOT NULL,
    reason      VARCHAR(200) NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT booking_blocks_range CHECK (end_at > start_at)
);
CREATE INDEX IF NOT EXISTS idx_booking_blocks_shop_time
    ON booking_blocks (shop_id, start_at, end_at);
