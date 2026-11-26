-- +goose Up
-- Crawler control plane. The admin API owns operator intent; workers report
-- their own state and may only perform the version-guarded completion
-- transition. See docs/superpowers/specs/2026-11-26-admin-dashboard-design.md.
CREATE TABLE crawl_control (
    source TEXT PRIMARY KEY REFERENCES source_registry(source),
    desired_state TEXT NOT NULL DEFAULT 'stopped'
        CHECK (desired_state IN ('running', 'paused', 'stopped')),
    version BIGINT NOT NULL DEFAULT 1,
    note TEXT NOT NULL DEFAULT '',
    updated_by TEXT NOT NULL DEFAULT 'system',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE crawl_commands (
    id BIGSERIAL PRIMARY KEY,
    source TEXT NOT NULL REFERENCES source_registry(source),
    command TEXT NOT NULL
        CHECK (command IN ('start', 'pause', 'stop', 'retry', 'reindex')),
    args JSONB NOT NULL DEFAULT '{}',
    requested_by TEXT NOT NULL,
    requested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    consumed_at TIMESTAMPTZ,
    consumed_by TEXT,
    result TEXT,
    error TEXT
);

CREATE INDEX idx_crawl_commands_pending
    ON crawl_commands(source, requested_at)
    WHERE consumed_at IS NULL;
CREATE INDEX idx_crawl_commands_source_requested
    ON crawl_commands(source, requested_at DESC);

CREATE TABLE crawl_worker_state (
    source TEXT PRIMARY KEY REFERENCES source_registry(source),
    worker_id TEXT NOT NULL,
    mode TEXT NOT NULL DEFAULT 'unknown'
        CHECK (mode IN ('running', 'paused', 'stopped', 'error', 'disabled', 'unknown')),
    env_enabled BOOLEAN NOT NULL DEFAULT true,
    daily_budget BIGINT NOT NULL DEFAULT 0,
    current_run_id UUID,
    current_item TEXT,
    note TEXT NOT NULL DEFAULT '',
    last_seen TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Seed intent so behavior is explicit after the migration. eTrade keeps its
-- current always-on behavior; AddisBiz must be started once by an operator.
INSERT INTO crawl_control (source, desired_state, note, updated_by) VALUES
    ('etrade', 'running', 'migrated from the always-on etrade worker', 'system'),
    ('addisbiz', 'stopped', 'migrated from the run-to-completion addisbiz worker', 'system')
ON CONFLICT (source) DO NOTHING;

-- The admin API validates retry/reindex from data, not from Go interfaces it
-- cannot construct. Both current crawlers support both.
ALTER TABLE source_registry
    ADD COLUMN supports_retry BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN supports_reindex BOOLEAN NOT NULL DEFAULT false;

UPDATE source_registry
SET supports_retry = true, supports_reindex = true
WHERE source IN ('addisbiz', 'etrade');

-- Coverage counts scan active businesses only.
CREATE INDEX IF NOT EXISTS idx_businesses_active
    ON businesses (id)
    WHERE deleted_at IS NULL AND merged_into IS NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_businesses_active;
ALTER TABLE source_registry
    DROP COLUMN IF EXISTS supports_retry,
    DROP COLUMN IF EXISTS supports_reindex;
DROP TABLE IF EXISTS crawl_worker_state;
DROP TABLE IF EXISTS crawl_commands;
DROP TABLE IF EXISTS crawl_control;
