-- +goose Up
CREATE TABLE sectors (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug TEXT NOT NULL UNIQUE,
    label TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE sector_aliases (
    source TEXT NOT NULL REFERENCES source_registry(source),
    alias_slug TEXT NOT NULL,
    sector_id UUID NOT NULL REFERENCES sectors(id) ON DELETE CASCADE,
    PRIMARY KEY (source, alias_slug)
);

INSERT INTO sectors (slug, label) VALUES
    ('exporters', 'Exporters'),
    ('tour-travel-car-rental', 'Tour / Travel / Car Rental'),
    ('importers', 'Importers'),
    ('construction', 'Construction, Engineering & Real Estate'),
    ('foreign-suppliers-to-ethiopia', 'Foreign Suppliers to Ethiopia'),
    ('government-and-other-organizations', 'Government and Other Organizations'),
    ('associations-ngos', 'Associations & NGOs'),
    ('education-university-school-training', 'Education / University, School & Training'),
    ('automotive', 'Automotive'),
    ('family-community', 'Family, Recreation & Community'),
    ('information-technology', 'Information Technology'),
    ('advertising-promotion', 'Advertising, Promotion, Media & Entertainment'),
    ('food-beverages', 'Food & Beverages'),
    ('business-professional-services', 'Business & Professional Services'),
    ('agriculture', 'Agriculture'),
    ('transport', 'Transport'),
    ('hospitality', 'Hospitality'),
    ('shopping', 'Shopping'),
    ('health', 'Health'),
    ('manufacturing-industry', 'Manufacturing & Industry');

INSERT INTO sector_aliases (source, alias_slug, sector_id)
SELECT 'addisbiz', slug, id FROM sectors;

ALTER TABLE business_categories
    ADD COLUMN sector_id UUID REFERENCES sectors(id);

ALTER TABLE business_categories
    DROP CONSTRAINT IF EXISTS business_categories_business_id_source_category_slug_key;

ALTER TABLE business_categories
    ADD CONSTRAINT business_categories_pair_key
    UNIQUE (business_id, source, sector_slug, category_slug);

CREATE INDEX idx_business_categories_sector_id
    ON business_categories(sector_id);

UPDATE business_categories bc
SET sector_id = sa.sector_id
FROM sector_aliases sa
WHERE sa.source = bc.source AND sa.alias_slug = bc.sector_slug;

CREATE TABLE business_attributes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    source TEXT NOT NULL,
    key TEXT NOT NULL,
    label TEXT NOT NULL DEFAULT '',
    value TEXT NOT NULL DEFAULT '',
    raw JSONB NOT NULL DEFAULT '{}',
    source_record_id BIGINT REFERENCES business_source_records(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (business_id, source, key)
);

CREATE INDEX idx_business_attributes_business_id
    ON business_attributes(business_id);
CREATE INDEX idx_business_attributes_source_key
    ON business_attributes(source, key);

-- +goose Down
DROP TABLE IF EXISTS business_attributes;

-- The old key cannot hold the same subcategory under two sectors. Keep one row
-- per (business, source, category_slug); the extra sector rows are lost.
DELETE FROM business_categories
WHERE id IN (
    SELECT id FROM (
        SELECT id, row_number() OVER (
            PARTITION BY business_id, source, category_slug
            ORDER BY created_at, id
        ) AS rn
        FROM business_categories
    ) ranked WHERE rn > 1
);

ALTER TABLE business_categories
    DROP CONSTRAINT IF EXISTS business_categories_pair_key;
ALTER TABLE business_categories
    ADD CONSTRAINT business_categories_business_id_source_category_slug_key
    UNIQUE (business_id, source, category_slug);
ALTER TABLE business_categories DROP COLUMN IF EXISTS sector_id;

DROP TABLE IF EXISTS sector_aliases;
DROP TABLE IF EXISTS sectors;
