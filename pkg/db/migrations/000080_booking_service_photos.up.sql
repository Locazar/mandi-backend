-- Photos the seller uploads for one of their bookable services, shown to
-- customers on the booking page. Additive only.
CREATE TABLE IF NOT EXISTS booking_service_photos (
    id         BIGSERIAL PRIMARY KEY,
    shop_id    VARCHAR(32) NOT NULL,
    service_id VARCHAR(32) NOT NULL,
    object_key TEXT        NOT NULL,
    sort_order INT         NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_booking_service_photos_service ON booking_service_photos (service_id, sort_order, id);
CREATE INDEX IF NOT EXISTS idx_booking_service_photos_shop ON booking_service_photos (shop_id);
