-- Services that are not products.
--
-- kind says what a sub-category is: a thing the shop sells ('product', the
-- default, so every existing row stays as it is) or a service a shop can offer
-- for booking without stocking anything ('service'). The admin decides which
-- sub-categories are services; sellers pick from that list.
ALTER TABLE sub_categories
    ADD COLUMN IF NOT EXISTS kind VARCHAR(10) NOT NULL DEFAULT 'product';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'chk_sub_categories_kind'
    ) THEN
        ALTER TABLE sub_categories
            ADD CONSTRAINT chk_sub_categories_kind CHECK (kind IN ('product', 'service'));
    END IF;
END $$;

-- The seller's picker lists only service sub-categories.
CREATE INDEX IF NOT EXISTS idx_sub_categories_service
    ON sub_categories (department_id, sort_order)
    WHERE kind = 'service';
