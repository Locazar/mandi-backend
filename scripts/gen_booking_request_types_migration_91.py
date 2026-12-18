#!/usr/bin/env python3
"""Builds migration 000091_booking_request_types.

Adds the new Services categories (Photography, Halwai, Catering, Painting,
Tailor, Clinic & Healthcare) and the booking types a customer can choose when
sending a booking request, for every bookable Services sub-category.

Usage: python3 scripts/gen_booking_request_types_migration_91.py > \
         pkg/db/migrations/000091_booking_request_types.up.sql
"""
import json

# Added automatically, last, to every sub-category that has booking types.
OTHER = "Other (describe the work)"

PHOTO_ALL = ["Wedding coverage", "Pre-wedding / engagement shoot", "Event coverage",
             "Portrait shoot", "Product shoot", "Video or drone"]
CATERING_ALL = ["Wedding catering", "Party catering", "Corporate catering", "Bhandara", "Live counters"]
CAR_TRIPS = ["One-way trip", "Round trip", "Local hourly hire", "Outstation multi-day", "Wedding car"]
GROUP_TRIPS = ["Group tour", "Wedding guest transport", "Pilgrimage trip"]
INVERTER = ["Site survey", "Installation", "Servicing"]
BATTERY = ["Replacement at home", "Battery check"]

