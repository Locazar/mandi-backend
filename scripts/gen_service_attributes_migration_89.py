#!/usr/bin/env python3
"""Builds migration 000089_service_attributes_live_names.

Migration 88 matched sub-categories by the seed file's names, but the live
catalog uses different names (Hair Care, not Hair Care Services). This one
matches on the live (category, sub-category) pair, case-insensitively, and adds
only the questions a sub-category does not already have.
"""
import json, sys

YN = ["Yes", "No"]
def dd(name, opts): return {"name": name, "type": "dropdown", "opts": opts}
def num(name): return {"name": name, "type": "number"}
def txt(name): return {"name": name, "type": "text"}
def yn(name): return dd(name, YN)

DELIVERY = [num("Delivery radius (km)"), num("Delivery charge"), num("Minimum order amount"), yn("Cash on delivery")]
REPAIR = [dd("Warranty on work", ["None", "7 days", "30 days", "90 days"]),
          dd("Spare parts", ["Included", "Extra"]), yn("Emergency service")]
BEAUTY = [dd("Serves", ["Women", "Men", "Everyone"]), txt("Products or brands used"), yn("Female staff available")]
HOME = [txt("Service area"), yn("Brings own materials")]
PRO = [dd("Consultation mode", ["In person", "Phone", "Video", "Any"]), num("Experience (years)")]
HOME_SIZE = [dd("Home size", ["1 BHK", "2 BHK", "3 BHK", "4 BHK or more"]),
             yn("Cleaning supplies included"), num("Rate per sq ft")]

