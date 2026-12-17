-- Customers who scan a shop's walk-in QR code and leave their details.
-- Additive: nothing else reads or writes this table. Works for any kind of
-- shop (restaurant, salon, beauty parlour, ...), so it is keyed by shop only.
CREATE TABLE IF NOT EXISTS walkin_checkins (
    id         BIGSERIAL PRIMARY KEY,
    shop_id    VARCHAR(32)  NOT NULL,
    name       VARCHAR(80)  NOT NULL DEFAULT '',
    phone      VARCHAR(16)  NOT NULL,
    query      VARCHAR(500) NOT NULL DEFAULT '',
    occasion   VARCHAR(80)  NOT NULL DEFAULT '',
    status     VARCHAR(12)  NOT NULL DEFAULT 'waiting'
        CHECK (status IN ('waiting', 'attended', 'dismissed')),
    created_at TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_walkin_checkins_shop_status
    ON walkin_checkins (shop_id, status, created_at DESC);
