-- Sellable features. A feature is on for a shop when the admin set it for that
-- shop (shop_feature_overrides), otherwise when the shop's active subscription
-- plan includes it (plan_feature_entitlements). Additive only.
CREATE TABLE IF NOT EXISTS plan_feature_entitlements (
    plan_id     VARCHAR(32) NOT NULL,
    feature_key VARCHAR(40) NOT NULL,
    PRIMARY KEY (plan_id, feature_key)
);

CREATE TABLE IF NOT EXISTS shop_feature_overrides (
    shop_id     VARCHAR(32) NOT NULL,
    feature_key VARCHAR(40) NOT NULL,
    enabled     BOOLEAN     NOT NULL,
    updated_by  VARCHAR(64) NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (shop_id, feature_key)
);
CREATE INDEX IF NOT EXISTS idx_shop_feature_overrides_key ON shop_feature_overrides (feature_key) WHERE enabled;

-- Nothing may switch off at deploy: shops that already have table booking get
-- all of its features, shops that already have appointments get service photos.
DO $$
BEGIN
    IF to_regclass('table_booking_shop_access') IS NOT NULL THEN
        INSERT INTO shop_feature_overrides (shop_id, feature_key, enabled, updated_by)
        SELECT a.shop_id, k, a.allowed, 'migration'
        FROM table_booking_shop_access a,
             unnest(ARRAY['table_booking','table_billing','table_reviews','table_walkin_reserve']) AS k
        ON CONFLICT DO NOTHING;
    END IF;
    IF to_regclass('booking_shop_access') IS NOT NULL THEN
        INSERT INTO shop_feature_overrides (shop_id, feature_key, enabled, updated_by)
        SELECT shop_id, 'service_photos', allowed, 'migration' FROM booking_shop_access
        ON CONFLICT DO NOTHING;
    END IF;
END $$;
