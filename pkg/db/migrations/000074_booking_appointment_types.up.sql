-- Kinds of appointment a shop can offer (Salon, Beauty parlour, Restaurant,
-- Others). The admin chooses which kinds each shop gets; a shop with several
-- shows a picker when the seller opens Appointments, and can keep one as the
-- default.
CREATE TABLE IF NOT EXISTS booking_appointment_types (
    key        VARCHAR(40) PRIMARY KEY,
    name       VARCHAR(80) NOT NULL,
    sort_order INTEGER     NOT NULL DEFAULT 0,
    active     BOOLEAN     NOT NULL DEFAULT TRUE
);

INSERT INTO booking_appointment_types (key, name, sort_order) VALUES
    ('SALON', 'Salon', 10),
    ('BEAUTY_PARLOUR', 'Beauty parlour', 20),
    ('RESTAURANT', 'Restaurant', 30),
    ('OTHERS', 'Others', 40)
ON CONFLICT (key) DO NOTHING;

CREATE TABLE IF NOT EXISTS booking_shop_types (
    shop_id    VARCHAR(32) NOT NULL,
    type_key   VARCHAR(40) NOT NULL REFERENCES booking_appointment_types(key),
    is_default BOOLEAN     NOT NULL DEFAULT FALSE,
    updated_by VARCHAR(64) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (shop_id, type_key)
);
-- At most one default per shop.
CREATE UNIQUE INDEX IF NOT EXISTS booking_shop_types_one_default
    ON booking_shop_types (shop_id) WHERE is_default;

-- Which kind each service belongs to. Empty = not assigned: it belongs to the
-- shop's fallback kind (Others, else its first kind).
ALTER TABLE booking_services ADD COLUMN IF NOT EXISTS appointment_type VARCHAR(40) NOT NULL DEFAULT '';

-- Shops already using booking keep working exactly as before: one kind, so no
-- picker appears.
INSERT INTO booking_shop_types (shop_id, type_key, updated_by)
SELECT shop_id, 'OTHERS', 'migration-existing-booking-shops'
FROM booking_shop_access WHERE allowed
ON CONFLICT DO NOTHING;