# (category, sub-category) exactly as they appear in the live catalog.
# Spa & Massage is deliberately absent. Eye, Services & SIMs, Solar & Battries,
# Tour & Travel, Restaurant and Home Decor are not touched.
SPEC = [
  # Beauty
  ("Beauty", "Hair Care", BEAUTY + [txt("Treatments offered")]),
  ("Beauty", "Makeup", BEAUTY + [dd("Occasion", ["Bridal", "Party", "Photoshoot", "Any"]),
      dd("Makeup type", ["Regular", "HD", "Airbrush"]), yn("Trial session"), yn("Hairstyling included")]),
  ("Beauty", "Manicure & Pedicure", BEAUTY + [dd("Type", ["Basic", "Gel", "Spa"]), yn("Nail art included")]),
  ("Beauty", "Salon", BEAUTY + [yn("Home visit available"), dd("Travel charge", ["Free", "Fixed charge", "Per km", "Not applicable"])]),
  ("Beauty", "Skin Care", BEAUTY + [dd("Treatment", ["Facial", "Clean-up", "Peel", "Other"]),
      dd("Skin type", ["All", "Dry", "Oily", "Sensitive"])]),
  # Repair
  ("Repair", "Appliance", REPAIR + [txt("Appliances covered"), txt("Brands supported")]),
  ("Repair", "Carpentry", REPAIR),
  ("Repair", "Electrical", REPAIR + [yn("Licensed electrician")]),
  ("Repair", "Electronics", REPAIR + [txt("Devices covered"), yn("Same-day repair")]),
  ("Repair", "Home Civil", REPAIR + [txt("Work type"), num("Rate per sq ft"), yn("Material included")]),
  ("Repair", "Plumbing", REPAIR),
  ("Repair", "Automobile", REPAIR + [dd("Vehicle type", ["Two-wheeler", "Car", "Both"])]),
  ("Repair", "Bicycle", REPAIR),
  # Home
  ("Home", "AC & Cooler", HOME + [dd("AC type", ["Split", "Window", "Cooler"]),
      dd("Service type", ["Servicing", "Gas refill", "Installation"])]),
  ("Home", "Cleaning", HOME + HOME_SIZE),
  ("Home", "Deep Cleaning", HOME + HOME_SIZE),
  ("Home", "Pest Control", HOME + [dd("Pest type", ["Cockroach", "Termite", "Bed bugs", "Rodents", "General"]),
      dd("Treatment type", ["Spray", "Gel", "Fumigation"]), yn("Safe for kids and pets"),
      dd("Guarantee period", ["None", "1 month", "3 months", "6 months", "1 year"])]),
  ("Home", "Water tanker", [txt("Service area"), num("Tank capacity (litres)"),
      dd("Water type", ["Drinking", "General"]), num("Delivery time (minutes)")]),
  ("Home", "Gas Cylinder", [txt("Service area"), num("Cylinder size (kg)"), dd("Gas type", ["LPG", "Commercial"])]),
  # Professional
  ("Professional", "Photography", PRO + [dd("Shoot type", ["Wedding", "Product", "Portrait", "Event"]),
      num("Hours covered"), num("Edited photos delivered"), yn("Video included")]),
  ("Professional", "Event Planning", PRO + [dd("Event type", ["Wedding", "Birthday", "Corporate", "Other"]), num("Guest capacity")]),
  ("Professional", "Digital Marketing", PRO + [yn("First consultation free"), txt("Channels"), dd("Pricing type", ["Monthly", "One-time"])]),
  ("Professional", "Financial", PRO + [yn("First consultation free"), dd("Area", ["Tax", "Investment", "Insurance", "Loans"])]),
  ("Professional", "Legal Consultation", PRO + [yn("First consultation free"), txt("Practice area"), txt("Bar council number")]),
  ("Professional", "Tutoring & Training", PRO + [yn("First consultation free"), txt("Subjects"), txt("Class level"),
      num("Batch size"), dd("Class mode", ["At home", "At centre", "Online"])]),
  # Essentials
  ("Essentials", "Car Washing", [dd("Vehicle type", ["Hatchback", "Sedan", "SUV", "Any"]),
      dd("Wash type", ["Exterior", "Full", "Foam"]), yn("Doorstep service")]),
  ("Essentials", "Courier & Logistics", [num("Distance range (km)"), num("Weight limit (kg)"),
      dd("Vehicle type", ["Bike", "Auto", "Van", "Truck"]), yn("Same-day delivery")]),
  ("Essentials", "Laundry", [dd("Laundry services", ["Wash", "Iron", "Dry clean", "All"]), yn("Pickup and delivery"),
      dd("Pricing basis", ["Per piece", "Per kg", "Per load"])]),
  ("Essentials", "Office", [yn("Bulk orders accepted"), yn("Delivery included"), num("Minimum order amount")]),
  ("Essentials", "Stationery", [yn("Bulk orders accepted"), yn("Delivery included"), num("Minimum order amount")]),
  ("Essentials", "Travel", [dd("Travel mode", ["Bus", "Train", "Flight", "Any"]), num("Booking fee"), yn("Refund assistance")]),
  # Delivery
  ("Delivery", "Bulk Parcel", DELIVERY),
  ("Delivery", "Electronics", DELIVERY),
  ("Delivery", "Furniture", DELIVERY),
  ("Delivery", "Grocery", DELIVERY),
  ("Delivery", "Medicine", DELIVERY + [yn("Prescription required"), yn("Open 24x7")]),
  ("Delivery", "Same-Day", DELIVERY),
  # Restaurant (the table-booking Restaurant itself is left alone)
  ("Restaurant", "Bakery", DELIVERY + [yn("Custom cakes"), yn("Eggless available"), num("Advance notice (hours)")]),
  ("Restaurant", "Sweet Shop", DELIVERY + [dd("Veg or non-veg", ["Veg", "Non-veg", "Both"])]),
  ("Restaurant", "Tiffin Services", DELIVERY + [dd("Veg or non-veg", ["Veg", "Non-veg", "Both"]),
      dd("Meal types", ["Lunch", "Dinner", "Both"]), yn("Monthly plan available")]),
  ("Restaurant", "Catering Services", [dd("Veg or non-veg", ["Veg", "Non-veg", "Both"]), num("Minimum guests"),
      num("Maximum guests"), num("Price per plate")]),
  ("Restaurant", "Cloud Kitchen Orders", DELIVERY + [dd("Veg or non-veg", ["Veg", "Non-veg", "Both"])]),
]

