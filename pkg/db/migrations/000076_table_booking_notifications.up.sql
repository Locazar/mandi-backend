-- Table booking notifications: one reminder per booking and one morning
-- summary per shop per day. Both are claimed with a conditional write so a
-- restart or a second replica never sends twice. Additive only.
ALTER TABLE table_bookings ADD COLUMN IF NOT EXISTS reminder_sent_at TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS table_daily_summary (
    shop_id VARCHAR(32) NOT NULL,
    day     DATE        NOT NULL,
    sent_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (shop_id, day)
);
