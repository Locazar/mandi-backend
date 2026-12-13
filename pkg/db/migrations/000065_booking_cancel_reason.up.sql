-- Seller/customer cancellation reason, kept separate from `note` (the
-- customer's own note at booking time) so neither overwrites the other.
-- Nullable, additive — no backfill needed.
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS cancel_reason TEXT;
