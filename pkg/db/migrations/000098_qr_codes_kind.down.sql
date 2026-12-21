-- Only the booking QR can go back to the one-per-shop index.
DELETE FROM qr_codes WHERE shop_id IS NOT NULL AND kind <> 'booking' AND kind <> '';
CREATE UNIQUE INDEX IF NOT EXISTS uidx_qr_codes_shop_id
    ON qr_codes (shop_id) WHERE shop_id IS NOT NULL AND deleted_at IS NULL;
DROP INDEX IF EXISTS uidx_qr_codes_shop_kind;
ALTER TABLE qr_codes DROP COLUMN IF EXISTS kind;