# (category, create_if_missing, [(sub-category, create_if_missing, [types])])
# Names are matched case-insensitively. Anything not found and not marked
# create is skipped with a NOTICE.
SPEC = [
    ("Photography", True, [
        ("Wedding Photography", True, ["Full wedding coverage", "Pre-wedding / engagement shoot",
                                       "Haldi, Mehendi or Sangeet", "Reception"]),
        ("Event Photography", True, ["Birthday party", "Corporate event", "Religious function"]),
        ("Portrait & Studio", True, ["Passport photo", "Family portrait", "Baby or maternity shoot"]),
        ("Product & Commercial", True, ["Product shoot", "Shop or restaurant shoot"]),
        ("Videography & Drone", True, ["Wedding film", "Drone coverage", "Reels / short video"]),
    ]),
    ("Halwai", True, [
        ("Wedding Halwai", True, ["Wedding feast cooking", "Wedding sweets"]),
        ("Function Halwai", True, ["Birthday or puja", "Bhandara / langar", "Kitty party"]),
        ("Sweets Order", True, ["Bulk sweets", "Festival sweet boxes"]),
        ("Live Counters", True, ["Jalebi / sweets counter", "Chaat counter", "Snacks counter"]),
    ]),
    ("Catering", True, [
        ("Wedding Catering", True, ["Veg buffet", "Non-veg buffet", "Full wedding package"]),
        ("Party Catering", True, ["Birthday", "Anniversary", "House party"]),
        ("Corporate Catering", True, ["Office lunch", "Office event", "Daily meal boxes"]),
        ("Outdoor & Bhandara", True, ["Bhandara", "Religious event", "Large outdoor event"]),
    ]),
    ("Painting", True, [
        ("Interior Painting", True, ["Full house", "Single room", "Texture or design wall"]),
        ("Exterior Painting", True, ["Building exterior", "Boundary wall"]),
        ("Wood & Metal Polish", True, ["Furniture polish", "Doors and windows", "Grill and gate painting"]),
        ("Waterproofing", True, ["Roof", "Bathroom", "Wall dampness"]),
    ]),
    ("Tailor", True, [
        ("Ladies Tailor", True, ["Blouse stitching", "Suit / salwar", "Lehenga", "Alteration"]),
        ("Gents Tailor", True, ["Shirt and trousers", "Suit or blazer", "Kurta pyjama", "Alteration"]),
        ("Bridal & Designer", True, ["Bridal lehenga", "Sherwani", "Designer outfit"]),
        ("Uniform & Bulk", True, ["School uniform", "Corporate uniform"]),
    ]),
    # Appointment service (Phase 5): categories only, no request types here.
    ("Clinic & Healthcare", True, [
        ("General Physician", True, []),
        ("Dentist", True, []),
        ("Child Specialist", True, []),
        ("Skin Specialist", True, []),
        ("Physiotherapy", True, []),
        ("Pathology Lab", True, []),
    ]),

    # ---- Existing live categories: types only, never created. ----
    ("Home", False, [
        ("AC & Cooler", False, ["AC servicing", "Installation or uninstallation", "Gas refill",
                                "Cooler repair", "Annual maintenance"]),
        ("Cleaning", False, ["Home cleaning", "Kitchen", "Bathroom", "Sofa or carpet", "Office cleaning"]),
        ("Deep Cleaning", False, ["Full house", "Move-in / move-out", "After construction", "Water tank cleaning"]),
        ("Pest Control", False, ["General pests", "Termite", "Bed bugs", "Rodents", "Annual contract"]),
        ("Water tanker", False, ["One-time delivery", "Regular supply", "Event or construction supply"]),
        ("Gas Cylinder", False, ["New connection", "Refill delivery", "Commercial cylinder", "Stove or pipe check"]),
    ]),
    ("Repair", False, [
        ("Carpentry", False, ["Whole house furniture work", "New building furniture work", "Modular kitchen",
                              "Furniture repair & polish", "Doors and windows", "Table & chair hire"]),
        ("Appliance", False, ["Washing machine", "Fridge", "Microwave or oven", "Water purifier (RO)", "Geyser"]),
        ("Electronics", False, ["TV", "Mobile", "Laptop or computer", "Sound system"]),
        ("Electrical", False, ["Wiring or rewiring", "Fan and light fitting", "Switchboard / MCB",
                               "New building wiring", "Inverter installation"]),
        ("Plumbing", False, ["Leak repair", "Bathroom or kitchen fitting", "New building plumbing",
                             "Tank or motor", "Blockage clearing"]),
        ("Home Civil", False, ["Renovation", "Tiling or flooring", "Brick and masonry work",
                               "Waterproofing", "False ceiling"]),
        ("Automobile", False, ["Bike service", "Car service", "Denting & painting", "Breakdown help", "Doorstep pickup"]),
        ("Bicycle", False, ["Repair", "Full service", "Parts replacement"]),
    ]),
    ("Essentials", False, [
        ("Laundry", False, ["Wash & fold", "Wash & iron", "Dry clean", "Bulk or hotel laundry"]),
        ("Car Washing", False, ["Exterior wash", "Full wash", "Interior detailing", "Monthly plan"]),
        ("Courier & Logistics", False, ["Parcel pickup", "House shifting", "Office shifting", "Goods transport"]),
        ("Travel", False, ["Ticket booking", "Tour package", "Passport or visa help"]),
        ("Office", False, ["Bulk order", "Regular supply contract"]),
        ("Stationery", False, ["Bulk order", "Printing & binding", "School list order"]),
    ]),
    ("Professional", False, [
        ("Photography", False, PHOTO_ALL),
        ("Event Planning", False, ["Wedding", "Birthday party", "Corporate event", "Decoration only", "Religious function"]),
        ("Home Decor", False, ["Interior design consultation", "Curtains & blinds", "Wallpaper", "Festive decoration"]),
        ("Tutoring & Training", False, ["Home tuition", "Group class", "Online class", "Demo class", "Exam preparation"]),
        ("Legal Consultation", False, ["Consultation", "Property documents", "Family matter", "Court case",
                                       "Notary / affidavit"]),
        ("Financial", False, ["Income tax filing", "GST registration or filing", "Loan help", "Insurance",
                              "Investment advice"]),
        ("Digital Marketing", False, ["Social media management", "Website", "Google listing setup", "Ad campaign"]),
    ]),
    ("Restaurant", False, [
        ("Restaurant", False, ["Party booking", "Bulk food order"]),
        ("Catering Services", False, CATERING_ALL),
        ("Sweet Shop", False, ["Bulk sweets", "Festival gift boxes", "Wedding sweets"]),
        ("Bakery", False, ["Custom cake", "Bulk order", "Party order"]),
        ("Tiffin Services", False, ["Monthly plan", "Trial meal", "Office bulk order"]),
        ("Cloud Kitchen Orders", False, ["Bulk or party order"]),
    ]),
    ("Beauty", False, [
        ("Makeup", False, ["Bridal", "Party", "Engagement", "Trial session"]),
        ("Salon", False, ["Haircut & styling", "Hair colour", "Grooming package", "Home visit"]),
        ("Spa & Massage", False, ["Full body massage", "Head & shoulder", "Home visit"]),
        ("Hair Care", False, ["Hair treatment", "Keratin / smoothening", "Hair spa"]),
        ("Skin Care", False, ["Facial", "Clean-up", "Skin treatment"]),
        ("Manicure & Pedicure", False, ["Manicure", "Pedicure", "Nail art"]),
    ]),
    ("Tour & Travel", False, [
        ("Sedan & Hatchback", False, CAR_TRIPS),
        ("SUV & MPV", False, CAR_TRIPS),
        ("Luxury Vehicles", False, CAR_TRIPS),
        ("Tourist Buses", False, GROUP_TRIPS),
        ("Tempo Travellers", False, GROUP_TRIPS),
        ("Adventure", False, ["Trekking", "Camping", "Activity booking", "Group trip"]),
    ]),
    # Live spelling is "Battries".
    ("Solar & Battries", False, [
        ("Solar Plates", False, ["Site survey", "Installation", "Cleaning & maintenance"]),
        ("Hybrid Inverter", False, INVERTER),
        ("Off-Grid Inverter", False, INVERTER),
        ("Single Inverter", False, INVERTER),
        ("Micro Inverter", False, INVERTER),
        ("Battery", False, BATTERY),
        ("Vehicle Battery", False, BATTERY),
    ]),
    ("Eye", False, [
        ("Testing Labs", False, ["Eye test", "Contact lens fitting"]),
        ("Spectacles", False, ["Frame & lens order", "Repair"]),
    ]),
    # Not bookable, deliberately absent: Delivery (all), Sun Glasses,
    # Women Sunglasses, Services & SIMs.
]


