-- Removes only what the up migration added. Values sellers entered are dropped
-- with the column; attributes an admin created by hand are left alone.
DELETE FROM sub_type_attribute_options WHERE id LIKE 'stao\_svcopt\_%' ESCAPE '\';
DELETE FROM sub_type_attributes WHERE id LIKE 'sta\_svcattr\_%' ESCAPE '\';
ALTER TABLE booking_services DROP COLUMN IF EXISTS attributes;
