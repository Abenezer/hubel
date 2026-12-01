"""Map efoyta.com business rows onto Hubel's ingestion record shape.

Field names match Go's ``ingest.Record`` JSON so a future replay can
unmarshal a capture line straight into the publisher's record type.
"""

import json

SECTOR_LABELS = {
    "automotive": "Automotive",
    "food-beverages": "Food & Beverages",
    "shopping": "Shopping",
    "construction": "Construction, Engineering & Real Estate",
    "tour-travel-car-rental": "Tour / Travel / Car Rental",
    "health": "Health",
    "business-professional-services": "Business & Professional Services",
    "family-community": "Family, Recreation & Community",
    "advertising-promotion": "Advertising, Promotion, Media & Entertainment",
    "transport": "Transport",
    "education-university-school-training": "Education / University, School & Training",
}

CATEGORY_TO_SECTOR = {
    "auto": "automotive",
    "foodDining": "food-beverages",
    "groceryMarkets": "shopping",
    "realEstate": "construction",
    "travelAgencies": "tour-travel-car-rental",
    "healthMedical": "health",
    "legalImmigration": "business-professional-services",
    "insurance": "business-professional-services",
    "eventsCatering": "food-beverages",
    "beautySalons": "family-community",
    "clothingTailors": "shopping",
    "accountingTax": "business-professional-services",
    "mediaEntertainment": "advertising-promotion",
    "electronicsPhones": "shopping",
    "moneyTransfer": "business-professional-services",
    "transportation": "transport",
    "homeServices": "construction",
    "education": "education-university-school-training",
}

CATEGORY_LABELS = {
    "auto": "Auto",
    "foodDining": "Food & Dining",
    "groceryMarkets": "Grocery & Markets",
    "realEstate": "Real Estate",
    "travelAgencies": "Travel Agencies",
    "healthMedical": "Health & Medical",
    "legalImmigration": "Legal & Immigration",
    "insurance": "Insurance",
    "eventsCatering": "Events & Catering",
    "beautySalons": "Beauty & Salons",
    "clothingTailors": "Clothing & Tailors",
    "accountingTax": "Accounting & Tax",
    "mediaEntertainment": "Media & Entertainment",
    "electronicsPhones": "Electronics & Phones",
    "moneyTransfer": "Money Transfer",
    "transportation": "Transportation",
    "homeServices": "Home Services",
    "education": "Education",
}

SOURCE = "efoyta"
KIND = "business"
SOURCE_URL_PREFIX = "https://efoyta.com/business/"

TRUE_FLAGS = ("is_verified", "is_featured", "is_new", "is_claimed")


class UnknownCategoryError(ValueError):
    """The row carries a category this source has no sector mapping for."""


class InvalidRowError(ValueError):
    """The row cannot be published: it has no id or no name."""


def sector_for(category: str) -> tuple[str, str]:
    key = str(category or "").strip()
    slug = CATEGORY_TO_SECTOR.get(key)
    if slug is None:
        raise UnknownCategoryError(f"unknown efoyta category {category!r}")
    return slug, SECTOR_LABELS[slug]


def _text(value) -> str:
    return str(value).strip() if value is not None else ""


def _attribute(key: str, label: str, value, rendered: str) -> dict:
    return {"Key": key, "Label": label, "Value": rendered, "Raw": {"value": value}}


def _attributes(row: dict) -> list[dict]:
    attributes = []

    hours = row.get("hours")
    if hours not in (None, "", [], {}):
        rendered = hours if isinstance(hours, str) else json.dumps(hours, sort_keys=True)
        attributes.append(_attribute("hours", "Hours", hours, rendered))

    price_level = row.get("price_level")
    if price_level not in (None, ""):
        attributes.append(_attribute("price_level", "Price level", price_level, str(price_level)))

    for key, label in (("languages", "Languages"), ("amenities", "Amenities"), ("services", "Services")):
        items = row.get(key)
        if items:
            attributes.append(_attribute(key, label, items, ", ".join(str(item) for item in items)))

    instagram = _text(row.get("instagram"))
    if instagram:
        attributes.append(_attribute("instagram", "Instagram", row["instagram"], instagram))

    rating = row.get("rating")
    if rating not in (None, ""):
        attributes.append(_attribute("rating", "Rating", rating, str(rating)))

    review_count = row.get("review_count")
    if review_count not in (None, ""):
        attributes.append(_attribute("review_count", "Reviews", review_count, str(review_count)))

    cover_image = _text(row.get("cover_image"))
    if cover_image:
        attributes.append(_attribute("cover_image", "Cover image", row["cover_image"], cover_image))

    return attributes


def _address(row: dict) -> dict | None:
    parts = {
        "Street": _text(row.get("address")),
        "City": _text(row.get("city")),
        "Region": _text(row.get("region")),
        "Country": _text(row.get("country")),
    }
    if not any(parts.values()):
        return None
    return parts


def map_row(row: dict, captured_at: str) -> dict:
    external_key = _text(row.get("id"))
    if not external_key:
        raise InvalidRowError("business row is missing an id")
    name = _text(row.get("name"))
    if not name:
        raise InvalidRowError(f"business {external_key} is missing a name")

    if "category" not in row:
        raise UnknownCategoryError(f"business {external_key}: missing efoyta category")
    category_value = row["category"]
    category = str(category_value).strip() if category_value is not None else ""
    if category not in CATEGORY_TO_SECTOR:
        raise UnknownCategoryError(f"business {external_key}: unknown efoyta category {category_value!r}")

    sector_slug, sector_label = sector_for(category)
    source_url = SOURCE_URL_PREFIX + external_key

    record = {
        "SourceKey": external_key,
        "Kind": KIND,
        "SourceURL": source_url,
        "Name": name,
        "SectorSlug": sector_slug,
        "Sector": sector_label,
        "CategorySlug": category,
        "Category": CATEGORY_LABELS[category],
        "Categories": [
            {
                "SectorLabel": sector_label,
                "CategoryLabel": CATEGORY_LABELS[category],
                "SectorSlug": sector_slug,
                "CategorySlug": category,
                "Path": [],
            }
        ],
    }

    phone = _text(row.get("phone"))
    if phone:
        record["Phones"] = [{"Kind": "office", "Number": phone}]

    website = _text(row.get("website"))
    if website:
        record["Website"] = website

    address = _address(row)
    if address:
        record["Address"] = address

    short = _text(row.get("tagline"))
    long = _text(row.get("description"))
    if short or long:
        descriptions = {}
        if short:
            descriptions["Short"] = short
        if long:
            descriptions["Long"] = long
        record["Descriptions"] = descriptions

    attributes = _attributes(row)
    if attributes:
        record["Attributes"] = attributes

    extras = {"category_key": category}
    for key in ("latitude", "longitude"):
        value = row.get(key)
        if value is not None:
            extras[key] = value
    gallery = row.get("gallery")
    if gallery:
        extras["gallery"] = gallery
    for flag in TRUE_FLAGS:
        if row.get(flag) is True:
            extras[flag] = True
    record["Extras"] = extras
    record["Raw"] = row

    return {
        "source": SOURCE,
        "kind": KIND,
        "external_key": external_key,
        "source_url": source_url,
        "captured_at": captured_at,
        "record": record,
        "raw": row,
    }