def build_spec():
    out = []
    for cat, cat_create, subs in SPEC:
        assert len(cat) <= 50, cat
        s_out = []
        for sub, sub_create, types in subs:
            assert len(sub) <= 50, sub
            assert len(set(t.lower() for t in types)) == len(types), (sub, types)
            full = list(types) + ([OTHER] if types else [])
            for t in full:
                assert len(t) <= 80, t
            s_out.append({"sub": sub, "create": sub_create, "types": full})
        out.append({"cat": cat, "create": cat_create, "subs": s_out})
    return out


HEADER = """-- Booking request types, and the new Services categories.
--
-- 1. Two new tables:
--    booking_request_types       the kinds of work a customer can ask for in a
--                                booking request, per sub-category (Carpentry:
--                                Whole house furniture work, Modular kitchen...).
--    booking_shop_request_types  which of those a shop accepts (the seller
--                                ticks them; empty until then).
-- 2. New categories in the Services department: Photography, Halwai, Catering,
--    Painting, Tailor and Clinic & Healthcare (Clinic is an appointment
--    service, so it gets no request types here), with their sub-categories
--    (kind = 'service').
-- 3. Booking types for every bookable Services sub-category, new and existing.
--
-- Generated by scripts/gen_booking_request_types_migration_91.py. Matching is
-- by name, case-insensitive, inside the department named Services. Existing
-- categories and sub-categories are never created, renamed or changed: one
-- that is not found is skipped with a NOTICE. Safe to run twice.
--
-- Rows created here carry the ids cat_bk91_ / scat_bk91_ / brt_bk91_, so the
-- down migration removes exactly these.
"""

