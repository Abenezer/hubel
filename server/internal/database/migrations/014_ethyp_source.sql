-- +goose Up
-- Ethiopia YP (ethyp) is a fifth page-crawler source. Its profiles are
-- user-/network-submitted directory rows: no public email, TIN, registration
-- date, or legal form. See
-- docs/superpowers/specs/2026-12-01-ethyp-source-design.md.
ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_data_source;
ALTER TABLE businesses ADD CONSTRAINT chk_data_source CHECK (
    data_source IN ('manual', 'addisbiz', 'etrade', 'reporterjobs', 'ethiojobs', 'ethyp')
);

INSERT INTO source_registry (
    source, display_name, kind, trust_rank, enabled, notes,
    supports_retry, supports_reindex
) VALUES (
    'ethyp', 'Ethiopia YP', 'page', 45, true,
    'Public business directory; companies discovered through the category tree.',
    true, true
);

INSERT INTO crawl_control (source, desired_state, note, updated_by)
VALUES (
    'ethyp', 'stopped',
    'Seeded by migration; start the first run from the admin UI.',
    'system'
);

-- The adapter emits only canonical sector slugs, so only those slugs need an
-- alias row.
INSERT INTO sector_aliases (source, alias_slug, sector_id)
SELECT 'ethyp', slug, id FROM sectors;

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
        FROM business_source_records WHERE source = 'ethyp';
    IF n = 0 THEN SELECT count(*), 'business_sources' INTO n, ref_table
        FROM business_sources WHERE source = 'ethyp'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_attributes' INTO n, ref_table
        FROM business_attributes WHERE source = 'ethyp'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_categories' INTO n, ref_table
        FROM business_categories WHERE source = 'ethyp'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_phones' INTO n, ref_table
        FROM business_phones WHERE source = 'ethyp'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_field_provenance' INTO n, ref_table
        FROM business_field_provenance WHERE source = 'ethyp'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_conflicts' INTO n, ref_table
        FROM business_conflicts
        WHERE candidate_source = 'ethyp' OR chosen_source = 'ethyp'; END IF;
    IF n = 0 THEN SELECT count(*), 'business_match_candidates' INTO n, ref_table
        FROM business_match_candidates
        WHERE left_source = 'ethyp' OR right_source = 'ethyp'; END IF;
    IF n = 0 THEN SELECT count(*), 'crawl_runs' INTO n, ref_table
        FROM crawl_runs WHERE source = 'ethyp'; END IF;
    IF n = 0 THEN SELECT count(*), 'crawl_work' INTO n, ref_table
        FROM crawl_work WHERE source = 'ethyp'; END IF;
    IF n = 0 THEN SELECT count(*), 'crawl_usage' INTO n, ref_table
        FROM crawl_usage WHERE source = 'ethyp'; END IF;
    IF n = 0 THEN SELECT count(*), 'crawl_commands' INTO n, ref_table
        FROM crawl_commands WHERE source = 'ethyp'; END IF;
    IF n = 0 THEN SELECT count(*), 'crawl_worker_state' INTO n, ref_table
        FROM crawl_worker_state WHERE source = 'ethyp'; END IF;
    IF n = 0 THEN SELECT count(*), 'businesses' INTO n, ref_table
        FROM businesses WHERE data_source = 'ethyp'; END IF;
    IF n > 0 THEN
        RAISE EXCEPTION 'cannot remove ethyp: % rows in % still reference it; use the source-removal runbook', n, ref_table;
    END IF;
END $$;
-- +goose StatementEnd

DELETE FROM sector_aliases WHERE source = 'ethyp';
DELETE FROM crawl_control WHERE source = 'ethyp';
DELETE FROM source_registry WHERE source = 'ethyp';

ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_data_source;
ALTER TABLE businesses ADD CONSTRAINT chk_data_source CHECK (
    data_source IN ('manual', 'addisbiz', 'etrade', 'reporterjobs', 'ethiojobs')
);
