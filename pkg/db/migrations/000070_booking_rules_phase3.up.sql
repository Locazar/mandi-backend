-- 000070_booking_rules_phase3.up.sql
-- Booking rules phase 3: arrival, lateness, no-show and overrun handling.
-- Additive: every column is nullable.
ALTER TABLE bookings
    ADD COLUMN IF NOT EXISTS running_late_min   INT,          -- "I'm running late, N min" from the customer
    ADD COLUMN IF NOT EXISTS running_late_at    TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS late_decision      VARCHAR(12),  -- owner's answer: ALLOW or RESCHEDULE
    ADD COLUMN IF NOT EXISTS no_show_at         TIMESTAMPTZ,  -- when it was marked, for the undo / change windows
    ADD COLUMN IF NOT EXISTS arrival_prompt_at  TIMESTAMPTZ,  -- owner was asked "mark as no-show?"
    ADD COLUMN IF NOT EXISTS wait_until         TIMESTAMPTZ,  -- owner chose "wait 10 more min"
    ADD COLUMN IF NOT EXISTS end_prompt_at      TIMESTAMPTZ;  -- owner was asked "did this happen?"

-- The arrival sweep scans bookings that should have started and are still open.
CREATE INDEX IF NOT EXISTS idx_bookings_open_started
    ON bookings (start_at) WHERE status IN ('CONFIRMED','CHECKED_IN','IN_SERVICE');
