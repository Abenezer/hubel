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
WHERE id = @id AND status IN ('running', 'paused')
RETURNING id, source, status;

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
WHERE run_id = @run_id AND status = 'failed';
