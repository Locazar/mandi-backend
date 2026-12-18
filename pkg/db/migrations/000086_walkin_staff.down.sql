DROP TABLE IF EXISTS walkin_staff_log;
DROP TABLE IF EXISTS walkin_staff_links;
DROP INDEX IF EXISTS idx_walkin_checkins_shop_created;
ALTER TABLE walkin_checkins DROP COLUMN IF EXISTS booking_id;
ALTER TABLE walkin_checkins DROP COLUMN IF EXISTS served_by;
ALTER TABLE walkin_checkins DROP COLUMN IF EXISTS party_size;
