UPDATE table_booking_settings SET booking_mode = 'instant' WHERE booking_mode = 'auto';
ALTER TABLE table_booking_settings DROP CONSTRAINT IF EXISTS table_booking_settings_booking_mode_check;
ALTER TABLE table_booking_settings
    ADD CONSTRAINT table_booking_settings_booking_mode_check CHECK (booking_mode IN ('instant','manual'));
