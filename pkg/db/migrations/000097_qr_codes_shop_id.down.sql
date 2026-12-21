DROP INDEX IF EXISTS uidx_qr_codes_shop_id;
ALTER TABLE qr_codes DROP COLUMN IF EXISTS shop_id;
