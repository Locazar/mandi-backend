-- Restaurant table booking (covers in fixed time slots). Additive: new tables
-- only, nothing existing is altered. Off for every shop until the admin
-- enables it (table_booking_shop_access).

CREATE TABLE IF NOT EXISTS table_booking_shop_access (
    shop_id    VARCHAR(32) PRIMARY KEY,
    allowed    BOOLEAN     NOT NULL DEFAULT FALSE,
    updated_by VARCHAR(64) NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS table_booking_settings (
    shop_id       VARCHAR(32) PRIMARY KEY,
    booking_mode  VARCHAR(10) NOT NULL DEFAULT 'instant' CHECK (booking_mode IN ('instant','manual')),
    grace_minutes INT         NOT NULL DEFAULT 15 CHECK (grace_minutes BETWEEN 0 AND 120),
    timezone      VARCHAR(64) NOT NULL DEFAULT 'Asia/Kolkata',
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS table_slot_templates (
    id              BIGSERIAL PRIMARY KEY,
    shop_id         VARCHAR(32) NOT NULL,
    meal_period     VARCHAR(20) NOT NULL DEFAULT 'dinner',
    days_of_week    INT[]       NOT NULL,           -- 0 = Sunday … 6 = Saturday
    start_time      TIME        NOT NULL,
    end_time        TIME        NOT NULL,
    slot_minutes    INT         NOT NULL CHECK (slot_minutes IN (15, 30)),
    covers_per_slot INT         NOT NULL CHECK (covers_per_slot BETWEEN 1 AND 500),
    buffer_minutes  INT         NOT NULL DEFAULT 0 CHECK (buffer_minutes BETWEEN 0 AND 240),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (end_time > start_time)
);
CREATE INDEX IF NOT EXISTS idx_table_slot_templates_shop ON table_slot_templates (shop_id);

CREATE TABLE IF NOT EXISTS table_slot_inventory (
    id        BIGSERIAL PRIMARY KEY,
    shop_id   VARCHAR(32) NOT NULL,
    slot_date DATE        NOT NULL,
    slot_time TIME        NOT NULL,                 -- restaurant-local
    capacity  INT         NOT NULL CHECK (capacity >= 0),
    booked    INT         NOT NULL DEFAULT 0 CHECK (booked >= 0),
    held      INT         NOT NULL DEFAULT 0 CHECK (held >= 0),
    status    VARCHAR(10) NOT NULL DEFAULT 'open' CHECK (status IN ('open','paused','closed')),
    version   INT         NOT NULL DEFAULT 0,
    UNIQUE (shop_id, slot_date, slot_time)
);
CREATE INDEX IF NOT EXISTS idx_table_slot_inventory_day ON table_slot_inventory (shop_id, slot_date);

CREATE TABLE IF NOT EXISTS table_bookings (
    id              BIGSERIAL PRIMARY KEY,
    code            VARCHAR(12) NOT NULL UNIQUE,
    shop_id         VARCHAR(32) NOT NULL,
    slot_id         BIGINT      NOT NULL REFERENCES table_slot_inventory (id),
    customer_id     VARCHAR(64) NOT NULL DEFAULT '',
    customer_name   VARCHAR(100) NOT NULL DEFAULT '',
    customer_phone  VARCHAR(20) NOT NULL DEFAULT '',
    party_size      INT         NOT NULL CHECK (party_size BETWEEN 1 AND 20),
    status          VARCHAR(24) NOT NULL,
    special_request TEXT        NOT NULL DEFAULT '',
    occasion        VARCHAR(40) NOT NULL DEFAULT '',
    source          VARCHAR(10) NOT NULL DEFAULT 'app' CHECK (source IN ('app','walk_in','admin')),
    idempotency_key VARCHAR(100),
    late_cancel     BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_table_bookings_idem ON table_bookings (idempotency_key) WHERE idempotency_key IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_table_bookings_slot ON table_bookings (slot_id);
CREATE INDEX IF NOT EXISTS idx_table_bookings_shop ON table_bookings (shop_id, status);
CREATE INDEX IF NOT EXISTS idx_table_bookings_customer ON table_bookings (customer_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_table_bookings_phone ON table_bookings (customer_phone, status);

CREATE TABLE IF NOT EXISTS table_booking_events (
    id          BIGSERIAL PRIMARY KEY,
    booking_id  BIGINT      NOT NULL REFERENCES table_bookings (id),
    from_status VARCHAR(24) NOT NULL DEFAULT '',
    to_status   VARCHAR(24) NOT NULL,
    actor_type  VARCHAR(10) NOT NULL CHECK (actor_type IN ('customer','seller','system','admin')),
    actor_id    VARCHAR(64) NOT NULL DEFAULT '',
    reason      TEXT        NOT NULL DEFAULT '',
    at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_table_booking_events_booking ON table_booking_events (booking_id);

-- Written in the same transaction as the booking change; a notifier reads it.
CREATE TABLE IF NOT EXISTS table_outbox_events (
    id             BIGSERIAL PRIMARY KEY,
    aggregate_type VARCHAR(30) NOT NULL,
    aggregate_id   BIGINT      NOT NULL,
    event_type     VARCHAR(40) NOT NULL,
    payload        JSONB       NOT NULL DEFAULT '{}',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    published_at   TIMESTAMPTZ,
    attempts       INT         NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_table_outbox_unpublished ON table_outbox_events (id) WHERE published_at IS NULL;

CREATE TABLE IF NOT EXISTS table_audit_log (
    id        BIGSERIAL PRIMARY KEY,
    actor     VARCHAR(64) NOT NULL DEFAULT '',
    action    VARCHAR(40) NOT NULL,
    entity    VARCHAR(30) NOT NULL,
    entity_id VARCHAR(40) NOT NULL DEFAULT '',
    before    JSONB,
    after     JSONB,
    at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
