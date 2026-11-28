-- Etrade source-local queries. Shared publishing (source records, identity,
-- field authority, conflicts) lives in queries/ingestion.sql and is not
-- duplicated here.

-- name: GetProbe :one
SELECT tin, status, attempts, last_http_status, last_error,
       first_attempt_at, last_attempt_at, next_attempt_at, fetched_at, quality_flags
FROM etrade_tin_probes
WHERE tin = @tin;

-- name: UpsertProbe :exec
INSERT INTO etrade_tin_probes (
    tin, status, attempts, last_http_status, last_error,
    first_attempt_at, last_attempt_at, next_attempt_at, fetched_at, quality_flags
) VALUES (
    @tin::char(10), @status, 1,
    sqlc.narg('last_http_status')::int, NULLIF(sqlc.narg('last_error')::text, ''),
    now(), now(), sqlc.narg('next_attempt_at')::timestamptz,
    CASE WHEN @status IN ('fetched', 'partial') THEN now() ELSE NULL END,
    @quality_flags::jsonb
)
ON CONFLICT (tin) DO UPDATE SET
    status = EXCLUDED.status,
    attempts = etrade_tin_probes.attempts + 1,
    last_http_status = EXCLUDED.last_http_status,
    last_error = EXCLUDED.last_error,
    last_attempt_at = now(),
    next_attempt_at = EXCLUDED.next_attempt_at,
    fetched_at = COALESCE(EXCLUDED.fetched_at, etrade_tin_probes.fetched_at),
    quality_flags = EXCLUDED.quality_flags;

-- name: EnqueueFetchJob :execrows
INSERT INTO etrade_tin_fetch_jobs (tin, priority, status)
VALUES (@tin::char(10), @priority, 'queued')
ON CONFLICT (tin) DO UPDATE SET
    priority = GREATEST(etrade_tin_fetch_jobs.priority, EXCLUDED.priority),
    status = 'queued',
    requested_at = now()
WHERE etrade_tin_fetch_jobs.status IN ('queued', 'failed');

-- name: ClaimFetchJob :one
UPDATE etrade_tin_fetch_jobs
SET status = 'running',
    started_at = now(),
    attempts = attempts + 1
