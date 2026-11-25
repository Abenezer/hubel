-- +goose Up
-- Shared ingestion spine: source registry, provenance, matching, merges, and crawler state.

CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- businesses: directory rows must be storable without inventing a TIN, date,
-- legal form, or contact method.
ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_contact_method;
ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_business_type;
ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_operational_status;

ALTER TABLE businesses
    ADD CONSTRAINT chk_business_type CHECK (
        business_type IN (
            'sole_proprietorship',
            'partnership',
            'private_limited_company',
            'cooperative',
            'ngo',
            'government_entity',
            'other'
        )
    ),
    ADD CONSTRAINT chk_operational_status CHECK (
        operational_status IN ('active', 'inactive', 'suspended', 'closed', 'unknown')
    );

ALTER TABLE businesses
    ALTER COLUMN contact_phone TYPE VARCHAR(50),
    ALTER COLUMN registered_name TYPE VARCHAR(512),
    ALTER COLUMN trade_name TYPE VARCHAR(512),
    ALTER COLUMN tin DROP NOT NULL,
    ALTER COLUMN registration_date DROP NOT NULL,
    ALTER COLUMN address SET DEFAULT '';

ALTER TABLE businesses
    ADD COLUMN website TEXT,
    ADD COLUMN data_source TEXT NOT NULL DEFAULT 'manual',
    ADD COLUMN source_synced_at TIMESTAMPTZ,
    ADD COLUMN quality_flags JSONB NOT NULL DEFAULT '{}',
    ADD COLUMN merged_into UUID REFERENCES businesses(id),
    ADD COLUMN normalized_name TEXT,
    -- Pre-created for etrade's legal fields so the shared publisher compiles first.
    ADD COLUMN registered_name_am VARCHAR(512),
    ADD COLUMN source_reg_no VARCHAR(100),
    ADD COLUMN paid_up_capital NUMERIC(18,2);

ALTER TABLE businesses
    ADD CONSTRAINT chk_data_source CHECK (data_source IN ('manual', 'addisbiz', 'etrade'));

DROP INDEX IF EXISTS idx_businesses_tin;
CREATE UNIQUE INDEX idx_businesses_tin
    ON businesses(tin)
    WHERE tin IS NOT NULL AND deleted_at IS NULL;

UPDATE businesses SET normalized_name = lower(registered_name);

CREATE INDEX idx_businesses_normalized_name_trgm
    ON businesses USING gin (normalized_name gin_trgm_ops);
CREATE INDEX idx_businesses_data_source ON businesses(data_source);
CREATE INDEX idx_businesses_merged_into ON businesses(merged_into);

CREATE TABLE source_registry (
    source TEXT PRIMARY KEY,
    display_name TEXT NOT NULL,
    kind TEXT NOT NULL,
    trust_rank INT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT true,
    notes TEXT,
    updated_at TIMESTAMPTZ DEFAULT NOW()
);

INSERT INTO source_registry (source, display_name, kind, trust_rank, enabled, notes) VALUES
    ('owner', 'Owner', 'claim', 10, true, 'Claimed and owner-confirmed; overrides all sources.'),
    ('etrade', 'eTrade', 'api', 20, true, 'Government registry.'),
    ('manual', 'Manual', 'manual', 30, true, 'Hubel admin or pre-existing manual row.'),
    ('addisbiz', 'AddisBiz', 'page', 40, true, 'Public directory.'),
    ('unknown', 'Unknown', 'manual', 50, true, 'Imports of unknown origin.');

CREATE TABLE business_sources (
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    source TEXT NOT NULL REFERENCES source_registry(source),
    trust_rank_at_link INT NOT NULL,
    link_method TEXT NOT NULL,
    confidence NUMERIC(4,3),
    first_linked_at TIMESTAMPTZ,
    last_synced_at TIMESTAMPTZ,
    status TEXT NOT NULL,
    PRIMARY KEY (business_id, source)
);

CREATE INDEX idx_business_sources_source_last_synced
    ON business_sources(source, last_synced_at);

CREATE TABLE business_phones (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    source TEXT NOT NULL DEFAULT 'manual',
    kind TEXT CHECK (kind IN ('mobile', 'office', 'fax', 'other')),
    number TEXT NOT NULL,
    normalized TEXT,
    is_primary BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ DEFAULT NOW(),
    updated_at TIMESTAMPTZ DEFAULT NOW(),
    UNIQUE (business_id, source, kind, normalized)
);

CREATE UNIQUE INDEX idx_business_phones_primary
    ON business_phones(business_id)
    WHERE is_primary;
CREATE INDEX idx_business_phones_business_id ON business_phones(business_id);

