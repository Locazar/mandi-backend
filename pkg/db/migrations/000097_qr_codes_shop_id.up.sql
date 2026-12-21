-- Appointment QR: map a qr_codes short code to a shop so the customer app
-- scanner can resolve a scanned /r/<code> link to the shop.
-- Additive and idempotent: nullable column + partial unique index
-- (one live appointment QR per shop). Existing QR rows keep shop_id NULL.
ALTER TABLE qr_codes ADD COLUMN IF NOT EXISTS shop_id VARCHAR(32) NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uidx_qr_codes_shop_id
    ON qr_codes (shop_id) WHERE shop_id IS NOT NULL AND deleted_at IS NULL;