seen = set()
for cat, sub, attrs in SPEC:
    assert (cat.lower(), sub.lower()) not in seen, (cat, sub); seen.add((cat.lower(), sub.lower()))
    names = [a["name"] for a in attrs]
    assert len(names) == len(set(names)), (sub, names)
    for a in attrs:
        assert len(a["name"]) <= 50, a
        for o in a.get("opts", []): assert len(o) <= 50, o
assert not any(sub.lower().startswith("spa") for _, sub, _ in SPEC)

spec = [{"cat": c, "sub": s, "attrs": a} for c, s, a in SPEC]
js = json.dumps(spec, ensure_ascii=False, separators=(",", ":")).replace("'", "''")

up = f"""-- Service attributes, matched to the LIVE catalog names.
--
-- Migration 000088 looked for the seed file's names (for example "Hair Care
-- Services"), but the live catalog says "Hair Care", so it matched only a few.
-- This one matches the live (category, sub-category) pair, case-insensitively,
-- inside the department named Services, and adds only the questions a
-- sub-category does not already have (compared by name), so nothing is
-- duplicated and nothing existing is changed.
--
-- Left alone on purpose: Spa & Massage (no questions), and the Eye, Services &
-- SIMs, Solar & Battries, Tour & Travel, Home Decor and Restaurant (table
-- booking) sub-categories.
--
-- Safe to run twice. A pair that is not found is skipped. Rows added here carry
-- the id prefixes sta_svcat2_ / stao_svcop2_ so the down migration removes
-- exactly these.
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
        JOIN categories  c ON c.id = sc.category_id
        WHERE LOWER(TRIM(d.name)) = 'services'
          AND LOWER(TRIM(c.name))  = LOWER(TRIM(s->>'cat'))
          AND LOWER(TRIM(sc.name)) = LOWER(TRIM(s->>'sub'))
        ORDER BY sc.id
        LIMIT 1;
        IF sc_id IS NULL THEN
            RAISE NOTICE 'service attributes: "% / %" not found, skipped', s->>'cat', s->>'sub';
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
            attr_id := 'sta_svcat2_' || substr(md5(random()::text || clock_timestamp()::text || sc_id || (a->>'name')), 1, 16);
            INSERT INTO sub_type_attributes (id, sub_category_id, field_name, field_type, is_required, sort_order)
            VALUES (attr_id, sc_id, a->>'name', a->>'type', FALSE, ai);

            oi := 0;
            IF a ? 'opts' THEN
                FOR o IN SELECT jsonb_array_elements_text(a->'opts') LOOP
                    oi := oi + 1;
                    INSERT INTO sub_type_attribute_options (id, sub_type_attribute_id, option_value, sort_order)
                    VALUES ('stao_svcop2_' || substr(md5(random()::text || clock_timestamp()::text || attr_id || o), 1, 16),
                            attr_id, o, oi);
                END LOOP;
            END IF;
        END LOOP;
    END LOOP;
END $$;
"""
down = """-- Removes only what the up migration added (ids start sta_svcat2_ / stao_svcop2_).
DELETE FROM sub_type_attribute_options WHERE id LIKE 'stao\\_svcop2\\_%' ESCAPE '\\';
DELETE FROM sub_type_attributes WHERE id LIKE 'sta\\_svcat2\\_%' ESCAPE '\\';
"""
open(sys.argv[1] + "/000089_service_attributes_live_names.up.sql", "w").write(up)
open(sys.argv[1] + "/000089_service_attributes_live_names.down.sql", "w").write(down)
print(len(SPEC), "sub-categories,", sum(len(a) for _, _, a in SPEC), "attributes (before skipping existing)")