CREATE TABLE business_categories (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    source TEXT NOT NULL,
    sector_slug TEXT NOT NULL,
    category_slug TEXT NOT NULL,
    sector_label TEXT NOT NULL,
    category_label TEXT NOT NULL,
    created_at TIMESTAMPTZ DEFAULT NOW(),
    UNIQUE (business_id, source, category_slug)
);

CREATE TABLE business_source_records (
    id BIGSERIAL PRIMARY KEY,
    source TEXT NOT NULL REFERENCES source_registry(source),
    kind TEXT NOT NULL,
    external_key TEXT NOT NULL,
    tin CHAR(10),
    business_id UUID REFERENCES businesses(id),
    source_url TEXT NOT NULL,
    payload JSONB NOT NULL,
    payload_hash TEXT NOT NULL,
    publish_status TEXT NOT NULL,
    conflict_note TEXT,
    first_seen_at TIMESTAMPTZ,
    last_seen_at TIMESTAMPTZ,
    applied_at TIMESTAMPTZ,
    indexed_at TIMESTAMPTZ,
    UNIQUE (source, kind, external_key)
);

CREATE INDEX idx_business_source_records_business_id
    ON business_source_records(business_id);
CREATE INDEX idx_business_source_records_source_tin
    ON business_source_records(source, tin);
CREATE INDEX idx_business_source_records_source_indexed_at
    ON business_source_records(source, indexed_at);

