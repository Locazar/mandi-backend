-- Which shops the platform admin has switched appointment booking on for.
-- A shop with no row (or allowed = false) has no booking: sellers don't see it
-- and customers can't book. Shops already using booking are kept on so nothing
-- changes for them on deploy.
CREATE TABLE IF NOT EXISTS booking_shop_access (
    shop_id    VARCHAR(32) PRIMARY KEY,
    allowed    BOOLEAN     NOT NULL DEFAULT FALSE,
    updated_by VARCHAR(64) NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO booking_shop_access (shop_id, allowed, updated_by)
SELECT DISTINCT shop_id, TRUE, 'migration-existing-booking-shops'
FROM booking_services
WHERE shop_id IS NOT NULL AND shop_id <> ''
ON CONFLICT (shop_id) DO NOTHING;
