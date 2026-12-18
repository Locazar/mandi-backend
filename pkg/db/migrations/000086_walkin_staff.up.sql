-- Staff board for the walk-in QR: a private, expiring link the manager shares
-- so staff without the seller app can see and seat walk-in guests. Additive.
ALTER TABLE walkin_checkins ADD COLUMN IF NOT EXISTS party_size INT;
ALTER TABLE walkin_checkins ADD COLUMN IF NOT EXISTS served_by VARCHAR(80) NOT NULL DEFAULT '';
ALTER TABLE walkin_checkins ADD COLUMN IF NOT EXISTS booking_id BIGINT;
-- Serves the per-shop "how many in the last hour" count on the public form.
CREATE INDEX IF NOT EXISTS idx_walkin_checkins_shop_created ON walkin_checkins (shop_id, created_at DESC);

CREATE TABLE IF NOT EXISTS walkin_staff_links (
    id           BIGSERIAL PRIMARY KEY,
    shop_id      VARCHAR(32)  NOT NULL,
    token        VARCHAR(64)  NOT NULL UNIQUE,
    pin_hash     TEXT         NOT NULL DEFAULT '',
    pin_failures INT          NOT NULL DEFAULT 0,
    locked_until TIMESTAMPTZ,
    expires_at   TIMESTAMPTZ  NOT NULL,
    revoked_at   TIMESTAMPTZ,
    created_by   VARCHAR(64)  NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    last_used_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_walkin_staff_links_shop ON walkin_staff_links (shop_id, revoked_at);

CREATE TABLE IF NOT EXISTS walkin_staff_log (
    id         BIGSERIAL PRIMARY KEY,
    shop_id    VARCHAR(32)  NOT NULL,
    staff_name VARCHAR(80)  NOT NULL DEFAULT '',
    action     VARCHAR(24)  NOT NULL,
    ref        VARCHAR(64)  NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_walkin_staff_log_shop ON walkin_staff_log (shop_id, created_at DESC);
