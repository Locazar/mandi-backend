-- 000071_enquiry_mode.up.sql
-- Per-taxonomy-level switch for how a customer enquires about an item:
--   NULL                 inherit from the level above (default for every row)
--   'AVAILABILITY_ONLY'  no price negotiation; the customer only asks whether
--                        the item is available (e.g. Food & Dining)
--   'NEGOTIATION'        normal price negotiation (explicitly overrides a
--                        flagged parent)
-- Additive and nullable: nothing changes until a level is flagged.
ALTER TABLE departments
    ADD COLUMN IF NOT EXISTS enquiry_mode VARCHAR(20)
        CHECK (enquiry_mode IN ('AVAILABILITY_ONLY', 'NEGOTIATION'));
ALTER TABLE categories
    ADD COLUMN IF NOT EXISTS enquiry_mode VARCHAR(20)
        CHECK (enquiry_mode IN ('AVAILABILITY_ONLY', 'NEGOTIATION'));
ALTER TABLE sub_categories
    ADD COLUMN IF NOT EXISTS enquiry_mode VARCHAR(20)
        CHECK (enquiry_mode IN ('AVAILABILITY_ONLY', 'NEGOTIATION'));