SCHEMA = """
CREATE TABLE IF NOT EXISTS booking_request_types (
    id              VARCHAR(40) PRIMARY KEY,
    sub_category_id VARCHAR(32) NOT NULL REFERENCES sub_categories (id) ON DELETE CASCADE,
    name            VARCHAR(80) NOT NULL,
    is_other        BOOLEAN     NOT NULL DEFAULT FALSE,
    sort_order      INTEGER     NOT NULL DEFAULT 0,
    active          BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS booking_request_types_sub_name
    ON booking_request_types (sub_category_id, LOWER(name));

CREATE TABLE IF NOT EXISTS booking_shop_request_types (
    shop_id         VARCHAR(32) NOT NULL,
    request_type_id VARCHAR(40) NOT NULL REFERENCES booking_request_types (id) ON DELETE CASCADE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (shop_id, request_type_id)
);
CREATE INDEX IF NOT EXISTS booking_shop_request_types_type
    ON booking_shop_request_types (request_type_id);
"""

BODY = """
DO $$
DECLARE
    spec    jsonb := '%s'::jsonb;
    c       jsonb;
    s       jsonb;
    t       text;
    dept_id text;
    cat_id  text;
    sc_id   text;
    c_sort  int;
    s_sort  int;
    t_sort  int;
BEGIN
    SELECT id INTO dept_id FROM departments
    WHERE LOWER(TRIM(name)) = 'services' ORDER BY id LIMIT 1;
    IF dept_id IS NULL THEN
        RAISE NOTICE 'booking request types: Services department not found, nothing added';
        RETURN;
    END IF;

    FOR c IN SELECT * FROM jsonb_array_elements(spec) LOOP
        cat_id := NULL;
        SELECT id INTO cat_id FROM categories
        WHERE department_id = dept_id AND LOWER(TRIM(name)) = LOWER(TRIM(c->>'cat'))
        ORDER BY id LIMIT 1;

        IF cat_id IS NULL THEN
            IF NOT (c->>'create')::boolean THEN
                RAISE NOTICE 'booking request types: category "%%" not found, skipped', c->>'cat';
                CONTINUE;
            END IF;
            SELECT COALESCE(MAX(sort_order), 0) + 1 INTO c_sort
            FROM categories WHERE department_id = dept_id;
            cat_id := 'cat_bk91_' || substr(md5(LOWER(c->>'cat')), 1, 16);
            INSERT INTO categories (id, department_id, name, sort_order, is_active)
            VALUES (cat_id, dept_id, c->>'cat', c_sort, TRUE);
        END IF;

        FOR s IN SELECT * FROM jsonb_array_elements(c->'subs') LOOP
            sc_id := NULL;
            SELECT id INTO sc_id FROM sub_categories
            WHERE department_id = dept_id AND category_id = cat_id
              AND LOWER(TRIM(name)) = LOWER(TRIM(s->>'sub'))
            ORDER BY id LIMIT 1;

            IF sc_id IS NULL THEN
                IF NOT (s->>'create')::boolean THEN
                    RAISE NOTICE 'booking request types: "%% / %%" not found, skipped', c->>'cat', s->>'sub';
                    CONTINUE;
                END IF;
                SELECT COALESCE(MAX(sort_order), 0) + 1 INTO s_sort
                FROM sub_categories WHERE category_id = cat_id;
                sc_id := 'scat_bk91_' || substr(md5(LOWER((c->>'cat') || '/' || (s->>'sub'))), 1, 16);
                INSERT INTO sub_categories (id, department_id, category_id, name, sort_order, is_active, kind)
                VALUES (sc_id, dept_id, cat_id, s->>'sub', s_sort, TRUE, 'service');
            END IF;

            t_sort := 0;
            FOR t IN SELECT * FROM jsonb_array_elements_text(s->'types') LOOP
                t_sort := t_sort + 10;
                INSERT INTO booking_request_types (id, sub_category_id, name, is_other, sort_order)
                VALUES ('brt_bk91_' || substr(md5(sc_id || '/' || LOWER(t)), 1, 24),
                        sc_id, t, t = '%s', t_sort)
                ON CONFLICT DO NOTHING;
            END LOOP;
        END LOOP;
    END LOOP;
END $$;
"""


def main():
    spec = json.dumps(build_spec(), separators=(",", ":"), ensure_ascii=False)
    assert "'" not in spec and "%" not in spec
    print(HEADER + SCHEMA + BODY % (spec, OTHER), end="")


if __name__ == "__main__":
    main()
