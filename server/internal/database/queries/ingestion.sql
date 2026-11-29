-- name: ListBusinessSources :many
SELECT business_id, source
FROM business_sources
WHERE business_id = ANY($1::uuid[])
ORDER BY business_id, source;

-- name: ResolveSource :one
SELECT source, display_name, trust_rank, enabled
FROM source_registry
WHERE source = @source;

-- name: TryAdvisoryLock :one
SELECT pg_try_advisory_lock(hashtext('crawler:' || @source::text))::boolean AS locked;

-- name: ReleaseAdvisoryLock :one
SELECT pg_advisory_unlock(hashtext('crawler:' || @source::text))::boolean AS released;

-- name: Usage :one
SELECT COALESCE(SUM(http_requests), 0)::bigint AS http_requests
FROM crawl_usage
WHERE day = @day::date AND source = @source;

-- name: AddUsage :exec
INSERT INTO crawl_usage (day, source, http_requests, details, updated_at)
VALUES (@day::date, @source, @requests::bigint, @details::jsonb, now())
ON CONFLICT (day, source) DO UPDATE SET
    http_requests = crawl_usage.http_requests + EXCLUDED.http_requests,
    details = (
        SELECT COALESCE(jsonb_object_agg(k, to_jsonb(total)), '{}'::jsonb)
        FROM (
            SELECT k, SUM(v)::bigint AS total
            FROM (
                SELECT key AS k, value::bigint AS v FROM jsonb_each_text(crawl_usage.details)
                UNION ALL
                SELECT key AS k, value::bigint AS v FROM jsonb_each_text(EXCLUDED.details)
            ) AS pairs
            GROUP BY k
        ) AS sums
    ),
    updated_at = now();

-- name: CreateRun :one
INSERT INTO crawl_runs (source, status, started_at, last_heartbeat_at, config)
SELECT @source, 'running', now(), now(), @config::jsonb
WHERE NOT EXISTS (
    SELECT 1 FROM crawl_runs
    WHERE source = @source AND status IN ('running', 'paused')
)
RETURNING id, source, status;

-- name: IncompleteRun :one
SELECT id, source, status
FROM crawl_runs
WHERE source = @source AND status IN ('running', 'paused')
ORDER BY started_at DESC NULLS LAST, id DESC
LIMIT 1;

-- name: ResumeRun :one
UPDATE crawl_runs
SET status = 'running',
    finished_at = NULL,
    last_heartbeat_at = now()
WHERE id = @id AND source = @source AND status IN ('running', 'paused')
RETURNING id, source, status;

-- name: GetRun :one
SELECT id, source, status
FROM crawl_runs
WHERE id = @id;

-- name: SeedWork :exec
INSERT INTO crawl_work (run_id, source, kind, url, external_key, depth, priority, status, next_attempt_at)
SELECT @run_id, (SELECT source FROM crawl_runs WHERE id = @run_id), v.kind, v.url, v.external_key, v.depth, v.priority, 'queued', now()
FROM jsonb_to_recordset(@items::jsonb) AS v(
    kind text,
    url text,
    external_key text,
    depth int,
    priority int
)
ON CONFLICT (run_id, kind, external_key) DO NOTHING;

-- name: ReclaimStale :execrows
UPDATE crawl_work
SET status = 'queued',
    next_attempt_at = now()
WHERE run_id = @run_id
  AND status = 'running'
  AND (started_at IS NULL OR started_at < now() - make_interval(secs => @lease_seconds::double precision));

