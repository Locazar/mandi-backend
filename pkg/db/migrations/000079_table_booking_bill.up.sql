-- The amount the restaurant billed for a visit, entered by the seller, in
-- paise. NULL = not entered. Additive only.
ALTER TABLE table_bookings ADD COLUMN IF NOT EXISTS bill_amount_minor BIGINT;
ALTER TABLE table_bookings DROP CONSTRAINT IF EXISTS table_bookings_bill_chk;
ALTER TABLE table_bookings ADD CONSTRAINT table_bookings_bill_chk CHECK (bill_amount_minor IS NULL OR bill_amount_minor > 0);
