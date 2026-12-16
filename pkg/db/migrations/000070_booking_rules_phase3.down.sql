DROP INDEX IF EXISTS idx_bookings_open_started;
ALTER TABLE bookings
    DROP COLUMN IF EXISTS end_prompt_at,
    DROP COLUMN IF EXISTS wait_until,
    DROP COLUMN IF EXISTS arrival_prompt_at,
    DROP COLUMN IF EXISTS no_show_at,
    DROP COLUMN IF EXISTS late_decision,
    DROP COLUMN IF EXISTS running_late_at,
    DROP COLUMN IF EXISTS running_late_min;