CREATE TABLE business_match_candidates (
    id BIGSERIAL PRIMARY KEY,
    left_source TEXT NOT NULL,
    left_key TEXT NOT NULL,
    right_source TEXT,
    right_key TEXT,
    business_id UUID REFERENCES businesses(id),
    score NUMERIC(4,3) NOT NULL,
    features JSONB NOT NULL,
    status TEXT NOT NULL,
    reviewed_by TEXT,
    reviewed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ DEFAULT NOW(),
    updated_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE INDEX idx_business_match_candidates_status_score
    ON business_match_candidates(status, score DESC);
-- Coalesce nullable right-side keys so manual-row candidates still dedupe.
CREATE UNIQUE INDEX idx_business_match_candidates_pair
    ON business_match_candidates (
        left_source,
        left_key,
        COALESCE(right_source, ''),
        COALESCE(right_key, '')
    );

CREATE TABLE business_field_provenance (
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    field TEXT NOT NULL,
    source TEXT NOT NULL REFERENCES source_registry(source),
    source_record_id BIGINT REFERENCES business_source_records(id),
    value_hash TEXT NOT NULL,
    chosen_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (business_id, field)
);

CREATE TABLE business_conflicts (
    id BIGSERIAL PRIMARY KEY,
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    field TEXT NOT NULL,
    candidate_value JSONB,
    candidate_source TEXT NOT NULL,
    candidate_record_id BIGINT,
    chosen_value JSONB,
    chosen_source TEXT NOT NULL,
    rule TEXT,
    status TEXT NOT NULL,
    created_at TIMESTAMPTZ DEFAULT NOW(),
    resolved_at TIMESTAMPTZ
);

CREATE INDEX idx_business_conflicts_business_field_status
    ON business_conflicts(business_id, field, status);
CREATE INDEX idx_business_conflicts_open
    ON business_conflicts(status)
    WHERE status = 'open';

CREATE TABLE business_merges (
    id BIGSERIAL PRIMARY KEY,
    from_business_id UUID NOT NULL,
    into_business_id UUID NOT NULL,
    reason TEXT NOT NULL,
    match_candidate_id BIGINT,
    merged_by TEXT,
    merged_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE crawl_runs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source TEXT NOT NULL,
    status TEXT,
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    last_heartbeat_at TIMESTAMPTZ,
    index_pages_done BIGINT,
    detail_pages_done BIGINT,
    records_new BIGINT,
    records_updated BIGINT,
    records_skipped BIGINT,
    records_invalid BIGINT,
    http_requests BIGINT,
    http_errors BIGINT,
    config JSONB
);

CREATE TABLE crawl_work (
    id BIGSERIAL PRIMARY KEY,
    run_id UUID NOT NULL REFERENCES crawl_runs(id) ON DELETE CASCADE,
    source TEXT NOT NULL,
    kind TEXT,
    url TEXT NOT NULL,
    external_key TEXT NOT NULL,
    depth INT NOT NULL,
    priority INT NOT NULL DEFAULT 100,
    status TEXT,
    attempts INT NOT NULL DEFAULT 0,
    last_http_status INT,
    last_error TEXT,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    UNIQUE (run_id, kind, external_key)
);

CREATE INDEX idx_crawl_work_claim
    ON crawl_work(run_id, status, next_attempt_at, priority, id);

CREATE TABLE crawl_usage (
    day DATE NOT NULL,
    source TEXT NOT NULL,
    http_requests BIGINT NOT NULL DEFAULT 0,
    details JSONB NOT NULL DEFAULT '{}',
    updated_at TIMESTAMPTZ DEFAULT NOW(),
    PRIMARY KEY (day, source)
);

-- Backfill source ownership for rows that predate the shared spine.
INSERT INTO business_sources
    (business_id, source, trust_rank_at_link, link_method, first_linked_at, last_synced_at, status)
SELECT id, 'manual', 30, 'manual', NOW(), NOW(), 'active'
FROM businesses
ON CONFLICT DO NOTHING;

INSERT INTO business_sources
    (business_id, source, trust_rank_at_link, link_method, first_linked_at, last_synced_at, status)
SELECT business_id, 'owner', 10, 'claim', NOW(), NOW(), 'active'
FROM memberships
WHERE role = 'owner'
ON CONFLICT DO NOTHING;

-- +goose Down
DROP TABLE IF EXISTS crawl_usage;
DROP TABLE IF EXISTS crawl_work;
DROP TABLE IF EXISTS crawl_runs;
DROP TABLE IF EXISTS business_merges;
DROP TABLE IF EXISTS business_conflicts;
DROP TABLE IF EXISTS business_field_provenance;
DROP TABLE IF EXISTS business_match_candidates;
DROP TABLE IF EXISTS business_source_records;
DROP TABLE IF EXISTS business_categories;
DROP TABLE IF EXISTS business_phones;
DROP TABLE IF EXISTS business_sources;
DROP TABLE IF EXISTS source_registry;

DROP INDEX IF EXISTS idx_businesses_normalized_name_trgm;
DROP INDEX IF EXISTS idx_businesses_data_source;
DROP INDEX IF EXISTS idx_businesses_merged_into;
DROP INDEX IF EXISTS idx_businesses_tin;

ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_data_source;
ALTER TABLE businesses
    DROP COLUMN IF EXISTS normalized_name,
    DROP COLUMN IF EXISTS merged_into,
    DROP COLUMN IF EXISTS quality_flags,
    DROP COLUMN IF EXISTS source_synced_at,
    DROP COLUMN IF EXISTS data_source,
    DROP COLUMN IF EXISTS website,
    DROP COLUMN IF EXISTS paid_up_capital,
    DROP COLUMN IF EXISTS source_reg_no,
    DROP COLUMN IF EXISTS registered_name_am;

ALTER TABLE businesses ALTER COLUMN address DROP DEFAULT;

-- Restore the pre-ingestion businesses contract. Rows created by directory
-- sources may carry values that the old contract cannot hold; restore each
-- piece only when the data allows it so Down still applies on a populated DB.
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM businesses WHERE tin IS NULL) THEN
        ALTER TABLE businesses ALTER COLUMN tin SET NOT NULL;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM businesses WHERE registration_date IS NULL) THEN
        ALTER TABLE businesses ALTER COLUMN registration_date SET NOT NULL;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM businesses WHERE length(contact_phone) > 20) THEN
        ALTER TABLE businesses ALTER COLUMN contact_phone TYPE VARCHAR(20);
    END IF;

    IF NOT EXISTS (SELECT 1 FROM businesses WHERE length(registered_name) > 255) THEN
        ALTER TABLE businesses ALTER COLUMN registered_name TYPE VARCHAR(255);
    END IF;

    IF NOT EXISTS (SELECT 1 FROM businesses WHERE length(trade_name) > 255) THEN
        ALTER TABLE businesses ALTER COLUMN trade_name TYPE VARCHAR(255);
    END IF;

    IF NOT EXISTS (SELECT 1 FROM businesses WHERE contact_phone IS NULL AND contact_email IS NULL) THEN
        ALTER TABLE businesses
            ADD CONSTRAINT chk_contact_method CHECK (contact_phone IS NOT NULL OR contact_email IS NOT NULL);
    END IF;
END $$;
-- +goose StatementEnd

CREATE UNIQUE INDEX idx_businesses_tin
    ON businesses(tin)
    WHERE deleted_at IS NULL;

ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_business_type;
ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_operational_status;

-- Keep 'other' and 'unknown' so Down still applies when directory rows exist.
ALTER TABLE businesses
    ADD CONSTRAINT chk_business_type CHECK (
        business_type IN (
            'sole_proprietorship',
            'partnership',
            'private_limited_company',
            'cooperative',
            'ngo',
            'government_entity',
            'other'
        )
    ),
    ADD CONSTRAINT chk_operational_status CHECK (
        operational_status IN ('active', 'inactive', 'suspended', 'closed', 'unknown')
    );
