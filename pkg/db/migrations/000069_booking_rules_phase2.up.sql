-- 000069_booking_rules_phase2.up.sql
-- Booking rules phase 2: reply window, reschedule, owner-proposed times.
-- Additive: every column is nullable or has a default.
ALTER TABLE bookings
    ADD COLUMN IF NOT EXISTS reschedule_count     INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS proposed_start_at    TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS proposed_end_at      TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS proposal_expires_at  TIMESTAMPTZ;

-- The expiry sweep looks for unanswered requests past their deadline.
CREATE INDEX IF NOT EXISTS idx_bookings_request_expiry
    ON bookings (expires_at) WHERE status = 'REQUESTED' AND expires_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_bookings_proposal_expiry
    ON bookings (proposal_expires_at) WHERE proposal_expires_at IS NOT NULL;
