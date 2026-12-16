DROP INDEX IF EXISTS idx_bookings_proposal_expiry;
DROP INDEX IF EXISTS idx_bookings_request_expiry;
ALTER TABLE bookings
    DROP COLUMN IF EXISTS proposal_expires_at,
    DROP COLUMN IF EXISTS proposed_end_at,
    DROP COLUMN IF EXISTS proposed_start_at,
    DROP COLUMN IF EXISTS reschedule_count;
