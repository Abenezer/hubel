package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"hubel/server/internal/ingest"
)

// RunStatus is the operational view of one crawl run: the run row, its
// counters, the work-item breakdown, liveness, throughput, and the most common
// error strings.
type RunStatus struct {
	Run                 ingest.Run         `json:"run"`
	Counters            ingest.RunCounters `json:"counters"`
	Queued              int64              `json:"queued"`
	Running             int64              `json:"running"`
	Failed              int64              `json:"failed"`
	Skipped             int64              `json:"skipped"`
	StartedAt           time.Time          `json:"started_at"`
	LastHeartbeatAt     time.Time          `json:"last_heartbeat_at"`
	ThroughputPerSecond float64            `json:"throughput_per_second"`
	ETA                 *time.Time         `json:"eta,omitempty"`
	Errors              map[string]int64   `json:"errors"`
}

// LatestRun returns the newest run for a source, or nil when the source has
// never run.
func (s *Postgres) LatestRun(ctx context.Context, source string) (*ingest.Run, error) {
	var (
		id     pgtype.UUID
		name   string
		status pgtype.Text
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id, source, status
		FROM crawl_runs
		WHERE source = $1
		ORDER BY started_at DESC NULLS LAST, id DESC
		LIMIT 1
	`, source).Scan(&id, &name, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("latest run for source %q: %w", source, err)
	}

	run := runFromRow(id, name, status)
	return &run, nil
}

// RunStatus reads one run and derives progress. Throughput is completed index
// and detail items divided by elapsed time; ETA divides the queued plus running
// remainder by that throughput.
func (s *Postgres) RunStatus(ctx context.Context, runID uuid.UUID) (RunStatus, error) {
	var (
		id                               pgtype.UUID
		source                           string
		status                           pgtype.Text
		startedAt, lastHeartbeat         pgtype.Timestamptz
		queued, running, failed, skipped int64
	)
	err := s.pool.QueryRow(ctx, `
		SELECT r.id,
		       r.source,
		       r.status,
		       r.started_at,
		       r.last_heartbeat_at,
		       counts.queued,
		       counts.running,
		       counts.failed,
		       counts.skipped
		FROM crawl_runs r
		LEFT JOIN LATERAL (
			SELECT count(*) FILTER (WHERE status = 'queued')::bigint AS queued,
			       count(*) FILTER (WHERE status = 'running')::bigint AS running,
			       count(*) FILTER (WHERE status = 'failed')::bigint AS failed,
			       count(*) FILTER (WHERE status = 'skipped')::bigint AS skipped
			FROM crawl_work
			WHERE run_id = r.id
		) counts ON true
		WHERE r.id = $1
	`, toUUID(runID)).Scan(
		&id,
		&source,
		&status,
		&startedAt,
		&lastHeartbeat,
		&queued,
		&running,
		&failed,
		&skipped,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return RunStatus{}, fmt.Errorf("run %s: %w", runID, ingest.ErrNotFound)
	}
	if err != nil {
		return RunStatus{}, fmt.Errorf("run status %s: %w", runID, err)
	}

	counters, err := s.Counters(ctx, runID)
	if err != nil {
		return RunStatus{}, err
	}
	topErrors, err := s.topRunErrors(ctx, runID)
	if err != nil {
		return RunStatus{}, err
	}

	out := RunStatus{
		Run:      runFromRow(id, source, status),
		Counters: counters,
		Queued:   queued,
		Running:  running,
		Failed:   failed,
		Skipped:  skipped,
		Errors:   topErrors,
	}
	if startedAt.Valid {
		out.StartedAt = startedAt.Time
	}
	if lastHeartbeat.Valid {
		out.LastHeartbeatAt = lastHeartbeat.Time
	}

	now := time.Now().UTC()
	if !out.StartedAt.IsZero() {
		elapsed := now.Sub(out.StartedAt).Seconds()
		if elapsed > 0 {
			completed := counters.IndexDone + counters.DetailDone
			out.ThroughputPerSecond = float64(completed) / elapsed
			remaining := queued + running
			if out.ThroughputPerSecond > 0 && remaining > 0 {
				eta := now.Add(time.Duration(float64(remaining) / out.ThroughputPerSecond * float64(time.Second)))
				out.ETA = &eta
			}
		}
	}
	if out.Errors == nil {
		out.Errors = map[string]int64{}
	}
	return out, nil
}

func (s *Postgres) topRunErrors(ctx context.Context, runID uuid.UUID) (map[string]int64, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT last_error, count(*)::bigint AS occurrences
		FROM crawl_work
		WHERE run_id = $1 AND last_error IS NOT NULL AND last_error <> ''
		GROUP BY last_error
		ORDER BY occurrences DESC, last_error
		LIMIT 10
	`, toUUID(runID))
	if err != nil {
		return nil, fmt.Errorf("run errors %s: %w", runID, err)
	}
	defer rows.Close()

	out := make(map[string]int64)
	for rows.Next() {
		var (
			message     string
			occurrences int64
		)
		if err := rows.Scan(&message, &occurrences); err != nil {
			return nil, fmt.Errorf("scan run errors %s: %w", runID, err)
		}
		out[message] = occurrences
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("run errors %s: %w", runID, err)
	}
	return out, nil
}

