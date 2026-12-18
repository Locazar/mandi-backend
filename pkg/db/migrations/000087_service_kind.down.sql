DROP INDEX IF EXISTS idx_sub_categories_service;
ALTER TABLE sub_categories DROP CONSTRAINT IF EXISTS chk_sub_categories_kind;
ALTER TABLE sub_categories DROP COLUMN IF EXISTS kind;