WHERE tin = (
    SELECT tin
    FROM etrade_tin_fetch_jobs
    WHERE status = 'queued'
    ORDER BY priority, requested_at
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
RETURNING tin, priority, attempts;

-- name: FinishFetchJob :exec
UPDATE etrade_tin_fetch_jobs
SET status = @status,
    finished_at = now(),
    last_error = NULLIF(sqlc.narg('last_error')::text, '')
WHERE tin = @tin;

-- name: EnqueueDueTINs :execrows
INSERT INTO etrade_tin_fetch_jobs (tin, priority, status)
SELECT tin, 200, 'queued'
FROM etrade_tin_probes
WHERE next_attempt_at IS NOT NULL AND next_attempt_at <= now()
ON CONFLICT (tin) DO UPDATE SET
    priority = LEAST(etrade_tin_fetch_jobs.priority, EXCLUDED.priority),
    status = 'queued',
    requested_at = now()
WHERE etrade_tin_fetch_jobs.status IN ('done', 'failed');

-- name: GetEtradeState :one
SELECT mode, last_seen, current_tin, note
FROM etrade_crawl_state
WHERE id = 1;

-- name: UpdateEtradeState :exec
UPDATE etrade_crawl_state
SET mode = sqlc.narg('mode')::text,
    current_tin = sqlc.narg('current_tin')::char(10),
    note = sqlc.narg('note')::text,
    last_seen = now()
WHERE id = 1;

-- name: NextRange :one
UPDATE etrade_crawl_ranges
SET status = 'active',
    updated_at = now()
WHERE id = (
    SELECT id
    FROM etrade_crawl_ranges
    WHERE status IN ('active', 'queued')
    ORDER BY CASE WHEN status = 'active' THEN 0 ELSE 1 END, priority, start_tin
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
RETURNING id, name, status, start_tin, end_tin, last_tin, consecutive_absent, probe_count, hit_count;

-- name: UpdateRange :exec
UPDATE etrade_crawl_ranges
SET last_tin = @last_tin,
    consecutive_absent = @consecutive_absent,
    probe_count = probe_count + @probe_increment,
    hit_count = hit_count + @hit_increment,
    status = @status,
    updated_at = now()
WHERE id = @id;

-- name: ListRanges :many
SELECT id, name, status, start_tin, end_tin, last_tin, priority, consecutive_absent, probe_count, hit_count
FROM etrade_crawl_ranges
ORDER BY priority, start_tin;

-- name: GetLicensesByBusiness :many
SELECT id, business_id, main_guid, license_number, trade_name, status, status_description,
       capital, region, zone, woreda, kebele, house_no, mobile_phone, regular_phone,
       renewed_from, renewed_to, cancellation_date, activity_groups, detail_fetched_at,
       created_at, updated_at
FROM business_licenses
WHERE business_id = @business_id
ORDER BY renewed_to DESC NULLS LAST, license_number;

-- name: UpsertLicense :one
INSERT INTO business_licenses (
    business_id, main_guid, license_number, trade_name, status, status_description, capital,
    region, zone, woreda, kebele, house_no, mobile_phone, regular_phone,
    renewed_from, renewed_to, cancellation_date, activity_groups, detail_fetched_at
) VALUES (
    @business_id,
    sqlc.narg('main_guid')::uuid,
    @license_number,
    NULLIF(@trade_name, ''),
    sqlc.narg('status')::int,
    NULLIF(@status_description, ''),
    sqlc.narg('capital')::numeric,
    NULLIF(@region, ''), NULLIF(@zone, ''), NULLIF(@woreda, ''),
    NULLIF(@kebele, ''), NULLIF(@house_no, ''),
    NULLIF(@mobile_phone, ''), NULLIF(@regular_phone, ''),
    sqlc.narg('renewed_from')::date,
    sqlc.narg('renewed_to')::date,
    sqlc.narg('cancellation_date')::date,
    @activity_groups::jsonb,
    sqlc.narg('detail_fetched_at')::timestamptz
)
ON CONFLICT (license_number) WHERE license_number IS NOT NULL DO UPDATE SET
    business_id = EXCLUDED.business_id,
    main_guid = COALESCE(EXCLUDED.main_guid, business_licenses.main_guid),
    trade_name = COALESCE(EXCLUDED.trade_name, business_licenses.trade_name),
    status = COALESCE(EXCLUDED.status, business_licenses.status),
    status_description = COALESCE(EXCLUDED.status_description, business_licenses.status_description),
    capital = COALESCE(EXCLUDED.capital, business_licenses.capital),
    region = COALESCE(EXCLUDED.region, business_licenses.region),
    zone = COALESCE(EXCLUDED.zone, business_licenses.zone),
    woreda = COALESCE(EXCLUDED.woreda, business_licenses.woreda),
    kebele = COALESCE(EXCLUDED.kebele, business_licenses.kebele),
    house_no = COALESCE(EXCLUDED.house_no, business_licenses.house_no),
    mobile_phone = COALESCE(EXCLUDED.mobile_phone, business_licenses.mobile_phone),
    regular_phone = COALESCE(EXCLUDED.regular_phone, business_licenses.regular_phone),
    renewed_from = COALESCE(EXCLUDED.renewed_from, business_licenses.renewed_from),
    renewed_to = COALESCE(EXCLUDED.renewed_to, business_licenses.renewed_to),
    cancellation_date = COALESCE(EXCLUDED.cancellation_date, business_licenses.cancellation_date),
    activity_groups = CASE
        WHEN EXCLUDED.detail_fetched_at IS NOT NULL THEN EXCLUDED.activity_groups
        ELSE business_licenses.activity_groups
    END,
    detail_fetched_at = COALESCE(EXCLUDED.detail_fetched_at, business_licenses.detail_fetched_at),
    updated_at = now()
RETURNING id;

-- name: GetManagersByBusiness :many
SELECT id, business_id, position, name, name_en, created_at, updated_at
FROM business_managers
WHERE business_id = @business_id
ORDER BY position, name_en NULLS LAST, name NULLS LAST;

-- name: DeleteManagers :exec
DELETE FROM business_managers WHERE business_id = @business_id;

-- name: InsertManager :exec
INSERT INTO business_managers (business_id, position, name, name_en)
VALUES (@business_id, NULLIF(@position, ''), NULLIF(@name, ''), NULLIF(@name_en, ''));

-- name: GetLegalConditions :many
SELECT code, business_type, description
FROM legal_conditions
ORDER BY code;

-- name: RecordSurveySample :exec
INSERT INTO etrade_survey_samples (block_start, tin, http_status, hit)
VALUES (@block_start, @tin::char(10), sqlc.narg('http_status')::int, @hit);

-- name: SeedRange :exec
INSERT INTO etrade_crawl_ranges (name, start_tin, end_tin, last_tin, priority, status)
SELECT @name, @start_tin, @end_tin, @start_tin, @priority, 'queued'
WHERE NOT EXISTS (SELECT 1 FROM etrade_crawl_ranges WHERE name = @name);

-- name: CountProbesByStatus :many
SELECT status, count(*)::bigint AS count
FROM etrade_tin_probes
GROUP BY status;

-- name: ListRecentProbeErrors :many
SELECT tin, status, last_http_status, last_error, next_attempt_at, last_attempt_at
FROM etrade_tin_probes
WHERE status = 'failed'
ORDER BY last_attempt_at DESC NULLS LAST
LIMIT @limit_count;

-- name: ListSourceRecordsByTIN :many
SELECT id, source, kind, external_key, tin, business_id, source_url, payload, payload_hash,
       publish_status, conflict_note, first_seen_at, last_seen_at, applied_at, indexed_at
FROM business_source_records
WHERE tin = @tin
ORDER BY first_seen_at NULLS LAST, id;

-- name: GetBusinessClaimState :one
SELECT
    EXISTS (SELECT 1 FROM memberships m WHERE m.business_id = @business_id AND m.role = 'owner') AS claimed,
    EXISTS (SELECT 1 FROM profiles p WHERE p.business_id = @business_id AND p.publish_status = 'published') AS published;

-- name: ListEtradeBusinesses :many
SELECT DISTINCT business_id
FROM business_source_records
WHERE source = 'etrade' AND business_id IS NOT NULL
ORDER BY business_id
LIMIT @limit_count OFFSET @offset_count;

-- name: IsTINClaimed :one
SELECT EXISTS (
    SELECT 1
    FROM memberships m
    JOIN businesses b ON b.id = m.business_id
    WHERE b.tin = @tin AND m.role = 'owner' AND b.deleted_at IS NULL
) AS claimed;

-- name: GetUsageDetails :one
SELECT details
FROM crawl_usage
WHERE day = @day::date AND source = 'etrade';

-- name: ReleaseFetchJob :exec
UPDATE etrade_tin_fetch_jobs
SET status = 'queued',
    started_at = NULL
WHERE tin = @tin AND status = 'running';

-- name: ReclaimStaleJobs :execrows
UPDATE etrade_tin_fetch_jobs
SET status = 'queued',
    started_at = NULL
WHERE status = 'running' AND started_at < @older_than;

-- name: SurveyAnchorStats :one
SELECT count(*)::int AS samples,
       count(*) FILTER (WHERE hit)::int AS hits
FROM etrade_survey_samples
WHERE block_start = @block_start;

-- name: UpsertLicenseSourceRecord :one
INSERT INTO business_source_records (
    source, kind, external_key, tin, business_id, source_url, payload, payload_hash,
    publish_status, first_seen_at, last_seen_at, applied_at
) VALUES (
    'etrade', 'license', @external_key, @tin, @business_id, @source_url,
    @payload::jsonb, @payload_hash, 'applied', now(), now(), now()
)
ON CONFLICT (source, kind, external_key) DO UPDATE SET
    tin = EXCLUDED.tin,
    business_id = EXCLUDED.business_id,
    source_url = EXCLUDED.source_url,
    payload = CASE
        WHEN EXCLUDED.payload ? 'detail' THEN EXCLUDED.payload
        ELSE business_source_records.payload || EXCLUDED.payload
    END,
    payload_hash = EXCLUDED.payload_hash,
    publish_status = 'applied',
    last_seen_at = now(),
    applied_at = now()
RETURNING id;

-- name: CountFetchJobsByStatus :many
SELECT status, count(*)::bigint AS count
FROM etrade_tin_fetch_jobs
GROUP BY status;

-- name: CountDueProbes :one
SELECT count(*)::bigint AS count
FROM etrade_tin_probes
WHERE next_attempt_at IS NOT NULL AND next_attempt_at <= now();

-- name: CountProbesCompletedSince :one
SELECT count(*)::bigint AS count
FROM etrade_tin_probes
WHERE fetched_at IS NOT NULL AND fetched_at >= @since;