// StaleSourceRecords returns source records whose search document is missing
// or older than their last applied payload. Soft-deleted businesses are
// excluded so reindex never resurrects a deleted row.
func (s *Postgres) StaleSourceRecords(ctx context.Context, source string, limit int) ([]uuid.UUID, error) {
	if limit <= 0 {
		limit = 500
	}

	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT sr.business_id
		FROM business_source_records sr
		JOIN businesses b ON b.id = sr.business_id
		WHERE sr.source = $1
		  AND sr.business_id IS NOT NULL
		  AND (sr.indexed_at IS NULL OR sr.indexed_at < sr.applied_at)
		  AND b.deleted_at IS NULL
		ORDER BY sr.business_id
		LIMIT $2
	`, source, limit)
	if err != nil {
		return nil, fmt.Errorf("stale source records for %q: %w", source, err)
	}
	defer rows.Close()

	ids := make([]uuid.UUID, 0, limit)
	for rows.Next() {
		var id pgtype.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan stale source record for %q: %w", source, err)
		}
		ids = append(ids, fromUUID(id))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("stale source records for %q: %w", source, err)
	}
	return ids, nil
}

// MarkIndexed stamps the source records for the given businesses so a later
// reindex scan skips them. It marks every record of the source that points at
// the business, not only the row that caused the read.
func (s *Postgres) MarkIndexed(ctx context.Context, source string, businessIDs []uuid.UUID) error {
	if len(businessIDs) == 0 {
		return nil
	}

	ids := make([]pgtype.UUID, 0, len(businessIDs))
	for _, id := range businessIDs {
		ids = append(ids, toUUID(id))
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE business_source_records
		SET indexed_at = GREATEST(now(), COALESCE(applied_at, now()))
		WHERE source = $1 AND business_id = ANY($2::uuid[])
	`, source, ids)
	if err != nil {
		return fmt.Errorf("mark source records indexed for %q: %w", source, err)
	}
	return nil
}

// ListRuns returns one page of runs for a source, newest first, plus the total
// number of runs. Page starts at 1; perPage is clamped to 1..100.
func (s *Postgres) ListRuns(ctx context.Context, source string, page, perPage int) ([]ingest.Run, int64, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 50
	}
	if perPage > 100 {
		perPage = 100
	}

	var total int64
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*)::bigint FROM crawl_runs WHERE source = $1`, source).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count runs for source %q: %w", source, err)
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id, source, status
		FROM crawl_runs
		WHERE source = $1
		ORDER BY started_at DESC NULLS LAST, id DESC
		LIMIT $2 OFFSET $3
	`, source, perPage, (page-1)*perPage)
	if err != nil {
		return nil, 0, fmt.Errorf("list runs for source %q: %w", source, err)
	}
	defer rows.Close()

	out := make([]ingest.Run, 0, perPage)
	for rows.Next() {
		var (
			id     pgtype.UUID
			name   string
			status pgtype.Text
		)
		if err := rows.Scan(&id, &name, &status); err != nil {
			return nil, 0, fmt.Errorf("scan run for source %q: %w", source, err)
		}
		out = append(out, runFromRow(id, name, status))
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("list runs for source %q: %w", source, err)
	}
	return out, total, nil
}
