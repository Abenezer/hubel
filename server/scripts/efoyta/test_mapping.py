import unittest

from mapping import (
    CATEGORY_TO_SECTOR,
    InvalidRowError,
    UnknownCategoryError,
    map_row,
    sector_for,
)

FULL_ROW = {
    "id": "co1",
    "name": "Lucy Ethiopian Restaurant",
    "category": "foodDining",
    "tagline": "Authentic Ethiopian flavors on East Colfax",
    "description": "Family-owned Denver favorite.",
    "address": "7401 E Colfax Ave",
    "city": "Denver",
    "region": "CO",
    "country": "USA",
    "latitude": 39.7402,
    "longitude": -104.9021,
    "phone": "+1 (720) 465-9883",
    "website": "https://lucyethiopianrestaurant.us",
    "instagram": None,
    "hours": '{"1": {"open": 660, "close": 1320}}',
    "price_level": 2,
    "languages": ["English", "Amharic"],
    "amenities": ["takeout", "parking"],
    "services": ["Doro Wot", "Shiro"],
    "rating": 4.5,
    "review_count": 61,
    "is_verified": False,
    "is_featured": True,
    "is_new": True,
    "is_claimed": False,
    "cover_image": "https://example.com/cover.jpg",
    "gallery": ["https://example.com/cover.jpg"],
    "status": "published",
}


class SectorTest(unittest.TestCase):
    def test_known_category_returns_slug_and_label(self):
        self.assertEqual(sector_for("auto"), ("automotive", "Automotive"))
        self.assertEqual(
            sector_for("legalImmigration"),
            ("business-professional-services", "Business & Professional Services"),
        )

    def test_unknown_category_raises(self):
        with self.assertRaises(UnknownCategoryError):
            sector_for("spaceships")

    def test_every_mapped_sector_has_a_label(self):
        for category in CATEGORY_TO_SECTOR:
            slug, label = sector_for(category)
            self.assertTrue(slug)
            self.assertTrue(label)


class MapRowTest(unittest.TestCase):
    def test_maps_identity_contact_and_descriptions(self):
        env = map_row(FULL_ROW, "2026-12-01T00:00:00Z")
        self.assertEqual(env["source"], "efoyta")
        self.assertEqual(env["kind"], "business")
        self.assertEqual(env["external_key"], "co1")
        self.assertEqual(env["source_url"], "https://efoyta.com/business/co1")
        self.assertEqual(env["captured_at"], "2026-12-01T00:00:00Z")
        rec = env["record"]
        self.assertEqual(rec["SourceKey"], "co1")
        self.assertEqual(rec["Name"], "Lucy Ethiopian Restaurant")
        self.assertEqual(rec["Phones"], [{"Kind": "office", "Number": "+1 (720) 465-9883"}])
        self.assertEqual(rec["Website"], "https://lucyethiopianrestaurant.us")
        self.assertEqual(rec["Address"]["City"], "Denver")
        self.assertEqual(rec["Descriptions"]["Short"], "Authentic Ethiopian flavors on East Colfax")
        self.assertEqual(rec["Descriptions"]["Long"], "Family-owned Denver favorite.")

    def test_maps_sector_and_category(self):
        rec = map_row(FULL_ROW, "2026-12-01T00:00:00Z")["record"]
        self.assertEqual(rec["SectorSlug"], "food-beverages")
        self.assertEqual(rec["Sector"], "Food & Beverages")
        self.assertEqual(rec["CategorySlug"], "foodDining")
        self.assertEqual(rec["Category"], "Food & Dining")
        self.assertEqual(len(rec["Categories"]), 1)
        self.assertEqual(rec["Categories"][0]["SectorSlug"], "food-beverages")

    def test_collects_attributes_and_extras(self):
        rec = map_row(FULL_ROW, "2026-12-01T00:00:00Z")["record"]
        keys = {a["Key"] for a in rec["Attributes"]}
        self.assertEqual(
            keys,
            {"hours", "price_level", "languages", "amenities", "services", "rating", "review_count", "cover_image"},
        )
        rating = next(a for a in rec["Attributes"] if a["Key"] == "rating")
        self.assertEqual(rating["Value"], "4.5")
        self.assertEqual(rating["Raw"], {"value": 4.5})
        self.assertEqual(rec["Extras"]["latitude"], 39.7402)
        self.assertEqual(rec["Extras"]["category_key"], "foodDining")
        self.assertEqual(rec["Extras"]["gallery"], ["https://example.com/cover.jpg"])
        self.assertTrue(rec["Extras"]["is_featured"])

    def test_record_raw_preserves_the_source_row(self):
        rec = map_row(FULL_ROW, "2026-12-01T00:00:00Z")["record"]
        self.assertEqual(rec["Raw"], FULL_ROW)

    def test_omits_empty_optional_fields(self):
        row = {"id": "co2", "name": "Bare Minimum", "category": "auto"}
        rec = map_row(row, "2026-12-01T00:00:00Z")["record"]
        self.assertNotIn("Website", rec)
        self.assertNotIn("Phones", rec)
        self.assertNotIn("Descriptions", rec)
        self.assertNotIn("Attributes", rec)
        self.assertEqual(rec["Extras"], {"category_key": "auto"})

    def test_unknown_category_raises_with_id(self):
        row = dict(FULL_ROW, category="spaceships")
        with self.assertRaises(UnknownCategoryError) as ctx:
            map_row(row, "2026-12-01T00:00:00Z")
        self.assertIn("co1", str(ctx.exception))
        self.assertIn("spaceships", str(ctx.exception))

    def test_category_error_names_the_original_value(self):
        with self.assertRaises(UnknownCategoryError) as null_ctx:
            map_row({"id": "co5", "name": "Null", "category": None}, "2026-12-01T00:00:00Z")
        self.assertEqual(str(null_ctx.exception), "business co5: unknown efoyta category None")
        with self.assertRaises(UnknownCategoryError) as missing_ctx:
            map_row({"id": "co6", "name": "Missing"}, "2026-12-01T00:00:00Z")
        self.assertEqual(str(missing_ctx.exception), "business co6: missing efoyta category")

    def test_missing_id_or_name_raises_invalid_row(self):
        with self.assertRaises(InvalidRowError):
            map_row({"name": "No id", "category": "auto"}, "2026-12-01T00:00:00Z")
        with self.assertRaises(InvalidRowError):
            map_row({"id": "co3", "name": " ", "category": "auto"}, "2026-12-01T00:00:00Z")


if __name__ == "__main__":
    unittest.main()
