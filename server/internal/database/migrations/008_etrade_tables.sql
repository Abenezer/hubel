-- +goose Up
-- Etrade source-local state and licence/manager rows. The shared ingestion
-- migration (005) owns businesses, business_source_records, business_sources,
-- provenance, conflicts, phones, categories, and crawl_usage; this migration
-- adds only what the etrade source and its publisher extension need.

-- The shared migration already adds these three legal columns so the shared
-- publisher compiles before etrade lands. Re-add them idempotently so this
-- migration is safe on a database where 005 ran in an earlier revision.
ALTER TABLE businesses
    ADD COLUMN IF NOT EXISTS registered_name_am VARCHAR(512),
    ADD COLUMN IF NOT EXISTS source_reg_no VARCHAR(100),
    ADD COLUMN IF NOT EXISTS paid_up_capital NUMERIC(18,2);

-- One row per government licence. A TIN can have many. Rows are created from
-- the registration summary even when the detail call has not succeeded;
-- detail_fetched_at records whether address/phone/status are populated.
CREATE TABLE business_licenses (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    main_guid UUID,
    license_number TEXT,
    trade_name TEXT,
    status INT,
    status_description TEXT,
    capital NUMERIC(18,2),
    region TEXT,
    zone TEXT,
    woreda TEXT,
    kebele TEXT,
    house_no TEXT,
    mobile_phone VARCHAR(50),
    regular_phone VARCHAR(50),
    renewed_from DATE,
    renewed_to DATE,
    cancellation_date DATE,
    activity_groups JSONB NOT NULL DEFAULT '[]',
    detail_fetched_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX idx_business_licenses_main_guid
    ON business_licenses (main_guid) WHERE main_guid IS NOT NULL;
CREATE UNIQUE INDEX idx_business_licenses_license_number
    ON business_licenses (license_number) WHERE license_number IS NOT NULL;
CREATE INDEX idx_business_licenses_business_id ON business_licenses (business_id);
CREATE INDEX idx_business_licenses_renewed_to ON business_licenses (renewed_to);

-- Public manager/owner names from the registration and licence payloads.
-- Photos and manager phones are never stored here.
CREATE TABLE business_managers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    position TEXT,
    name TEXT,
    name_en TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_business_managers_business_id ON business_managers (business_id);

-- "Have we tried this TIN, and what happened?" next_attempt_at drives both
-- freshness and retries; there is no second retry timestamp to drift.
CREATE TABLE etrade_tin_probes (
    tin CHAR(10) PRIMARY KEY CHECK (tin ~ '^[0-9]{10}$'),
    status TEXT NOT NULL CHECK (status IN ('fetched', 'partial', 'absent', 'failed', 'skipped')),
    attempts INT NOT NULL DEFAULT 0,
    last_http_status INT,
    last_error TEXT,
    first_attempt_at TIMESTAMPTZ,
    last_attempt_at TIMESTAMPTZ,
    next_attempt_at TIMESTAMPTZ,
    fetched_at TIMESTAMPTZ,
    quality_flags JSONB NOT NULL DEFAULT '{}'
);
CREATE INDEX idx_etrade_tin_probes_next_attempt_at ON etrade_tin_probes (next_attempt_at);

-- The persisted work plan and cursor. last_tin is the next candidate and
-- survives restarts; consecutive_absent drives the stop rule.
CREATE TABLE etrade_crawl_ranges (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL,
    start_tin BIGINT NOT NULL,
    end_tin BIGINT NOT NULL,
    last_tin BIGINT NOT NULL,
    priority INT NOT NULL DEFAULT 100,
    status TEXT NOT NULL CHECK (status IN ('queued', 'active', 'done', 'paused')),
    consecutive_absent INT NOT NULL DEFAULT 0,
    probe_count BIGINT NOT NULL DEFAULT 0,
    hit_count BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_etrade_crawl_ranges_queue ON etrade_crawl_ranges (status, priority);

-- Priority work from the API. The worker claims the oldest queued job before
-- touching any range.
CREATE TABLE etrade_tin_fetch_jobs (
    tin CHAR(10) PRIMARY KEY CHECK (tin ~ '^[0-9]{10}$'),
    priority INT NOT NULL DEFAULT 100,
    status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'done', 'failed')),
    requested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    attempts INT NOT NULL DEFAULT 0,
    last_error TEXT
);
CREATE INDEX idx_etrade_tin_fetch_jobs_queue
    ON etrade_tin_fetch_jobs (status, priority, requested_at);

-- Heartbeat for the status endpoint and the cache-through health check.
CREATE TABLE etrade_crawl_state (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    mode TEXT,
    last_seen TIMESTAMPTZ,
    current_tin CHAR(10),
    note TEXT
);
INSERT INTO etrade_crawl_state (id) VALUES (1) ON CONFLICT DO NOTHING;

-- Survey evidence used to seed ranges.
CREATE TABLE etrade_survey_samples (
    id BIGSERIAL PRIMARY KEY,
    block_start BIGINT NOT NULL,
    tin CHAR(10) NOT NULL,
    http_status INT,
    hit BOOLEAN NOT NULL DEFAULT false,
    sampled_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_etrade_survey_samples_block ON etrade_survey_samples (block_start);

-- Portal legal-condition codes mapped to canonical business types. Unknown
-- codes fall back to "other" and are flagged; the mapper never guesses.
CREATE TABLE legal_conditions (
    code TEXT PRIMARY KEY,
    business_type TEXT,
    description TEXT,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
INSERT INTO legal_conditions (code, business_type, description)
VALUES ('1', 'sole_proprietorship', 'Sole proprietorship') ON CONFLICT DO NOTHING;

CREATE INDEX IF NOT EXISTS idx_memberships_business_role ON memberships (business_id, role);

-- +goose Down
-- idx_memberships_business_role is used by the shared claim path and stays.
DROP TABLE IF EXISTS etrade_survey_samples;
DROP TABLE IF EXISTS etrade_crawl_state;
DROP TABLE IF EXISTS etrade_tin_fetch_jobs;
DROP TABLE IF EXISTS etrade_crawl_ranges;
DROP TABLE IF EXISTS etrade_tin_probes;
DROP TABLE IF EXISTS legal_conditions;
DROP TABLE IF EXISTS business_managers;
DROP TABLE IF EXISTS business_licenses;

-- The three legal columns are shared-owned (005). Etrade Down leaves them in
-- place so a single goose down step cannot break the shared publisher.
