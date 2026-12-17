-- Covers kept back from online booking in every slot so walk-ins can always
-- be seated. 0 (the default) keeps today's behaviour. Additive only.
ALTER TABLE table_booking_settings
    ADD COLUMN IF NOT EXISTS walk_in_reserve_pct INT NOT NULL DEFAULT 0;
ALTER TABLE table_booking_settings
    DROP CONSTRAINT IF EXISTS table_booking_settings_walk_in_reserve_chk;
ALTER TABLE table_booking_settings
    ADD CONSTRAINT table_booking_settings_walk_in_reserve_chk CHECK (walk_in_reserve_pct BETWEEN 0 AND 50);
