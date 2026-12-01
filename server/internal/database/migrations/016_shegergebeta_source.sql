-- +goose Up
-- Sheger Gebeta (shegergebeta.com) is a seventh page-crawler source. Its
-- public site renders place listings from an anonymous GraphQL API, so the
-- adapter asks the shared page driver for JSON POSTs; the driver still owns
-- pacing, robots policy, retries, budgets, persistence, and publishing. The
-- adapter lives in server/internal/ingest/sources/shegergebeta.
ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_data_source;
ALTER TABLE businesses ADD CONSTRAINT chk_data_source CHECK (
    data_source IN ('manual', 'addisbiz', 'etrade', 'reporterjobs', 'ethiojobs', 'ethyp', 'hulunem', 'shegergebeta')
);

INSERT INTO source_registry (
    source, display_name, kind, trust_rank, enabled, notes,
    supports_retry, supports_reindex
) VALUES (
    'shegergebeta', 'Sheger Gebeta', 'page', 48, true,
    'Public restaurant, cafe, and hotel directory; places discovered through the GraphQL API.',
    true, true
);

INSERT INTO crawl_control (source, desired_state, note, updated_by)
VALUES (
    'shegergebeta', 'stopped',
    'Seeded by migration; start the first run from the admin UI.',
    'system'
);

-- The adapter emits only canonical sector slugs, so only those slugs need an
-- alias row.
INSERT INTO sector_aliases (source, alias_slug, sector_id)
SELECT 'shegergebeta', slug, id FROM sectors;

-- +goose Down
-- Provenance is never silently destroyed by a schema rollback. Every table that
-- can reference the source is checked, and the first non-empty one names
-- itself in the error. Production rollbacks use a forward fix.
-- +goose StatementBegin
DO $$
DECLARE
    n bigint := 0;
    ref_table text := '';
BEGIN
    SELECT count(*), 'business_source_records' INTO n, ref_table
        FROM business_source_records WHERE source = 'shegergebeta';
    IF n = 0 THEN SELECT count(*), 'business_sources' INTO n, ref_table
        FROM business_sources WHERE source = 'shegergebeta'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_attributes' INTO n, ref_table
        FROM business_attributes WHERE source = 'shegergebeta'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_categories' INTO n, ref_table
        FROM business_categories WHERE source = 'shegergebeta'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_phones' INTO n, ref_table
        FROM business_phones WHERE source = 'shegergebeta'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_field_provenance' INTO n, ref_table
        FROM business_field_provenance WHERE source = 'shegergebeta'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_conflicts' INTO n, ref_table
        FROM business_conflicts
        WHERE candidate_source = 'shegergebeta' OR chosen_source = 'shegergebeta'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_match_candidates' INTO n, ref_table
        FROM business_match_candidates
        WHERE left_source = 'shegergebeta' OR right_source = 'shegergebeta'; END IF;
    IF n = 0 THEN SELECT count(*), 'crawl_runs' INTO n, ref_table
        FROM crawl_runs WHERE source = 'shegergebeta'; END IF;
    IF n = 0 THEN SELECT count(*), 'crawl_work' INTO n, ref_table
        FROM crawl_work WHERE source = 'shegergebeta'; END IF;
    IF n = 0 THEN SELECT count(*), 'crawl_usage' INTO n, ref_table
        FROM crawl_usage WHERE source = 'shegergebeta'; END IF;
    IF n = 0 THEN SELECT count(*), 'crawl_commands' INTO n, ref_table
        FROM crawl_commands WHERE source = 'shegergebeta'; END IF;
    IF n = 0 THEN SELECT count(*), 'crawl_worker_state' INTO n, ref_table
        FROM crawl_worker_state WHERE source = 'shegergebeta'; END IF;
    IF n = 0 THEN SELECT count(*), 'businesses' INTO n, ref_table
        FROM businesses WHERE data_source = 'shegergebeta'; END IF;
    IF n > 0 THEN
        RAISE EXCEPTION 'cannot remove shegergebeta: % rows in % still reference it; use the source-removal runbook', n, ref_table;
    END IF;
END $$;
-- +goose StatementEnd

DELETE FROM sector_aliases WHERE source = 'shegergebeta';
DELETE FROM crawl_control WHERE source = 'shegergebeta';
DELETE FROM source_registry WHERE source = 'shegergebeta';

ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_data_source;
ALTER TABLE businesses ADD CONSTRAINT chk_data_source CHECK (
    data_source IN ('manual', 'addisbiz', 'etrade', 'reporterjobs', 'ethiojobs', 'ethyp', 'hulunem')
);
