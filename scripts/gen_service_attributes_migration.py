#!/usr/bin/env python3
"""Builds migration 000088_service_attributes from the attribute sets below."""
import json, sys

YN = ["Yes", "No"]
def dd(name, opts): return {"name": name, "type": "dropdown", "opts": opts}
def num(name): return {"name": name, "type": "number"}
def txt(name): return {"name": name, "type": "text"}
def yn(name): return dd(name, YN)

DELIVERY = [num("Delivery radius (km)"), num("Delivery charge"), num("Minimum order amount"), yn("Cash on delivery")]
REPAIR_COMMON = [dd("Warranty on work", ["None", "7 days", "30 days", "90 days"]),
                 dd("Spare parts", ["Included", "Extra"]), yn("Emergency service")]
BEAUTY_COMMON = [dd("Serves", ["Women", "Men", "Everyone"]), txt("Products or brands used"), yn("Female staff available")]
HOME_COMMON = [txt("Service area"), yn("Brings own materials")]
PRO_COMMON = [dd("Consultation mode", ["In person", "Phone", "Video", "Any"]), num("Experience (years)")]
FOOD_COMMON = [dd("Veg or non-veg", ["Veg", "Non-veg", "Both"])]

SPEC = {
  # Beauty. Spa & Massage is deliberately left out.
  "Salon at Home": BEAUTY_COMMON + [dd("Travel charge", ["Free", "Fixed charge", "Per km"])],
  "Makeup Artist": BEAUTY_COMMON + [dd("Occasion", ["Bridal", "Party", "Photoshoot", "Any"]),
                    dd("Makeup type", ["Regular", "HD", "Airbrush"]), yn("Trial session"), yn("Hairstyling included")],
  "Manicure & Pedicure": BEAUTY_COMMON + [dd("Type", ["Basic", "Gel", "Spa"]), yn("Nail art included")],
  "Hair Care Services": BEAUTY_COMMON + [txt("Treatments offered")],
  "Skin Care Treatment": BEAUTY_COMMON + [dd("Treatment", ["Facial", "Clean-up", "Peel", "Other"]),
                    dd("Skin type", ["All", "Dry", "Oily", "Sensitive"])],
  # Repair. Inspection Fee, Fee per day, Fee per hour and Booking Fee already exist.
  "Plumbing Services": REPAIR_COMMON,
  "Carpentry Services": REPAIR_COMMON,
  "Electrical Repairs": REPAIR_COMMON + [yn("Licensed electrician")],
  "Appliance Repairs": REPAIR_COMMON + [txt("Appliances covered"), txt("Brands supported")],
  "Electronics works": REPAIR_COMMON + [txt("Devices covered"), yn("Same-day repair")],
  "Home Civil Work": REPAIR_COMMON + [txt("Work type"), num("Rate per sq ft"), yn("Material included")],
  # Home
  "AC & Cooler Service": HOME_COMMON + [dd("AC type", ["Split", "Window", "Cooler"]),
                    dd("Service type", ["Servicing", "Gas refill", "Installation"])],
  "Cleaning Services": HOME_COMMON + [dd("Home size", ["1 BHK", "2 BHK", "3 BHK", "4 BHK or more"]),
                    yn("Cleaning supplies included"), num("Rate per sq ft")],
  "Deep Home Cleaning": HOME_COMMON + [dd("Home size", ["1 BHK", "2 BHK", "3 BHK", "4 BHK or more"]),
                    yn("Cleaning supplies included"), num("Rate per sq ft")],
  "Pest Control": HOME_COMMON + [dd("Pest type", ["Cockroach", "Termite", "Bed bugs", "Rodents", "General"]),
                    dd("Treatment type", ["Spray", "Gel", "Fumigation"]), yn("Safe for kids and pets"),
                    dd("Guarantee period", ["None", "1 month", "3 months", "6 months", "1 year"])],
  "Water Tanker Service": [txt("Service area"), num("Tank capacity (litres)"),
                    dd("Water type", ["Drinking", "General"]), num("Delivery time (minutes)")],
  "Gas Cylinder Delivery": [txt("Service area"), num("Cylinder size (kg)"), dd("Gas type", ["LPG", "Commercial"])],
  # Professional
  "Photography Services": PRO_COMMON + [dd("Shoot type", ["Wedding", "Product", "Portrait", "Event"]),
                    num("Hours covered"), num("Edited photos delivered"), yn("Video included")],
  "Event Planning": PRO_COMMON + [dd("Event type", ["Wedding", "Birthday", "Corporate", "Other"]), num("Guest capacity")],
  "Digital Marketing": PRO_COMMON + [yn("First consultation free"), txt("Channels"), dd("Pricing type", ["Monthly", "One-time"])],
  "Financial Advisory": PRO_COMMON + [yn("First consultation free"), dd("Area", ["Tax", "Investment", "Insurance", "Loans"])],
  "Legal Consultation": PRO_COMMON + [yn("First consultation free"), txt("Practice area"), txt("Bar council number")],
  "Tutoring & Training": PRO_COMMON + [yn("First consultation free"), txt("Subjects"), txt("Class level"),
                    num("Batch size"), dd("Class mode", ["At home", "At centre", "Online"])],
  # Essentials
  "Car Washing": [dd("Vehicle type", ["Hatchback", "Sedan", "SUV", "Any"]), dd("Wash type", ["Exterior", "Full", "Foam"]),
                  yn("Doorstep service")],
  "Laundry Services": [dd("Laundry services", ["Wash", "Iron", "Dry clean", "All"]), yn("Pickup and delivery"),
                  dd("Pricing basis", ["Per piece", "Per kg", "Per load"])],
  "Courier & Logistics": [num("Distance range (km)"), num("Weight limit (kg)"),
                  dd("Vehicle type", ["Bike", "Auto", "Van", "Truck"]), yn("Same-day delivery")],
  "Document Services": [dd("Document type", ["Printing", "Xerox", "Notary", "Passport", "Other"]),
                  num("Turnaround time (hours)")],
  "Travel Ticketing": [dd("Travel mode", ["Bus", "Train", "Flight", "Any"]), num("Booking fee"), yn("Refund assistance")],
  "Stationery Supply": [yn("Bulk orders accepted"), yn("Delivery included"), num("Minimum order amount")],
  # Delivery (orders more than appointments, so only delivery terms)
  "Grocery Delivery": DELIVERY,
  "Medicine Delivery": DELIVERY + [yn("Prescription required"), yn("Open 24x7")],
  "Electronics Delivery": DELIVERY,
  "Furniture Delivery": DELIVERY,
  "Same-Day Delivery": DELIVERY,
  "Bulk Parcel Delivery": DELIVERY,
  # Food
  "Restaurant Delivery": DELIVERY + FOOD_COMMON,
  "Bakery Delivery": DELIVERY + [yn("Custom cakes"), yn("Eggless available"), num("Advance notice (hours)")],
  "Tiffin Services": DELIVERY + FOOD_COMMON + [dd("Meal types", ["Lunch", "Dinner", "Both"]), yn("Monthly plan available")],
  "Sweet Shop Delivery": DELIVERY + FOOD_COMMON,
  "Catering Services": FOOD_COMMON + [num("Minimum guests"), num("Maximum guests"), num("Price per plate")],
  "Cloud Kitchen Orders": DELIVERY + FOOD_COMMON,
}

