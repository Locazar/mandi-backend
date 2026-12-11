-- 000064_booking_core.up.sql
-- Booking & appointment system — additive, isolated core (Phase 1).
-- See BOOKING_PLAN.md. Nothing here touches existing tables or contracts.
-- All times TIMESTAMPTZ (UTC). String PKs VARCHAR(32) (<prefix>_<cuid2>).

-- btree_gist provides the scalar "=" GiST operator needed by the bookings
-- no-overlap exclusion constraint below.
CREATE EXTENSION IF NOT EXISTS btree_gist;

-- ---------------------------------------------------------------------------
-- 1. BOOKING_CONFIG_KEYS — registry / schema mirror for the config catalog.
--    The authoritative catalog lives in Go (pkg/service/booking/config_catalog.go);
--    this table is a DB mirror seeded from it for the admin portal (Phase 6).
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS booking_config_keys (
    key             TEXT PRIMARY KEY,
    type            TEXT NOT NULL
        CHECK (type IN ('int','number','bool','string','enum','json','duration_min')),
    default_value   JSONB NOT NULL,
    min_value       NUMERIC NULL,
    max_value       NUMERIC NULL,
    enum_values     JSONB NULL,
    levels_allowed  TEXT[] NOT NULL DEFAULT '{}',
    seller_editable BOOLEAN NOT NULL DEFAULT FALSE,
    description     TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ---------------------------------------------------------------------------
-- 2. BOOKING_CONFIG_OVERRIDES — sparse per-level JSON overrides.
--    Resolution order: RESOURCE ?? SERVICE ?? SHOP ?? CATEGORY ?? (Go default).
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS booking_config_overrides (
    id         VARCHAR(32) PRIMARY KEY,
    level      TEXT NOT NULL
        CHECK (level IN ('PLATFORM','CATEGORY','SHOP','SERVICE','RESOURCE')),
    ref_id     VARCHAR(32) NULL,   -- categoryId/shopId/serviceId/resourceId; NULL for PLATFORM
    values     JSONB NOT NULL DEFAULT '{}',
    updated_by VARCHAR(32),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- One override row per (level, ref_id). COALESCE so the single PLATFORM row
-- (ref_id NULL) is still unique.
CREATE UNIQUE INDEX IF NOT EXISTS uidx_booking_config_overrides_level_ref
    ON booking_config_overrides (level, COALESCE(ref_id, ''));

-- ---------------------------------------------------------------------------
-- 3. BOOKING_SERVICES — bound to the shop's existing sub-categories.
--    active = "listed in appointment scheduling" toggle.
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS booking_services (
    id                       VARCHAR(32) PRIMARY KEY,
    shop_id                  VARCHAR(32) NOT NULL REFERENCES shop_details (id) ON DELETE CASCADE,
    sub_category_id          VARCHAR(32) NOT NULL REFERENCES sub_categories (id) ON DELETE RESTRICT,
    name                     VARCHAR(255) NOT NULL DEFAULT '',
    mode                     VARCHAR(20) NOT NULL
        CHECK (mode IN ('SLOT','TOKEN','WINDOW','TURNAROUND','RENTAL','PICKUP')),
    menu_duration_min        INT NOT NULL DEFAULT 30,
    price_display_amount_minor BIGINT NOT NULL DEFAULT 0,
    price_display_currency    CHAR(3) NOT NULL DEFAULT 'INR',
    required_resource_type   VARCHAR(20),
    location                 VARCHAR(20) NOT NULL DEFAULT 'IN_SHOP'
        CHECK (location IN ('IN_SHOP','AT_HOME')),
    active                   BOOLEAN NOT NULL DEFAULT FALSE,
    sort_order               INT NOT NULL DEFAULT 0,
    created_at               TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uidx_booking_services_shop_subcat
    ON booking_services (shop_id, sub_category_id);
CREATE INDEX IF NOT EXISTS idx_booking_services_shop_active
    ON booking_services (shop_id, active);

-- ---------------------------------------------------------------------------
-- 4. BOOKING_RESOURCES — staff/chair/room/technician/court/hall/vehicle.
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS booking_resources (
    id          VARCHAR(32) PRIMARY KEY,
    shop_id     VARCHAR(32) NOT NULL REFERENCES shop_details (id) ON DELETE CASCADE,
    type        VARCHAR(20) NOT NULL
        CHECK (type IN ('STAFF','CHAIR','ROOM','TECHNICIAN','COURT','HALL','VEHICLE')),
    name        VARCHAR(255) NOT NULL,
    service_ids VARCHAR(32)[] NOT NULL DEFAULT '{}',
    capacity    INT NOT NULL DEFAULT 1,
    active      BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_booking_resources_shop_active
    ON booking_resources (shop_id, active);

-- ---------------------------------------------------------------------------
-- 5. BOOKING_AVAILABILITY_RULES — weekly working hours per shop/resource.
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS booking_availability_rules (
    id         VARCHAR(32) PRIMARY KEY,
    scope      VARCHAR(10) NOT NULL CHECK (scope IN ('SHOP','RESOURCE')),
    ref_id     VARCHAR(32) NOT NULL,
    weekday    INT NOT NULL CHECK (weekday BETWEEN 0 AND 6),
    open_time  VARCHAR(5) NOT NULL,   -- "HH:mm"
    close_time VARCHAR(5) NOT NULL,   -- "HH:mm"
    breaks     JSONB NOT NULL DEFAULT '[]',  -- [{"start":"HH:mm","end":"HH:mm"}]
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_booking_avail_rules_scope_ref
    ON booking_availability_rules (scope, ref_id, weekday);

-- ---------------------------------------------------------------------------
-- 6. BOOKING_AVAILABILITY_EXCEPTIONS — holidays / custom hours per date.
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS booking_availability_exceptions (
    id         VARCHAR(32) PRIMARY KEY,
    scope      VARCHAR(10) NOT NULL CHECK (scope IN ('SHOP','RESOURCE')),
    ref_id     VARCHAR(32) NOT NULL,
    date       DATE NOT NULL,
    type       VARCHAR(15) NOT NULL CHECK (type IN ('CLOSED','CUSTOM_HOURS')),
    open_time  VARCHAR(5),
    close_time VARCHAR(5),
    reason     VARCHAR(255),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_booking_avail_exc_scope_ref_date
    ON booking_availability_exceptions (scope, ref_id, date);

-- ---------------------------------------------------------------------------
-- 7. BOOKING_DURATION_STATS — learned service time per (resource, service).
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS booking_duration_stats (
    resource_id VARCHAR(32) NOT NULL,
    service_id  VARCHAR(32) NOT NULL,
    samples     INT[] NOT NULL DEFAULT '{}',  -- last N actual minutes
    p50         INT NOT NULL DEFAULT 0,
    p80         INT NOT NULL DEFAULT 0,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (resource_id, service_id)
);

-- ---------------------------------------------------------------------------
-- 8. BOOKINGS — the core record.
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS bookings (
    id                      VARCHAR(32) PRIMARY KEY,
    code                    VARCHAR(16) NOT NULL,  -- 7-char base62 public status link
    shop_id                 VARCHAR(32) NOT NULL REFERENCES shop_details (id) ON DELETE CASCADE,
    service_ids             VARCHAR(32)[] NOT NULL DEFAULT '{}',
    resource_id             VARCHAR(32),
    any_resource            BOOLEAN NOT NULL DEFAULT FALSE,
    mode                    VARCHAR(20) NOT NULL
        CHECK (mode IN ('SLOT','TOKEN','WINDOW','TURNAROUND','RENTAL','PICKUP')),
    customer_id             VARCHAR(32),
    customer_name           VARCHAR(255),
    customer_phone          VARCHAR(20),
    source                  VARCHAR(10) NOT NULL
        CHECK (source IN ('APP','WEB','WALK_IN','PHONE','SELLER')),
    status                  VARCHAR(25) NOT NULL
        CHECK (status IN ('REQUESTED','CONFIRMED','CHECKED_IN','IN_SERVICE','COMPLETED',
                          'CANCELLED_BY_CUSTOMER','CANCELLED_BY_SELLER','NO_SHOW',
                          'AUTO_RELEASED','DECLINED')),
    start_at                TIMESTAMPTZ,  -- SLOT/RENTAL/PICKUP; window start for WINDOW
    end_at                  TIMESTAMPTZ,  -- window end for WINDOW
    ready_by                TIMESTAMPTZ,  -- TURNAROUND
    token_number            INT,          -- TOKEN
    queue_date              DATE,         -- TOKEN
    address                 TEXT,         -- WINDOW (at home)
    geo_lat                 DECIMAL(10,7),
    geo_lng                 DECIMAL(10,7),
    planned_duration_min    INT NOT NULL DEFAULT 0,
    predicted_start         TIMESTAMPTZ,
    delay_min               INT,
    last_notified_delay_min INT,
    confirmed_at            TIMESTAMPTZ,
    check_in_at             TIMESTAMPTZ,
    actual_start            TIMESTAMPTZ,
    actual_end              TIMESTAMPTZ,
    auto_released_at        TIMESTAMPTZ,
    price_display_amount_minor BIGINT NOT NULL DEFAULT 0,
    price_display_currency     CHAR(3) NOT NULL DEFAULT 'INR',
    note                    VARCHAR(500),
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uidx_bookings_code ON bookings (code);
CREATE INDEX IF NOT EXISTS idx_bookings_shop_status ON bookings (shop_id, status);
CREATE INDEX IF NOT EXISTS idx_bookings_resource ON bookings (resource_id);
CREATE INDEX IF NOT EXISTS idx_bookings_shop_start ON bookings (shop_id, start_at);
CREATE INDEX IF NOT EXISTS idx_bookings_customer ON bookings (customer_id);
-- Unique per shop+day+token so concurrent TOKEN creation cannot assign the same
-- queue number twice (the create path retries on this violation).
CREATE UNIQUE INDEX IF NOT EXISTS uidx_bookings_queue ON bookings (shop_id, queue_date, token_number)
    WHERE token_number IS NOT NULL;

-- Double-booking protection: no two active bookings may overlap on the same
-- resource. Only enforced for rows that actually hold a resource + time range
-- in an active status.
ALTER TABLE bookings ADD CONSTRAINT bookings_no_overlap
    EXCLUDE USING gist (
        resource_id WITH =,
        tstzrange(start_at, end_at) WITH &&
    ) WHERE (
        resource_id IS NOT NULL AND start_at IS NOT NULL AND end_at IS NOT NULL
        AND status IN ('REQUESTED','CONFIRMED','CHECKED_IN','IN_SERVICE')
    );

-- ---------------------------------------------------------------------------
-- 9. BOOKING_EVENTS — append-only audit log.
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS booking_events (
    id         VARCHAR(32) PRIMARY KEY,
    booking_id VARCHAR(32) NOT NULL REFERENCES bookings (id) ON DELETE CASCADE,
    type       VARCHAR(50) NOT NULL,
    actor      VARCHAR(10) NOT NULL CHECK (actor IN ('CUSTOMER','SELLER','SYSTEM')),
    payload    JSONB NOT NULL DEFAULT '{}',
    at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_booking_events_booking ON booking_events (booking_id, at);

-- ---------------------------------------------------------------------------
-- 10. BOOKING_WAITLIST
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS booking_waitlist (
    id                VARCHAR(32) PRIMARY KEY,
    shop_id           VARCHAR(32) NOT NULL REFERENCES shop_details (id) ON DELETE CASCADE,
    service_id        VARCHAR(32) NOT NULL,
    resource_id       VARCHAR(32),
    date              DATE NOT NULL,
    customer_id       VARCHAR(32),
    customer_phone    VARCHAR(20),
    offered_booking_id VARCHAR(32),
    offer_expires_at  TIMESTAMPTZ,
    status            VARCHAR(15) NOT NULL DEFAULT 'WAITING'
        CHECK (status IN ('WAITING','OFFERED','ACCEPTED','EXPIRED','CANCELLED')),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_booking_waitlist_shop_date ON booking_waitlist (shop_id, date, status);

-- ---------------------------------------------------------------------------
-- 11. CUSTOMER_BOOKING_PROFILES — reliability / no-show tracking.
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS customer_booking_profiles (
    customer_id     VARCHAR(32) PRIMARY KEY,
    phone           VARCHAR(20),
    phone_verified  BOOLEAN NOT NULL DEFAULT FALSE,
    completed_count INT NOT NULL DEFAULT 0,
    no_show_count   INT NOT NULL DEFAULT 0,
    no_show_dates   DATE[] NOT NULL DEFAULT '{}',
    reliability_score INT NOT NULL DEFAULT 100,
    restricted_until TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ---------------------------------------------------------------------------
-- 12. BOOKING_NOTIFICATION_SUBS + 13. BOOKING_NOTIFICATION_LOGS
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS booking_notification_subs (
    id          VARCHAR(32) PRIMARY KEY,
    owner_id    VARCHAR(32) NOT NULL,   -- customerId or sellerId
    owner_type  VARCHAR(10) NOT NULL CHECK (owner_type IN ('CUSTOMER','SELLER')),
    channel     VARCHAR(15) NOT NULL CHECK (channel IN ('APP_PUSH','WEB_PUSH','WHATSAPP','SMS')),
    endpoint    TEXT NOT NULL,          -- FCM token / web-push endpoint / phone
    user_agent  TEXT,
    active      BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_booking_notif_subs_owner ON booking_notification_subs (owner_id, active);

CREATE TABLE IF NOT EXISTS booking_notification_logs (
    id          VARCHAR(32) PRIMARY KEY,
    booking_id  VARCHAR(32) NOT NULL,
    event       VARCHAR(50) NOT NULL,
    channel     VARCHAR(15) NOT NULL,
    status      VARCHAR(15) NOT NULL CHECK (status IN ('SENT','FAILED','DELIVERED')),
    provider_id VARCHAR(255),
    at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_booking_notif_logs_booking ON booking_notification_logs (booking_id, at);
