#!/usr/bin/env python3
"""Builds migration 000095_service_attributes_remaining.

Adds attributes (the questions a seller answers about a service) to every
Services sub-category that still has none: the categories migration 89 left
alone (Tour & Travel, Solar & Battries, Eye, Services & SIMs, Home Decor) and
the categories migration 91 created (Photography, Halwai, Catering, Painting,
Tailor, Clinic & Healthcare). Written for service shops in tier 1 and tier 2
Indian cities.

Not touched: Delivery (it has its own questions, and delivery is out of scope
here), Spa & Massage (kept without questions, as decided earlier), Restaurant /
Restaurant (table booking), and Sun Glasses / Women Sunglasses (products).

A sub-category that already has any attribute is skipped entirely, so nothing
the admin or an earlier migration added is changed or duplicated.

Usage: python3 scripts/gen_service_attributes_migration_95.py pkg/db/migrations
"""
import json, sys

YN = ["Yes", "No"]
def dd(name, opts): return {"name": name, "type": "dropdown", "opts": opts}
def num(name): return {"name": name, "type": "number"}
def txt(name): return {"name": name, "type": "text"}
def yn(name): return dd(name, YN)

AREA = txt("Areas served")
EXP = num("Experience (years)")
GST = yn("GST invoice available")
SITE = yn("Free site visit")

# Tour & Travel
CAR = [dd("Trip type", ["Local", "Outstation", "Airport transfer", "All"]),
       num("Seating capacity"), dd("Fuel type", ["Petrol", "Diesel", "CNG", "Electric"]),
       yn("AC vehicle"), num("Rate per km"), yn("Tolls and parking included"),
       yn("Driver allowance included"), AREA]
GROUP = [num("Seating capacity"), yn("AC vehicle"),
         dd("Seat type", ["Pushback", "Sleeper", "Regular"]), num("Rate per km"),
         yn("Tolls and parking included"), yn("Music system"), AREA]

# Solar & Battries
WARRANTY_SHORT = ["1 year", "2 years", "3 years", "5 years"]
INVERTER = [txt("Brands"), txt("Capacity range (VA)"), yn("Installation included"),
            dd("Warranty", WARRANTY_SHORT), yn("Annual maintenance available"), AREA]
BATTERY = [txt("Brands"), dd("Battery type", ["Tubular", "Flat plate", "Lithium", "Any"]),
           yn("Old battery exchange"), dd("Warranty", WARRANTY_SHORT), yn("Free installation")]

# Services & SIMs (operator stores)
SIM = [yn("New SIM"), yn("Port your number (MNP)"), yn("Postpaid connection"),
       yn("Broadband or fiber"), yn("Recharge and bill payment"), yn("eSIM help")]

# Photography (category from migration 91)
PHOTO = [EXP, AREA, yn("Travels to other cities"), num("Team size"),
         dd("You receive", ["Soft copies", "Printed album", "Both"]), num("Advance booking (days)")]

# Halwai
HALWAI = [dd("Food type", ["Pure veg", "Veg and non-veg"]), yn("Jain food available"),
          num("Minimum guests"), num("Maximum guests"), yn("Own utensils and staff"),
          txt("Speciality dishes"), num("Advance booking (days)")]

# Catering
CATER = [dd("Veg or non-veg", ["Veg", "Non-veg", "Both"]), yn("Jain food available"),
         dd("Cuisine", ["North Indian", "South Indian", "Chinese", "Multi-cuisine"]),
         num("Minimum guests"), num("Maximum guests"), num("Price per plate"),
         yn("Serving staff included"), yn("Crockery and setup included")]

# Painting
PAINT = [dd("Paint brands", ["Asian Paints", "Berger", "Nerolac", "Dulux", "Any"]),
         dd("Pricing basis", ["Per sq ft", "Per room", "Lump sum"]), num("Rate per sq ft"),
         yn("Material included"), SITE,
         dd("Warranty on work", ["None", "1 year", "2 years", "5 years"]),
         yn("Furniture covering and cleanup")]

# Tailor
TAILOR = [yn("Measurement at home"), num("Stitching time (days)"), yn("Urgent stitching"),
          yn("Fabric available"), yn("Alteration service")]

# Clinic & Healthcare
DOCTOR = [txt("Doctor qualification"), EXP, num("Consultation fee"),
          dd("Consultation mode", ["In clinic", "Video", "Phone", "Any"]),
          yn("Home visit available"), txt("Languages spoken")]