for sub, attrs in SPEC.items():
    names = [a["name"] for a in attrs]
    assert len(names) == len(set(names)), (sub, names)
    for a in attrs:
        assert len(a["name"]) <= 50, a
        for o in a.get("opts", []): assert len(o) <= 50, o
assert "Spa & Massage" not in SPEC

spec = [{"sub": k, "attrs": v} for k, v in SPEC.items()]
js = json.dumps(spec, ensure_ascii=False, separators=(",", ":")).replace("'", "''")

up = f"""-- Attributes for services.
--
-- 1. booking_services.attributes holds what a seller filled in for a service,
--    as an ordered list of {{"name": ..., "value": ...}}. Existing rows get [].
-- 2. The attribute definitions for the Services department's sub-categories are
--    added to the SAME tables products already use (sub_type_attributes and
--    sub_type_attribute_options), so the product form and the service form read
--    one set. Anything that already exists for a sub-category (for example
--    Repair's Inspection Fee, Fee per day, Fee per hour, Booking Fee) is kept as
--    it is and never duplicated. Spa & Massage gets none.
--
-- Safe to run twice. A sub-category that is not found by name is skipped.
-- Rows added here carry the id prefixes sta_svcattr_ / stao_svcopt_, so the
-- down migration removes exactly these and nothing an admin created.
ALTER TABLE booking_services
    ADD COLUMN IF NOT EXISTS attributes JSONB NOT NULL DEFAULT '[]'::jsonb;

DO $$
DECLARE
    spec    jsonb := '{js}'::jsonb;
    s       jsonb;
    a       jsonb;
    o       text;
    sc_id   text;
    attr_id text;
    ai      int;
    oi      int;
BEGIN
    FOR s IN SELECT * FROM jsonb_array_elements(spec) LOOP
        sc_id := NULL;
        SELECT sc.id INTO sc_id
        FROM sub_categories sc
        JOIN departments d ON d.id = sc.department_id
        WHERE LOWER(TRIM(d.name)) = 'services'
          AND LOWER(TRIM(sc.name)) = LOWER(TRIM(s->>'sub'))
        LIMIT 1;
        IF sc_id IS NULL THEN
            RAISE NOTICE 'service attributes: sub-category "%" not found, skipped', s->>'sub';
            CONTINUE;
        END IF;

        SELECT COALESCE(MAX(sort_order), 0) INTO ai
        FROM sub_type_attributes WHERE sub_category_id = sc_id;

        FOR a IN SELECT * FROM jsonb_array_elements(s->'attrs') LOOP
            IF EXISTS (
                SELECT 1 FROM sub_type_attributes
                WHERE sub_category_id = sc_id
                  AND LOWER(TRIM(field_name)) = LOWER(TRIM(a->>'name'))
            ) THEN
                CONTINUE;
            END IF;
            ai := ai + 1;
            attr_id := 'sta_svcattr_' || substr(md5(random()::text || clock_timestamp()::text || sc_id || (a->>'name')), 1, 16);
            INSERT INTO sub_type_attributes (id, sub_category_id, field_name, field_type, is_required, sort_order)
            VALUES (attr_id, sc_id, a->>'name', a->>'type', FALSE, ai);

            oi := 0;
            IF a ? 'opts' THEN
                FOR o IN SELECT jsonb_array_elements_text(a->'opts') LOOP
                    oi := oi + 1;
                    INSERT INTO sub_type_attribute_options (id, sub_type_attribute_id, option_value, sort_order)
                    VALUES ('stao_svcopt_' || substr(md5(random()::text || clock_timestamp()::text || attr_id || o), 1, 16),
                            attr_id, o, oi);
                END LOOP;
            END IF;
        END LOOP;
    END LOOP;
END $$;
"""
down = """-- Removes only what the up migration added. Values sellers entered are dropped
-- with the column; attributes an admin created by hand are left alone.
DELETE FROM sub_type_attribute_options WHERE id LIKE 'stao\\_svcopt\\_%' ESCAPE '\\';
DELETE FROM sub_type_attributes WHERE id LIKE 'sta\\_svcattr\\_%' ESCAPE '\\';
ALTER TABLE booking_services DROP COLUMN IF EXISTS attributes;
"""
open(sys.argv[1] + "/000088_service_attributes.up.sql", "w").write(up)
open(sys.argv[1] + "/000088_service_attributes.down.sql", "w").write(down)
print(len(SPEC), "sub-categories,", sum(len(v) for v in SPEC.values()), "attributes, up.sql", len(up), "bytes")
