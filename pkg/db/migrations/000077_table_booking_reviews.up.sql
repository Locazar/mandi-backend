-- One review per completed table booking, with one optional reply from the
-- restaurant. Additive only.
CREATE TABLE IF NOT EXISTS table_booking_reviews (
    id            BIGSERIAL PRIMARY KEY,
    booking_id    BIGINT      NOT NULL UNIQUE REFERENCES table_bookings(id),
    shop_id       VARCHAR(32) NOT NULL,
    customer_id   VARCHAR(64) NOT NULL,
    customer_name VARCHAR(80) NOT NULL DEFAULT '',
    rating        SMALLINT    NOT NULL CHECK (rating BETWEEN 1 AND 5),
    comment       TEXT        NOT NULL DEFAULT '',
    reply         TEXT        NOT NULL DEFAULT '',
    replied_at    TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_table_reviews_shop ON table_booking_reviews (shop_id, id DESC);
