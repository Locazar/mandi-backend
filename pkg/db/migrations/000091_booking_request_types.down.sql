-- Removes only what 000091 added.
DROP TABLE IF EXISTS booking_shop_request_types;
DROP TABLE IF EXISTS booking_request_types;

-- New sub-categories and categories (ids scat_bk91_ / cat_bk91_). One that a
-- seller has already used (a product, service or attribute points to it) is
-- kept, with a NOTICE, rather than failing the rollback or losing data.
DO $$
DECLARE
    r record;
BEGIN
    FOR r IN SELECT id, name FROM sub_categories WHERE id LIKE 'scat\_bk91\_%' ESCAPE '\' LOOP
        BEGIN
            DELETE FROM sub_categories WHERE id = r.id;
        EXCEPTION WHEN foreign_key_violation THEN
            RAISE NOTICE 'sub-category "%" (%) is in use, kept', r.name, r.id;
        END;
    END LOOP;
    FOR r IN SELECT id, name FROM categories WHERE id LIKE 'cat\_bk91\_%' ESCAPE '\' LOOP
        BEGIN
            DELETE FROM categories WHERE id = r.id;
        EXCEPTION WHEN foreign_key_violation THEN
            RAISE NOTICE 'category "%" (%) is in use, kept', r.name, r.id;
        END;
    END LOOP;
END $$;
