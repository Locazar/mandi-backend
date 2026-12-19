-- Booking requests from customers for a service's booking type
-- ("Carpentry: Whole house furniture work"), sent from the website. The seller
-- accepts or declines; a request nobody answers expires after
-- serviceRequest.expiryHours (admin setting, default 48).
--
-- Names are copied in at the time of the request so the seller and customer
-- still see what was asked for if the catalog changes later. The customer
-- ticked a consent box agreeing to share their name, mobile and details with
-- the shop; consent_at records when.
CREATE TABLE IF NOT EXISTS booking_service_requests (
    id              BIGSERIAL PRIMARY KEY,
    shop_id         VARCHAR(32)  NOT NULL,
    sub_category_id VARCHAR(32)  NOT NULL,
    request_type_id VARCHAR(40)  REFERENCES booking_request_types (id) ON DELETE SET NULL,
    service_name    VARCHAR(80)  NOT NULL DEFAULT '',
    type_name       VARCHAR(80)  NOT NULL DEFAULT '',
    customer_id     VARCHAR(64)  NOT NULL,
    customer_name   VARCHAR(100) NOT NULL,
    customer_phone  VARCHAR(20)  NOT NULL,
    preferred_date  DATE         NOT NULL,
    time_window     VARCHAR(12)  NOT NULL DEFAULT 'any'
        CHECK (time_window IN ('morning', 'afternoon', 'evening', 'any')),
    details         TEXT         NOT NULL DEFAULT '',
    address         TEXT         NOT NULL DEFAULT '',
    guests          INTEGER      CHECK (guests IS NULL OR guests BETWEEN 1 AND 100000),
    budget_minor    BIGINT       CHECK (budget_minor IS NULL OR budget_minor >= 0),
    consent_at      TIMESTAMPTZ  NOT NULL,
    status          VARCHAR(12)  NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'accepted', 'declined', 'cancelled', 'expired')),
    seller_note     TEXT         NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    decided_at      TIMESTAMPTZ,
    expires_at      TIMESTAMPTZ  NOT NULL
);

CREATE INDEX IF NOT EXISTS booking_service_requests_shop
    ON booking_service_requests (shop_id, status, created_at DESC);
CREATE INDEX IF NOT EXISTS booking_service_requests_customer
    ON booking_service_requests (customer_id, created_at DESC);
CREATE INDEX IF NOT EXISTS booking_service_requests_due
    ON booking_service_requests (expires_at) WHERE status = 'pending';
