-- "auto" booking mode: confirmed at once, no seat limit, nothing for the
-- restaurant to accept or decline. Existing rows are untouched.
ALTER TABLE table_booking_settings DROP CONSTRAINT IF EXISTS table_booking_settings_booking_mode_check;
ALTER TABLE table_booking_settings
    ADD CONSTRAINT table_booking_settings_booking_mode_check CHECK (booking_mode IN ('instant','manual','auto'));
