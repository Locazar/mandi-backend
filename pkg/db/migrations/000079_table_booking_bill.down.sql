ALTER TABLE table_bookings DROP CONSTRAINT IF EXISTS table_bookings_bill_chk;
ALTER TABLE table_bookings DROP COLUMN IF EXISTS bill_amount_minor;
