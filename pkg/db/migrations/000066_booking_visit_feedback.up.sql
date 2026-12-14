-- Visit summary (seller's private record after a service is done) and
-- customer feedback. Both are additive, one row per booking, and never touch
-- existing tables beyond a foreign key to bookings.

CREATE TABLE IF NOT EXISTS booking_visits (
    booking_id        VARCHAR(32) PRIMARY KEY REFERENCES bookings (id) ON DELETE CASCADE,
    shop_id           VARCHAR(32) NOT NULL,
    lines             JSONB NOT NULL DEFAULT '[]',
    discount_minor    BIGINT NOT NULL DEFAULT 0 CHECK (discount_minor >= 0),
    total_minor       BIGINT NOT NULL DEFAULT 0 CHECK (total_minor >= 0),
    payment_method    VARCHAR(10) CHECK (payment_method IN ('CASH','UPI','CARD')),
    private_note      VARCHAR(1000),
    rebook_after_days INT CHECK (rebook_after_days BETWEEN 1 AND 365),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_booking_visits_shop ON booking_visits (shop_id, created_at);

CREATE TABLE IF NOT EXISTS booking_feedback (
    booking_id  VARCHAR(32) PRIMARY KEY REFERENCES bookings (id) ON DELETE CASCADE,
    shop_id     VARCHAR(32) NOT NULL,
    resource_id VARCHAR(32),
    rating      SMALLINT NOT NULL CHECK (rating BETWEEN 1 AND 5),
    tags        VARCHAR(40)[] NOT NULL DEFAULT '{}',
    comment     VARCHAR(1000),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_booking_feedback_shop ON booking_feedback (shop_id, created_at);
