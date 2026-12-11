-- 000064_booking_core.down.sql
-- Reverses 000064_booking_core.up.sql. Drops only the additive booking tables.
-- btree_gist is left installed (other features may rely on it; dropping an
-- extension another object needs would fail).

DROP TABLE IF EXISTS booking_notification_logs;
DROP TABLE IF EXISTS booking_notification_subs;
DROP TABLE IF EXISTS customer_booking_profiles;
DROP TABLE IF EXISTS booking_waitlist;
DROP TABLE IF EXISTS booking_events;
DROP TABLE IF EXISTS bookings;
DROP TABLE IF EXISTS booking_duration_stats;
DROP TABLE IF EXISTS booking_availability_exceptions;
DROP TABLE IF EXISTS booking_availability_rules;
DROP TABLE IF EXISTS booking_resources;
DROP TABLE IF EXISTS booking_services;
DROP TABLE IF EXISTS booking_config_overrides;
DROP TABLE IF EXISTS booking_config_keys;
