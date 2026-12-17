-- Lets a restaurant pause online table booking without touching its hours.
-- Defaults to on, so every existing restaurant behaves exactly as before.
ALTER TABLE table_booking_settings
    ADD COLUMN IF NOT EXISTS accepting_bookings BOOLEAN NOT NULL DEFAULT TRUE;
