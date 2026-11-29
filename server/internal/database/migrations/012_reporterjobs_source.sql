-- +goose Up
-- Ethiopian Reporter Jobs is a third page-crawler source. Its profiles are
-- employer-submitted directory rows: no TIN, no registration date, and no
-- legal form. See docs/superpowers/specs/2026-11-29-reporterjobs-employer-ingestion-design.md.
ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_data_source;
ALTER TABLE businesses ADD CONSTRAINT chk_data_source CHECK (
    data_source IN ('manual', 'addisbiz', 'etrade', 'reporterjobs')
);

INSERT INTO source_registry (
    source, display_name, kind, trust_rank, enabled, notes,
    supports_retry, supports_reindex
) VALUES (
    'reporterjobs', 'Ethiopian Reporter Jobs', 'page', 35, true,
    'Public employer directory; employer-submitted profiles.',
    true, true
);

INSERT INTO crawl_control (source, desired_state, note, updated_by)
VALUES (
    'reporterjobs', 'stopped',
    'Seeded by migration; start the first run from the admin UI.',
    'system'
);

INSERT INTO sector_aliases (source, alias_slug, sector_id)
SELECT 'reporterjobs', mapping.alias_slug, s.id
FROM (VALUES
    ('advertising-and-marketing', 'advertising-promotion'),
    ('agriculture-fishing-forestry', 'agriculture'),
    ('automotive-and-aviation', 'automotive'),
    ('banking-microfinance-insurance', 'business-professional-services'),
    ('construction', 'construction'),
    ('creative-arts-design-and-entertainment', 'advertising-promotion'),
    ('education-academic', 'education-university-school-training'),
    ('energy-utilities-environment', 'manufacturing-industry'),
    ('engineering-architecture', 'construction'),
    ('finance-and-economic', 'business-professional-services'),
    ('food-and-beverage', 'food-beverages'),
    ('governmental', 'government-and-other-organizations'),
    ('health-care-medical', 'health'),
    ('human-resources-talent-development-recruiting', 'business-professional-services'),
    ('ict-and-telecommunication', 'information-technology'),
    ('legal-services', 'business-professional-services'),
    ('manufacturing', 'manufacturing-industry'),
    ('media-and-communications', 'advertising-promotion'),
    ('ngo-non-profit-associations-humanitarian', 'associations-ngos'),
    ('pharmaceuticals', 'health'),
    ('real-estate-and-rental-and-leasing', 'construction'),
    ('retail-wholesale-fmcg', 'shopping'),
    ('school-university', 'education-university-school-training'),
    ('security-and-law-enforcement', 'government-and-other-organizations'),
    ('shipping-and-logistics', 'transport'),
    ('textiles-clothing-leather-and-fashion', 'manufacturing-industry'),
    ('transportation-and-warehousing', 'transport'),
    ('hospitality-and-tourism', 'hospitality'),
    ('events-and-conferences', 'hospitality')
) AS mapping(alias_slug, sector_slug)
JOIN sectors s ON s.slug = mapping.sector_slug;

-- +goose Down
-- Provenance is never silently destroyed by a schema rollback. A source that
-- has run leaves rows in several tables even when no business was created, so
-- every reference is checked. Production rollbacks use a forward fix.
-- +goose StatementBegin
DO $$
DECLARE
    n bigint := 0;
BEGIN
    SELECT count(*) INTO n FROM business_source_records WHERE source = 'reporterjobs';
    IF n = 0 THEN SELECT count(*) INTO n FROM business_sources WHERE source = 'reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM business_attributes WHERE source = 'reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM business_categories WHERE source = 'reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM business_phones WHERE source = 'reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM business_field_provenance WHERE source = 'reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM business_conflicts
        WHERE candidate_source = 'reporterjobs' OR chosen_source = 'reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM business_match_candidates
        WHERE left_source = 'reporterjobs' OR right_source = 'reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM crawl_runs WHERE source = 'reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM crawl_work WHERE source = 'reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM crawl_usage WHERE source = 'reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM crawl_commands WHERE source = 'reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM crawl_worker_state WHERE source = 'reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM businesses WHERE data_source = 'reporterjobs'; END IF;
    IF n > 0 THEN
        RAISE EXCEPTION 'cannot remove reporterjobs: % rows still reference it; use the source-removal runbook', n;
    END IF;
END $$;
-- +goose StatementEnd

DELETE FROM sector_aliases WHERE source = 'reporterjobs';
DELETE FROM crawl_control WHERE source = 'reporterjobs';
DELETE FROM source_registry WHERE source = 'reporterjobs';

ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_data_source;
ALTER TABLE businesses ADD CONSTRAINT chk_data_source CHECK (
    data_source IN ('manual', 'addisbiz', 'etrade')
);
