-- Per-service gap between bookable start times (minutes). 0 = not set: the
-- shop/platform default (slot.stepMin, 15) applies, exactly as before.
ALTER TABLE booking_services ADD COLUMN IF NOT EXISTS slot_step_min INTEGER NOT NULL DEFAULT 0;
