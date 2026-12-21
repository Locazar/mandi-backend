-- A shop can now have several mapped QR codes (booking page, shop page,
-- walk-in page), one per kind. Additive: new column, backfill, new index
-- before the old one is dropped. Existing rows and scanned links keep working.
ALTER TABLE qr_codes ADD COLUMN IF NOT EXISTS kind VARCHAR(16) NOT NULL DEFAULT '';

UPDATE qr_codes SET kind = 'booking' WHERE shop_id IS NOT NULL AND kind = '';

CREATE UNIQUE INDEX IF NOT EXISTS uidx_qr_codes_shop_kind
    ON qr_codes (shop_id, kind) WHERE shop_id IS NOT NULL AND deleted_at IS NULL;

DROP INDEX IF EXISTS uidx_qr_codes_shop_id;