-- name: ClaimWork :one
WITH next AS (
    SELECT c.id
    FROM crawl_work AS c
    WHERE c.run_id = @run_id
      AND c.status = 'queued'
      AND c.next_attempt_at <= now()
    ORDER BY c.priority, c.id
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
UPDATE crawl_work AS w
SET status = 'running',
    started_at = now(),
    attempts = w.attempts + 1
FROM next
WHERE w.id = next.id
RETURNING w.id, w.run_id, w.source, w.kind, w.url, w.external_key,
          w.depth, w.priority, w.attempts, w.status;

-- name: CompleteWorkItem :one
UPDATE crawl_work
SET status = @status,
    last_http_status = NULLIF(@http_status::int, 0),
    last_error = NULLIF(@err_text::text, ''),
    next_attempt_at = COALESCE(sqlc.narg('next_attempt_at')::timestamptz, next_attempt_at),
    finished_at = CASE WHEN @status IN ('done', 'failed', 'skipped') THEN now() ELSE NULL END
WHERE id = @id AND run_id = @run_id
RETURNING kind;

-- name: InsertWorkItem :exec
INSERT INTO crawl_work (run_id, source, kind, url, external_key, depth, priority, status, next_attempt_at)
VALUES (
    @run_id,
    (SELECT source FROM crawl_runs WHERE id = @run_id),
    @kind,
    @url,
    @external_key,
    @depth,
    @priority,
    'queued',
    now()
)
ON CONFLICT (run_id, kind, external_key) DO NOTHING;

-- name: UpdateRunCounters :exec
UPDATE crawl_runs
SET index_pages_done = COALESCE(index_pages_done, 0) + @index_done::bigint,
    detail_pages_done = COALESCE(detail_pages_done, 0) + @detail_done::bigint,
    records_new = COALESCE(records_new, 0) + @records_new::bigint,
    records_updated = COALESCE(records_updated, 0) + @records_updated::bigint,
    records_skipped = COALESCE(records_skipped, 0) + @records_skipped::bigint,
    records_invalid = COALESCE(records_invalid, 0) + @records_invalid::bigint,
    http_requests = COALESCE(http_requests, 0) + @http_requests::bigint,
    http_errors = COALESCE(http_errors, 0) + @http_errors::bigint
WHERE id = @id;

-- name: HasRunning :one
SELECT EXISTS (
    SELECT 1 FROM crawl_work WHERE run_id = @run_id AND status = 'running'
)::boolean AS has_running;

-- name: MarkRun :exec
UPDATE crawl_runs
SET status = @status,
    finished_at = CASE
        WHEN @status IN ('completed', 'failed', 'cancelled') THEN now()
        ELSE NULL
    END,
    last_heartbeat_at = CASE
        WHEN @status = 'running' THEN now()
        ELSE last_heartbeat_at
    END
WHERE id = @id;

-- name: Heartbeat :exec
UPDATE crawl_runs
SET last_heartbeat_at = now()
WHERE id = @id;

-- name: RunCounters :one
SELECT COALESCE(index_pages_done, 0)::bigint AS index_pages_done,
       COALESCE(detail_pages_done, 0)::bigint AS detail_pages_done,
       COALESCE(records_new, 0)::bigint AS records_new,
       COALESCE(records_updated, 0)::bigint AS records_updated,
       COALESCE(records_skipped, 0)::bigint AS records_skipped,
       COALESCE(records_invalid, 0)::bigint AS records_invalid,
       COALESCE(http_requests, 0)::bigint AS http_requests,
       COALESCE(http_errors, 0)::bigint AS http_errors
FROM crawl_runs
WHERE id = @id;

-- name: ResetFailed :execrows
UPDATE crawl_work
SET status = 'queued',
    attempts = 0,
    last_error = NULL,
    finished_at = NULL,
    next_attempt_at = now()
WHERE run_id = @run_id AND source = @source AND status = 'failed';

-- name: ListSourceRegistry :many
SELECT source, trust_rank, enabled
FROM source_registry
ORDER BY source;

-- name: GetSourceRecord :one
SELECT id, business_id, payload_hash, publish_status
FROM business_source_records
WHERE source = @source AND kind = @kind AND external_key = @external_key;

-- name: UpsertSourceRecord :one
INSERT INTO business_source_records (
    source, kind, external_key, tin, business_id, source_url, payload, payload_hash,
    publish_status, first_seen_at, last_seen_at, applied_at
) VALUES (
    @source, @kind, @external_key, NULLIF(@tin::text, '')::char(10), @business_id,
    @source_url, @payload::jsonb, @payload_hash, @publish_status, now(), now(), now()
)
ON CONFLICT (source, kind, external_key) DO UPDATE SET
    tin = EXCLUDED.tin,
    business_id = COALESCE(EXCLUDED.business_id, business_source_records.business_id),
    source_url = EXCLUDED.source_url,
    payload = EXCLUDED.payload,
    payload_hash = EXCLUDED.payload_hash,
    publish_status = EXCLUDED.publish_status,
    last_seen_at = now(),
    applied_at = now()
RETURNING id, business_id;

-- name: TouchSourceRecord :exec
UPDATE business_source_records
SET last_seen_at = now()
WHERE source = @source AND kind = @kind AND external_key = @external_key;

-- name: LockBusiness :one
SELECT id, tin, deleted_at, merged_into
FROM businesses
WHERE id = @id
FOR UPDATE;

-- name: FindBusinessByTIN :one
SELECT id, tin, deleted_at, merged_into
FROM businesses
WHERE tin = @tin AND deleted_at IS NULL
ORDER BY id
LIMIT 1;

-- name: FindDeletedBusinessByTIN :one
SELECT id, deleted_at
FROM businesses
WHERE tin = @tin AND deleted_at IS NOT NULL
ORDER BY id
LIMIT 1;

-- name: FindBusinessBySourceTIN :one
SELECT b.id, b.tin, b.deleted_at, b.merged_into
FROM business_source_records sr
JOIN businesses b ON b.id = sr.business_id
WHERE sr.source = 'etrade'
  AND sr.tin = @tin::char(10)
ORDER BY b.id
LIMIT 1;

-- name: FindPhoneCandidates :many
WITH matched AS MATERIALIZED (
    SELECT b.id,
           COALESCE(similarity(b.normalized_name, @name::text), 0)::float8 AS name_similarity
    FROM businesses b
    WHERE b.deleted_at IS NULL
      AND b.merged_into IS NULL
      AND b.id IN (
          SELECT bp.business_id
          FROM business_phones bp
          WHERE right(bp.normalized, 9) = ANY(@phones::text[])
      )
    ORDER BY name_similarity DESC, b.id
    LIMIT 50
)
SELECT b.id,
       b.tin,
       b.address,
       COALESCE((
           SELECT btrim(sr.tin)
           FROM business_source_records sr
           WHERE sr.business_id = b.id
             AND sr.source = 'etrade'
             AND sr.tin IS NOT NULL
           ORDER BY sr.id
           LIMIT 1
       ), '')::text AS source_tin,
       matched.name_similarity,
       true::boolean AS phone_exact,
       (b.website IS NOT NULL AND @domain::text <> '' AND
        split_part(split_part(lower(regexp_replace(b.website, '^https?://(www\.)?', '')), '/', 1), '?', 1) = @domain::text
       )::boolean AS domain_exact,
       EXISTS (
           SELECT 1 FROM business_sources bs
           WHERE bs.business_id = b.id AND bs.source = @source::text
       )::boolean AS same_source,
       (cardinality(@category_slugs::text[]) > 0 AND EXISTS (
           SELECT 1 FROM business_categories bc
           WHERE bc.business_id = b.id AND bc.category_slug = ANY(@category_slugs::text[])
       ))::boolean AS same_category,
       COALESCE(anchor.source, b.data_source) AS anchor_source,
       COALESCE(anchor.external_key, b.id::text) AS anchor_key
FROM matched
JOIN businesses b ON b.id = matched.id
LEFT JOIN LATERAL (
    SELECT sr.source, sr.external_key
    FROM business_source_records sr
    WHERE sr.business_id = b.id
    ORDER BY sr.id
    LIMIT 1
) anchor ON true
ORDER BY matched.name_similarity DESC, b.id;

-- name: FindDomainCandidates :many
WITH matched AS MATERIALIZED (
    SELECT b.id,
           COALESCE(similarity(b.normalized_name, @name::text), 0)::float8 AS name_similarity
    FROM businesses b
    WHERE b.deleted_at IS NULL
      AND b.merged_into IS NULL
      AND b.website IS NOT NULL
      AND split_part(split_part(lower(regexp_replace(b.website, '^https?://(www\.)?', '')), '/', 1), '?', 1) = @domain::text
    ORDER BY name_similarity DESC, b.id
    LIMIT 50
)
SELECT b.id,
       b.tin,
       b.address,
       COALESCE((
           SELECT btrim(sr.tin)
           FROM business_source_records sr
           WHERE sr.business_id = b.id
             AND sr.source = 'etrade'
             AND sr.tin IS NOT NULL
           ORDER BY sr.id
           LIMIT 1
       ), '')::text AS source_tin,
       matched.name_similarity,
       EXISTS (
           SELECT 1 FROM business_phones bp
           WHERE bp.business_id = b.id
             AND right(bp.normalized, 9) = ANY(@phones::text[])
       )::boolean AS phone_exact,
       true::boolean AS domain_exact,
       EXISTS (
           SELECT 1 FROM business_sources bs
           WHERE bs.business_id = b.id AND bs.source = @source::text
       )::boolean AS same_source,
       (cardinality(@category_slugs::text[]) > 0 AND EXISTS (
           SELECT 1 FROM business_categories bc
           WHERE bc.business_id = b.id AND bc.category_slug = ANY(@category_slugs::text[])
       ))::boolean AS same_category,
       COALESCE(anchor.source, b.data_source) AS anchor_source,
       COALESCE(anchor.external_key, b.id::text) AS anchor_key
FROM matched
JOIN businesses b ON b.id = matched.id
LEFT JOIN LATERAL (
    SELECT sr.source, sr.external_key
    FROM business_source_records sr
    WHERE sr.business_id = b.id
    ORDER BY sr.id
    LIMIT 1
) anchor ON true
ORDER BY matched.name_similarity DESC, b.id;

-- name: FindNameCandidates :many
WITH matched AS MATERIALIZED (
    SELECT b.id,
           COALESCE(similarity(b.normalized_name, @name::text), 0)::float8 AS name_similarity
    FROM businesses b
    WHERE b.deleted_at IS NULL
      AND b.merged_into IS NULL
      AND b.normalized_name IS NOT NULL
      AND b.normalized_name % @name::text
      AND similarity(b.normalized_name, @name::text) >= 0.45
      AND (@city::text = '' OR b.address ILIKE '%' || @city::text || '%')
    ORDER BY name_similarity DESC, b.id
    LIMIT 50
)
SELECT b.id,
       b.tin,
       b.address,
       COALESCE((
           SELECT btrim(sr.tin)
           FROM business_source_records sr
           WHERE sr.business_id = b.id
             AND sr.source = 'etrade'
             AND sr.tin IS NOT NULL
           ORDER BY sr.id
           LIMIT 1
       ), '')::text AS source_tin,
       matched.name_similarity,
       EXISTS (
           SELECT 1 FROM business_phones bp
           WHERE bp.business_id = b.id
             AND right(bp.normalized, 9) = ANY(@phones::text[])
       )::boolean AS phone_exact,
       (b.website IS NOT NULL AND @domain::text <> '' AND
        split_part(split_part(lower(regexp_replace(b.website, '^https?://(www\.)?', '')), '/', 1), '?', 1) = @domain::text
       )::boolean AS domain_exact,
       EXISTS (
           SELECT 1 FROM business_sources bs
           WHERE bs.business_id = b.id AND bs.source = @source::text
       )::boolean AS same_source,
       (cardinality(@category_slugs::text[]) > 0 AND EXISTS (
           SELECT 1 FROM business_categories bc
           WHERE bc.business_id = b.id AND bc.category_slug = ANY(@category_slugs::text[])
       ))::boolean AS same_category,
       COALESCE(anchor.source, b.data_source) AS anchor_source,
       COALESCE(anchor.external_key, b.id::text) AS anchor_key
FROM matched
JOIN businesses b ON b.id = matched.id
LEFT JOIN LATERAL (
    SELECT sr.source, sr.external_key
    FROM business_source_records sr
    WHERE sr.business_id = b.id
    ORDER BY sr.id
    LIMIT 1
) anchor ON true
ORDER BY matched.name_similarity DESC, b.id;

-- name: GetMatchCandidate :one
SELECT id, status, updated_at
FROM business_match_candidates
WHERE left_source = @left_source
  AND left_key = @left_key
  AND COALESCE(right_source, '') = COALESCE(@right_source, '')
  AND COALESCE(right_key, '') = COALESCE(@right_key, '');

-- name: InsertMatchCandidate :one
INSERT INTO business_match_candidates (
    left_source, left_key, right_source, right_key, business_id, score, features, status,
    created_at, updated_at
) VALUES (
    @left_source, @left_key, @right_source, @right_key, @business_id, @score::float8,
    @features::jsonb, @status, now(), now()
)
RETURNING id;

-- name: UpdateMatchCandidate :exec
UPDATE business_match_candidates
SET business_id = @business_id,
    score = @score::float8,
    features = @features::jsonb,
    status = @status,
    updated_at = now()
WHERE id = @id;

-- name: InsertIngestedBusiness :one
INSERT INTO businesses (
    tin, registered_name, trade_name, business_type, operational_status, registration_date,
    address, contact_phone, website, data_source, source_synced_at, quality_flags, normalized_name
) VALUES (
    NULLIF(@tin::text, ''),
    @registered_name,
    NULLIF(@trade_name::text, ''),
    @business_type,
    @operational_status,
    sqlc.narg('registration_date')::date,
    @address,
    NULLIF(@contact_phone::text, ''),
    NULLIF(@website::text, ''),
    @data_source,
    now(),
    @quality_flags::jsonb,
    @normalized_name
)
RETURNING id;

-- name: UpdateBusinessContactPhone :exec
UPDATE businesses
SET contact_phone = NULLIF(@contact_phone::text, ''),
    source_synced_at = now()
WHERE id = @id;

-- name: ClearBusinessContactPhone :exec
UPDATE businesses
SET contact_phone = NULL,
    source_synced_at = now()
WHERE id = @id;

-- name: GetContactPhoneForPreservation :one
SELECT COALESCE(b.contact_phone::text, '')::text AS contact_phone,
       EXISTS (
           SELECT 1 FROM memberships m
           WHERE m.business_id = b.id AND m.role = 'owner'
       )::boolean AS has_owner
FROM businesses b
WHERE b.id = @id;

-- name: InsertLegacyBusinessPhone :execrows
INSERT INTO business_phones (
    business_id, source, kind, number, normalized, is_primary
)
SELECT b.id,
       @source,
       'other',
       @number,
       @normalized,
       NOT EXISTS (
           SELECT 1 FROM business_phones p
           WHERE p.business_id = b.id AND p.is_primary
       )
FROM businesses b
WHERE b.id = @business_id
  AND @normalized::text <> ''
  AND NOT EXISTS (
      SELECT 1 FROM business_phones p
      WHERE p.business_id = b.id
        AND right(regexp_replace(COALESCE(p.normalized, ''), '\D', '', 'g'), 9)
            = right(@normalized::text, 9)
  )
ON CONFLICT DO NOTHING;

-- name: LegacyPhoneRowExists :one
SELECT EXISTS (
    SELECT 1 FROM business_phones p
    WHERE p.business_id = @business_id
      AND p.source IN ('owner', 'manual')
      AND right(regexp_replace(COALESCE(p.normalized, ''), '\D', '', 'g'), 9)
          = right(@normalized::text, 9)
) AS exists;

-- name: UpsertOwnerClaimSource :exec
INSERT INTO business_sources (
    business_id, source, trust_rank_at_link, link_method, confidence,
    first_linked_at, last_synced_at, status
)
SELECT @business_id, sr.source, sr.trust_rank, 'claim', NULL, now(), now(), 'active'
FROM source_registry sr
WHERE sr.source = 'owner'
ON CONFLICT (business_id, source) DO UPDATE SET
    trust_rank_at_link = EXCLUDED.trust_rank_at_link,
    link_method = EXCLUDED.link_method,
    last_synced_at = now(),
    status = 'active';

-- name: EnsureOwnerPhone :exec
INSERT INTO business_phones (
    business_id, source, kind, number, normalized, is_primary
)
SELECT b.id,
       'owner',
       'other',
       btrim(b.contact_phone),
       regexp_replace(b.contact_phone, '\D', '', 'g'),
       NOT EXISTS (
           SELECT 1 FROM business_phones p
           WHERE p.business_id = b.id AND p.is_primary
       )
FROM businesses b
WHERE b.id = @business_id
  AND b.contact_phone IS NOT NULL
  AND btrim(b.contact_phone) <> ''
  AND regexp_replace(b.contact_phone, '\D', '', 'g') <> ''
  AND NOT EXISTS (
      SELECT 1 FROM business_phones p
      WHERE p.business_id = b.id
        AND p.source = 'owner'
        AND p.normalized = regexp_replace(b.contact_phone, '\D', '', 'g')
  )
ON CONFLICT DO NOTHING;

-- name: TouchBusinessSync :exec
UPDATE businesses
SET source_synced_at = now()
WHERE id = @id;

-- name: DeleteBusinessPhonesBySource :exec
DELETE FROM business_phones
WHERE business_id = @business_id AND source = @source;

-- name: InsertBusinessPhone :exec
INSERT INTO business_phones (business_id, source, kind, number, normalized, is_primary)
VALUES (@business_id, @source, @kind, @number, NULLIF(@normalized::text, ''), false);

-- name: ClearPrimaryPhones :exec
UPDATE business_phones
SET is_primary = false
WHERE business_id = @business_id AND is_primary;

-- name: SelectPrimaryPhone :one
SELECT bp.id, bp.number, bp.source
FROM business_phones bp
LEFT JOIN business_sources bs
    ON bs.business_id = bp.business_id AND bs.source = bp.source
WHERE bp.business_id = @business_id
ORDER BY (bp.source = 'owner') DESC,
         COALESCE(bs.trust_rank_at_link, 999) ASC,
         CASE bp.kind
             WHEN 'mobile' THEN 0
             WHEN 'office' THEN 1
             WHEN 'fax' THEN 2
             ELSE 3
         END,
         bp.updated_at DESC NULLS LAST,
         bp.id
LIMIT 1;

-- name: SetPrimaryPhone :exec
UPDATE business_phones
SET is_primary = true
WHERE id = @id;

-- name: DeleteBusinessCategoriesBySource :exec
DELETE FROM business_categories
WHERE business_id = @business_id AND source = @source;

-- name: InsertBusinessCategory :exec
INSERT INTO business_categories (
    business_id, source, sector_id, sector_slug, category_slug, sector_label, category_label
) VALUES (
    @business_id, @source, @sector_id, @sector_slug, @category_slug, @sector_label, @category_label
);

-- name: ListSectorAliases :many
SELECT source, alias_slug, sector_id FROM sector_aliases;

-- name: DeleteBusinessAttributesBySource :exec
DELETE FROM business_attributes
WHERE business_id = @business_id AND source = @source;

-- name: InsertBusinessAttribute :exec
INSERT INTO business_attributes (
    business_id, source, key, label, value, raw, source_record_id
) VALUES (
    @business_id, @source, @key, @label, @value, @raw::jsonb, @source_record_id
);

-- name: UpsertBusinessSource :exec
INSERT INTO business_sources (
    business_id, source, trust_rank_at_link, link_method, confidence, first_linked_at,
    last_synced_at, status
) VALUES (
    @business_id, @source, @trust_rank, @link_method, @confidence::float8, now(), now(), 'active'
)
ON CONFLICT (business_id, source) DO UPDATE SET
    trust_rank_at_link = EXCLUDED.trust_rank_at_link,
    last_synced_at = now(),
    status = 'active';

-- name: GetBusinessQualityState :one
SELECT tin,
       address,
       COALESCE(website, '')::text AS website,
       COALESCE(contact_email, '')::text AS contact_email,
       data_source,
       quality_flags
FROM businesses
WHERE id = @id;

-- name: CountBusinessPhones :one
SELECT count(*)::bigint AS phones
FROM business_phones
WHERE business_id = @business_id;

-- name: HasBusinessSource :one
SELECT EXISTS (
    SELECT 1 FROM business_sources
    WHERE business_id = @business_id AND source = @source
)::boolean AS linked;

-- name: UpdateBusinessQualityFlags :exec
UPDATE businesses
SET quality_flags = @quality_flags::jsonb
WHERE id = @id;

-- name: GetFieldProvenanceSource :one
SELECT source
FROM business_field_provenance
WHERE business_id = @business_id AND field = @field;

-- name: DeleteFieldProvenance :exec
DELETE FROM business_field_provenance
WHERE business_id = @business_id AND field = @field;

-- name: ClearBusinessWebsite :exec
UPDATE businesses
SET website = NULL,
    source_synced_at = now()
WHERE id = @id;

-- name: UpsertFieldProvenance :exec
INSERT INTO business_field_provenance (
    business_id, field, source, source_record_id, value_hash, chosen_at
) VALUES (
    @business_id, @field, @source, @source_record_id, @value_hash, now()
)
ON CONFLICT (business_id, field) DO UPDATE SET
    source = EXCLUDED.source,
    source_record_id = EXCLUDED.source_record_id,
    value_hash = EXCLUDED.value_hash,
    chosen_at = now();
