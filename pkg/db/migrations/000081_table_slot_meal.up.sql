-- Which meal (breakfast, lunch, dinner) each slot belongs to, taken from the
-- restaurant's own slot windows, so customers see only the meal they chose.
ALTER TABLE table_slot_inventory ADD COLUMN IF NOT EXISTS meal_period VARCHAR(20) NOT NULL DEFAULT '';

-- Windows saved before sellers could choose a meal were all stored as
-- "dinner". Label them by the hour they start, as the customer page always did.
UPDATE table_slot_templates SET meal_period = CASE
    WHEN EXTRACT(HOUR FROM start_time) < 11 THEN 'breakfast'
    WHEN EXTRACT(HOUR FROM start_time) < 16 THEN 'lunch'
    ELSE 'dinner' END
WHERE meal_period = 'dinner';

UPDATE table_slot_inventory SET meal_period = CASE
    WHEN EXTRACT(HOUR FROM slot_time) < 11 THEN 'breakfast'
    WHEN EXTRACT(HOUR FROM slot_time) < 16 THEN 'lunch'
    ELSE 'dinner' END
WHERE meal_period = '';