# (category, sub-category) as stored in the live catalog, or as migration 91
# creates them. Matched case-insensitively inside the department "Services".
SPEC = [
  ("Professional", "Home Decor", [dd("Work type", ["Interior design", "Curtains & blinds", "Wallpaper",
      "Festive decoration", "All"]), SITE, yn("3D design provided"), EXP, AREA]),

  ("Tour & Travel", "Sedan & Hatchback", CAR),
  ("Tour & Travel", "SUV & MPV", CAR),
  ("Tour & Travel", "Luxury Vehicles", CAR + [yn("Wedding decoration available")]),
  ("Tour & Travel", "Tempo Travellers", GROUP),
  ("Tour & Travel", "Tourist Buses", GROUP),
  ("Tour & Travel", "Adventure", [dd("Activity", ["Trekking", "Camping", "Rafting", "Paragliding", "Other"]),
      num("Group size limit"), yn("Guide included"), yn("Meals included"),
      yn("Equipment provided"), num("Minimum age")]),

  ("Solar & Battries", "Solar Plates", [dd("Panel type", ["Mono PERC", "Polycrystalline", "Bifacial", "Any"]),
      txt("System sizes offered (kW)"), yn("PM Surya Ghar subsidy help"), yn("Net metering help"),
      dd("Panel warranty", ["10 years", "25 years", "30 years"]), yn("Installation included"), SITE, AREA]),
  ("Solar & Battries", "Hybrid Inverter", INVERTER),
  ("Solar & Battries", "Off-Grid Inverter", INVERTER),
  ("Solar & Battries", "Single Inverter", INVERTER),
  ("Solar & Battries", "Micro Inverter", INVERTER),
  ("Solar & Battries", "Battery", BATTERY + [AREA]),
  ("Solar & Battries", "Vehicle Battery", [dd("Vehicle type", ["Two-wheeler", "Car", "Commercial", "All"])]
      + BATTERY + [yn("Doorstep fitting")]),

  ("Eye", "Testing Labs", [dd("Tested by", ["Optometrist", "Ophthalmologist", "Computerised test"]),
      num("Eye test fee"), yn("Contact lens fitting"), yn("Home visit available")]),
  ("Eye", "Spectacles", [txt("Frame brands"), dd("Lens types", ["Single vision", "Bifocal", "Progressive", "All"]),
      yn("Same-day spectacles"), yn("Free eye test with purchase"), yn("Repair service")]),

  ("Services & SIMs", "Airtel", SIM),
  ("Services & SIMs", "BSNL", SIM),
  ("Services & SIMs", "Jio", SIM),
  ("Services & SIMs", "Vodafone", SIM),

  ("Photography", "Wedding Photography", PHOTO + [dd("Coverage", ["Half day", "Full day", "Multi-day"]),
      yn("Candid photography"), yn("Drone included"), yn("Pre-wedding shoot")]),
  ("Photography", "Event Photography", PHOTO + [num("Hours covered"), yn("Same-day edits")]),
  ("Photography", "Portrait & Studio", PHOTO + [yn("Studio available"), yn("Instant passport photos"),
      yn("Outdoor shoot")]),
  ("Photography", "Product & Commercial", PHOTO + [yn("Studio available"),
      dd("Images for", ["Online marketplaces", "Social media", "Website", "All"])]),
  ("Photography", "Videography & Drone", PHOTO + [dd("Video type", ["Wedding film", "Reels", "Corporate", "All"]),
      yn("Licensed drone pilot"), num("Final video length (min)")]),

  ("Halwai", "Wedding Halwai", HALWAI),
  ("Halwai", "Function Halwai", HALWAI),
  ("Halwai", "Sweets Order", [dd("Made with", ["Desi ghee", "Refined oil", "Both"]), num("Minimum order (kg)"),
      yn("Sugar-free options"), yn("Custom gift boxes"), num("Advance booking (days)")]),
  ("Halwai", "Live Counters", [txt("Counters offered"), num("Minimum guests"), yn("Staff included"),
      num("Price per counter"), num("Advance booking (days)")]),

  ("Catering", "Wedding Catering", CATER + [yn("Tasting session")]),
  ("Catering", "Party Catering", CATER),
  ("Catering", "Corporate Catering", CATER + [yn("Daily meal subscription"), GST]),
  ("Catering", "Outdoor & Bhandara", CATER + [yn("Tent and seating arranged")]),

  ("Painting", "Interior Painting", PAINT + [yn("Texture or design work")]),
  ("Painting", "Exterior Painting", PAINT + [yn("High-rise work (scaffolding)")]),
  ("Painting", "Wood & Metal Polish", [dd("Polish type", ["Melamine", "PU", "Duco", "Enamel paint", "Any"]),
      dd("Pricing basis", ["Per sq ft", "Per item", "Lump sum"]), yn("Material included"), SITE,
      dd("Warranty on work", ["None", "1 year", "2 years"])]),
  ("Painting", "Waterproofing", [dd("Method", ["Chemical coating", "Membrane", "Injection grouting", "Any"]),
      num("Rate per sq ft"), yn("Material included"), SITE,
      dd("Warranty on work", ["1 year", "2 years", "5 years", "10 years"])]),

  ("Tailor", "Ladies Tailor", TAILOR + [yn("Female tailor available"), yn("Embroidery or handwork")]),
  ("Tailor", "Gents Tailor", TAILOR + [dd("Fit style", ["Regular", "Slim", "Custom"])]),
  ("Tailor", "Bridal & Designer", TAILOR + [yn("Embroidery or handwork"), yn("Trial fitting"),
      yn("Designer consultation")]),
  ("Tailor", "Uniform & Bulk", [num("Minimum order (pieces)"), num("Stitching time (days)"),
      yn("Logo embroidery"), yn("Fabric available"), GST]),

  ("Clinic & Healthcare", "General Physician", DOCTOR),
  ("Clinic & Healthcare", "Dentist", DOCTOR + [txt("Treatments offered")]),
  ("Clinic & Healthcare", "Child Specialist", DOCTOR + [yn("Vaccination available")]),
  ("Clinic & Healthcare", "Skin Specialist", DOCTOR + [txt("Treatments offered")]),
  ("Clinic & Healthcare", "Physiotherapy", DOCTOR + [num("Session length (min)")]),
  ("Clinic & Healthcare", "Pathology Lab", [txt("Tests offered"), yn("Home sample collection"),
      dd("Reports in", ["Same day", "Next day", "2-3 days"]), yn("NABL accredited"),
      yn("Online reports"), AREA]),
]

