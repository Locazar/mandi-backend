-- A subscription plan now gives the restaurant table features (table booking,
-- billing, guest reviews, walk-in seat reserve) only to restaurants: shops
-- with the RESTAURANT appointment type. Nothing a working restaurant uses may
-- switch off at deploy, so every shop that already took a table booking while
-- getting table booking from its plan (no admin choice for the shop) gets the
-- RESTAURANT type now. Additive only; an admin can remove it afterwards.
INSERT INTO booking_shop_types (shop_id, type_key, updated_by)
SELECT DISTINCT sd.id, 'RESTAURANT', 'migration-000096-plan-restaurants'
FROM shop_details sd
JOIN user_subscriptions us ON us.user_id = sd.admin_id
     AND us.is_active AND us.start_date <= NOW() AND us.end_date > NOW()
JOIN plan_feature_entitlements pf ON pf.plan_id = us.plan_id
     AND pf.feature_key = 'table_booking'
WHERE NOT EXISTS (
        SELECT 1 FROM shop_feature_overrides o
        WHERE o.shop_id = sd.id AND o.feature_key = 'table_booking')
  AND EXISTS (SELECT 1 FROM table_bookings tb WHERE tb.shop_id = sd.id)
ON CONFLICT (shop_id, type_key) DO NOTHING;
