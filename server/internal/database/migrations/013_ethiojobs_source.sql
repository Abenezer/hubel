-- +goose Up
-- Ethiojobs is a fourth page-crawler source. Its profiles are employer-
-- maintained directory rows with no address, registration date, or legal form.
-- See docs/superpowers/specs/2026-11-29-ethiojobs-source-and-registry-design.md.
ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_data_source;
ALTER TABLE businesses ADD CONSTRAINT chk_data_source CHECK (
    data_source IN ('manual', 'addisbiz', 'etrade', 'reporterjobs', 'ethiojobs')
);

INSERT INTO source_registry (
    source, display_name, kind, trust_rank, enabled, notes,
    supports_retry, supports_reindex
) VALUES (
    'ethiojobs', 'Ethiojobs', 'page', 38, true,
    'Public employer directory; profiles parsed from structured page data.',
    true, true
);

INSERT INTO crawl_control (source, desired_state, note, updated_by)
VALUES (
    'ethiojobs', 'stopped',
    'Seeded by migration; start the first run from the admin UI.',
    'system'
);

-- The adapter resolves every industry to one of the canonical sector slugs, so
-- only those slugs need an alias row.
INSERT INTO sector_aliases (source, alias_slug, sector_id)
SELECT 'ethiojobs', slug, id FROM sectors;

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
        FROM business_source_records WHERE source = 'ethiojobs';
    IF n = 0 THEN SELECT count(*), 'business_sources' INTO n, ref_table
        FROM business_sources WHERE source = 'ethiojobs'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_attributes' INTO n, ref_table
        FROM business_attributes WHERE source = 'ethiojobs'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_categories' INTO n, ref_table
        FROM business_categories WHERE source = 'ethiojobs'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_phones' INTO n, ref_table
        FROM business_phones WHERE source = 'ethiojobs'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_field_provenance' INTO n, ref_table
        FROM business_field_provenance WHERE source = 'ethiojobs'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_conflicts' INTO n, ref_table
        FROM business_conflicts
        WHERE candidate_source = 'ethiojobs' OR chosen_source = 'ethiojobs'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_match_candidates' INTO n, ref_table
        FROM business_match_candidates
        WHERE left_source = 'ethiojobs' OR right_source = 'ethiojobs'; END IF;
    IF n = 0 THEN SELECT count(*), 'crawl_runs' INTO n, ref_table
        FROM crawl_runs WHERE source = 'ethiojobs'; END IF;
    IF n = 0 THEN SELECT count(*), 'crawl_work' INTO n, ref_table
        FROM crawl_work WHERE source = 'ethiojobs'; END IF;
    IF n = 0 THEN SELECT count(*), 'crawl_usage' INTO n, ref_table
        FROM crawl_usage WHERE source = 'ethiojobs'; END IF;
    IF n = 0 THEN SELECT count(*), 'crawl_commands' INTO n, ref_table
        FROM crawl_commands WHERE source = 'ethiojobs'; END IF;
    IF n = 0 THEN SELECT count(*), 'crawl_worker_state' INTO n, ref_table
        FROM crawl_worker_state WHERE source = 'ethiojobs'; END IF;
    IF n = 0 THEN SELECT count(*), 'businesses' INTO n, ref_table
        FROM businesses WHERE data_source = 'ethiojobs'; END IF;
    IF n > 0 THEN
        RAISE EXCEPTION 'cannot remove ethiojobs: % rows in % still reference it; use the source-removal runbook', n, ref_table;
    END IF;
END $$;
-- +goose StatementEnd

DELETE FROM sector_aliases WHERE source = 'ethiojobs';
DELETE FROM crawl_control WHERE source = 'ethiojobs';
DELETE FROM source_registry WHERE source = 'ethiojobs';

ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_data_source;
ALTER TABLE businesses ADD CONSTRAINT chk_data_source CHECK (
    data_source IN ('manual', 'addisbiz', 'etrade', 'reporterjobs')
);