seen = set()
for cat, sub, attrs in SPEC:
    assert cat.lower() != "delivery", "Delivery is out of scope"
    assert not sub.lower().startswith("spa"), "Spa & Massage keeps no questions"
    assert (cat.lower(), sub.lower()) not in seen, (cat, sub); seen.add((cat.lower(), sub.lower()))
    names = [a["name"] for a in attrs]
    assert len(names) == len(set(n.lower() for n in names)), (sub, names)
    for a in attrs:
        assert len(a["name"]) <= 50, a
        assert "deliver" not in a["name"].lower(), a
        for o in a.get("opts", []):
            assert len(o) <= 50, o

spec = [{"cat": c, "sub": s, "attrs": a} for c, s, a in SPEC]
js = json.dumps(spec, ensure_ascii=False, separators=(",", ":")).replace("'", "''")

up = f"""-- Service attributes for the Services sub-categories that still have none.
--
-- Generated by scripts/gen_service_attributes_migration_95.py. Covers the
-- categories migration 89 left alone (Tour & Travel, Solar & Battries, Eye,
-- Services & SIMs, Home Decor) and the ones migration 91 created (Photography,
-- Halwai, Catering, Painting, Tailor, Clinic & Healthcare), with questions
-- written for service shops in tier 1 and tier 2 cities. All are optional.
--
-- Not touched: Delivery, Spa & Massage, Restaurant / Restaurant (table
-- booking), Sun Glasses and Women Sunglasses.
--
-- Matching is by (category, sub-category) name, case-insensitive, inside the
-- department named Services. A sub-category that already has ANY attribute is
-- skipped, so nothing existing is changed or duplicated. A pair that is not
-- found is skipped with a NOTICE. Safe to run twice. Rows added here carry the
-- id prefixes sta_svcat3_ / stao_svcop3_ so the down migration removes exactly
-- these.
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
        IF EXISTS (SELECT 1 FROM sub_type_attributes WHERE sub_category_id = sc_id) THEN
            RAISE NOTICE 'service attributes: "% / %" already has attributes, skipped', s->>'cat', s->>'sub';
            CONTINUE;
        END IF;

        ai := 0;
        FOR a IN SELECT * FROM jsonb_array_elements(s->'attrs') LOOP
            ai := ai + 1;
            attr_id := 'sta_svcat3_' || substr(md5(random()::text || clock_timestamp()::text || sc_id || (a->>'name')), 1, 16);
            INSERT INTO sub_type_attributes (id, sub_category_id, field_name, field_type, is_required, sort_order)
            VALUES (attr_id, sc_id, a->>'name', a->>'type', FALSE, ai);

            oi := 0;
            IF a ? 'opts' THEN
                FOR o IN SELECT jsonb_array_elements_text(a->'opts') LOOP
                    oi := oi + 1;
                    INSERT INTO sub_type_attribute_options (id, sub_type_attribute_id, option_value, sort_order)
                    VALUES ('stao_svcop3_' || substr(md5(random()::text || clock_timestamp()::text || attr_id || o), 1, 16),
                            attr_id, o, oi);
                END LOOP;
            END IF;
        END LOOP;
    END LOOP;
END $$;
"""
down = """-- Removes only what the up migration added (ids start sta_svcat3_ / stao_svcop3_).
DELETE FROM sub_type_attribute_options WHERE id LIKE 'stao\\_svcop3\\_%' ESCAPE '\\';
DELETE FROM sub_type_attributes WHERE id LIKE 'sta\\_svcat3\\_%' ESCAPE '\\';
"""
open(sys.argv[1] + "/000095_service_attributes_remaining.up.sql", "w").write(up)
open(sys.argv[1] + "/000095_service_attributes_remaining.down.sql", "w").write(down)
print(len(SPEC), "sub-categories,", sum(len(a) for _, _, a in SPEC), "attributes")
