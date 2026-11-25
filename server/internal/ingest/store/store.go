// Package store is the Postgres implementation of the shared ingestion store.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"hubel/server/internal/database"
	"hubel/server/internal/ingest"
)

// Postgres implements ingest.Store (and the driver's run/work store) on top of
// the shared Hubel database.
type Postgres struct {
	pool    *pgxpool.Pool
	queries *database.Queries
}

var _ ingest.Store = (*Postgres)(nil)

// New creates a shared ingestion store.
func New(pool *pgxpool.Pool) *Postgres {
	return &Postgres{
		pool:    pool,
		queries: database.New(pool),
	}
}

// ResolveSource returns an enabled registry row. A missing or disabled source
// is an error: a crawler must never silently run an unregistered source.
func (s *Postgres) ResolveSource(ctx context.Context, source string) (ingest.SourceInfo, error) {
	row, err := s.queries.ResolveSource(ctx, source)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ingest.SourceInfo{}, fmt.Errorf("resolve source %q: %w", source, ingest.ErrNotFound)
		}
		return ingest.SourceInfo{}, fmt.Errorf("resolve source %q: %w", source, err)
	}
	if !row.Enabled {
		return ingest.SourceInfo{}, fmt.Errorf("source %q is disabled", source)
	}

	return ingest.SourceInfo{
		Source:      row.Source,
		DisplayName: row.DisplayName,
		TrustRank:   int(row.TrustRank),
		Enabled:     row.Enabled,
	}, nil
}

// TryLock acquires a session-scoped advisory lock keyed by source. The lock
// lives on a dedicated pooled connection, so the release function must be
// called to unlock and return the connection to the pool.
func (s *Postgres) TryLock(ctx context.Context, source string) (release func(), ok bool, err error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("acquire lock connection for source %q: %w", source, err)
	}

	queries := database.New(conn)
	locked, err := queries.TryAdvisoryLock(ctx, source)
	if err != nil {
		conn.Release()
		return nil, false, fmt.Errorf("lock source %q: %w", source, err)
	}
	if !locked {
		conn.Release()
		return nil, false, nil
	}

	var once sync.Once
	release = func() {
		once.Do(func() {
			// The caller's context may already be cancelled; releasing the
			// lock and the connection must still happen.
			_, _ = queries.ReleaseAdvisoryLock(context.Background(), source)
			conn.Release()
		})
	}

	return release, true, nil
}

// Usage returns the request count already spent for the source on the UTC day.
func (s *Postgres) Usage(ctx context.Context, source string, day time.Time) (int64, error) {
	requests, err := s.queries.Usage(ctx, database.UsageParams{
		Day:    toDate(day),
		Source: source,
	})
	if err != nil {
		return 0, fmt.Errorf("usage for source %q: %w", source, err)
	}
	return requests, nil
}

// AddUsage adds the requests spent in the caller's transaction and merges the
// source-specific detail counters.
func (s *Postgres) AddUsage(ctx context.Context, tx pgx.Tx, source string, day time.Time, requests int, details map[string]int) error {
	if details == nil {
		details = map[string]int{}
	}
	payload, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("encode usage details for source %q: %w", source, err)
	}

	err = s.queries.WithTx(tx).AddUsage(ctx, database.AddUsageParams{
		Day:      toDate(day),
		Source:   source,
		Requests: int64(requests),
		Details:  payload,
	})
	if err != nil {
		return fmt.Errorf("add usage for source %q: %w", source, err)
	}
	return nil
}

// CreateRun starts a new run. Only one incomplete (running or paused) run per
// source is allowed.
func (s *Postgres) CreateRun(ctx context.Context, source string, cfg map[string]any) (ingest.Run, error) {
	if cfg == nil {
		cfg = map[string]any{}
	}
	payload, err := json.Marshal(cfg)
	if err != nil {
		return ingest.Run{}, fmt.Errorf("encode config for source %q: %w", source, err)
	}

	row, err := s.queries.CreateRun(ctx, database.CreateRunParams{
		Source: source,
		Config: payload,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ingest.Run{}, fmt.Errorf("create run for source %q: an incomplete run already exists", source)
		}
		return ingest.Run{}, fmt.Errorf("create run for source %q: %w", source, err)
	}

	return runFromRow(row.ID, row.Source, row.Status), nil
}

// IncompleteRun returns the newest running or paused run for the source, or nil
// when there is none.
func (s *Postgres) IncompleteRun(ctx context.Context, source string) (*ingest.Run, error) {
	row, err := s.queries.IncompleteRun(ctx, source)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("incomplete run for source %q: %w", source, err)
	}

	run := runFromRow(row.ID, row.Source, row.Status)
	return &run, nil
}

// GetRun returns one run row by id.
func (s *Postgres) GetRun(ctx context.Context, runID uuid.UUID) (ingest.Run, error) {
	row, err := s.queries.GetRun(ctx, toUUID(runID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ingest.Run{}, fmt.Errorf("run %s: %w", runID, ingest.ErrNotFound)
		}
		return ingest.Run{}, fmt.Errorf("run %s: %w", runID, err)
	}
	return runFromRow(row.ID, row.Source, row.Status), nil
}

// ResumeRun marks an incomplete run of the given source as running again. The
// source predicate keeps a foreign run's status and finished_at untouched.
func (s *Postgres) ResumeRun(ctx context.Context, source string, runID uuid.UUID) (ingest.Run, error) {
	row, err := s.queries.ResumeRun(ctx, database.ResumeRunParams{
		ID:     toUUID(runID),
		Source: source,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ingest.Run{}, fmt.Errorf("resume run %s: run is missing or not resumable", runID)
		}
		return ingest.Run{}, fmt.Errorf("resume run %s: %w", runID, err)
	}

	return runFromRow(row.ID, row.Source, row.Status), nil
}

// CancelRun abandons an incomplete run so a fresh one can start. It is a no-op
// for a run that is already terminal.
func (s *Postgres) CancelRun(ctx context.Context, runID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE crawl_runs
		SET status = 'cancelled',
		    finished_at = now()
		WHERE id = $1 AND status IN ('running', 'paused')
	`, toUUID(runID))
	if err != nil {
		return fmt.Errorf("cancel run %s: %w", runID, err)
	}
	return nil
}

type workItemJSON struct {
	Kind        string `json:"kind"`
	URL         string `json:"url"`
	ExternalKey string `json:"external_key"`
	Depth       int    `json:"depth"`
	Priority    int    `json:"priority"`
}

// SeedWork inserts source seeds idempotently by (run, kind, external key).
func (s *Postgres) SeedWork(ctx context.Context, runID uuid.UUID, items []ingest.WorkItem) error {
	if len(items) == 0 {
		return nil
	}

	batch := make([]workItemJSON, 0, len(items))
	for _, item := range items {
		batch = append(batch, workItemJSON{
			Kind:        item.Kind,
			URL:         item.URL,
			ExternalKey: item.Key,
			Depth:       item.Depth,
			Priority:    item.Priority,
		})
	}
	payload, err := json.Marshal(batch)
	if err != nil {
		return fmt.Errorf("encode seed work for run %s: %w", runID, err)
	}

	if err := s.queries.SeedWork(ctx, database.SeedWorkParams{
		RunID: toUUID(runID),
		Items: payload,
	}); err != nil {
		return fmt.Errorf("seed work for run %s: %w", runID, err)
	}
	return nil
}

// ReclaimStale requeues running items whose claim lease has expired.
func (s *Postgres) ReclaimStale(ctx context.Context, runID uuid.UUID, lease time.Duration) (int64, error) {
	reclaimed, err := s.queries.ReclaimStale(ctx, database.ReclaimStaleParams{
		RunID:        toUUID(runID),
		LeaseSeconds: lease.Seconds(),
	})
	if err != nil {
		return 0, fmt.Errorf("reclaim stale work for run %s: %w", runID, err)
	}
	return reclaimed, nil
}

// ClaimWork claims the next due queued item with FOR UPDATE SKIP LOCKED. It
// returns nil when no work is due.
func (s *Postgres) ClaimWork(ctx context.Context, runID uuid.UUID) (*ingest.Work, error) {
	row, err := s.queries.ClaimWork(ctx, toUUID(runID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("claim work for run %s: %w", runID, err)
	}

	return &ingest.Work{
		ID:       row.ID,
		RunID:    fromUUID(row.RunID),
		Kind:     row.Kind.String,
		URL:      row.Url,
		Key:      row.ExternalKey,
		Depth:    int(row.Depth),
		Priority: int(row.Priority),
		Attempts: int(row.Attempts),
		Status:   row.Status.String,
	}, nil
}

// Begin starts a transaction for the publish + work + usage commit.
func (s *Postgres) Begin(ctx context.Context) (pgx.Tx, error) {
	return s.pool.Begin(ctx)
}

// CompleteWork records a work outcome in the caller's transaction: the work
// row, the next work items, and the run counters all commit atomically.
func (s *Postgres) CompleteWork(ctx context.Context, tx pgx.Tx, runID uuid.UUID, workID int64, out ingest.WorkOutcome) error {
	queries := s.queries.WithTx(tx)

	var nextAttemptAt pgtype.Timestamptz
	if !out.NextAttemptAt.IsZero() {
		nextAttemptAt = pgtype.Timestamptz{Time: out.NextAttemptAt.UTC(), Valid: true}
	}

	kind, err := queries.CompleteWorkItem(ctx, database.CompleteWorkItemParams{
		Status:        pgtype.Text{String: out.Status, Valid: true},
		HttpStatus:    int32(out.HTTPStatus),
		ErrText:       out.ErrText,
		NextAttemptAt: nextAttemptAt,
		ID:            workID,
		RunID:         toUUID(runID),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("complete work %d: item not found in run %s", workID, runID)
		}
		return fmt.Errorf("complete work %d: %w", workID, err)
	}

	for _, item := range out.Next {
		err := queries.InsertWorkItem(ctx, database.InsertWorkItemParams{
			RunID:       toUUID(runID),
			Kind:        pgtype.Text{String: item.Kind, Valid: true},
			Url:         item.URL,
			ExternalKey: item.Key,
			Depth:       int32(item.Depth),
			Priority:    int32(item.Priority),
		})
		if err != nil {
			return fmt.Errorf("insert next work %q for run %s: %w", item.Key, runID, err)
		}
	}

	counters := counterDelta(kind.String, out)
	counters.ID = toUUID(runID)
	if err := queries.UpdateRunCounters(ctx, counters); err != nil {
		return fmt.Errorf("update counters for run %s: %w", runID, err)
	}
	return nil
}

// HasRunning reports whether the run still has an item in flight.
func (s *Postgres) HasRunning(ctx context.Context, runID uuid.UUID) (bool, error) {
	hasRunning, err := s.queries.HasRunning(ctx, toUUID(runID))
	if err != nil {
		return false, fmt.Errorf("check running work for run %s: %w", runID, err)
	}
	return hasRunning, nil
}

// HasPending reports whether the run still has queued or running work.
func (s *Postgres) HasPending(ctx context.Context, runID uuid.UUID) (bool, error) {
	var pending bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM crawl_work
			WHERE run_id = $1 AND status IN ('queued', 'running')
		)
	`, toUUID(runID)).Scan(&pending)
	if err != nil {
		return false, fmt.Errorf("check pending work for run %s: %w", runID, err)
	}
	return pending, nil
}

// NextQueuedAt returns the earliest queued next_attempt_at, or nil when no
// queued work remains.
func (s *Postgres) NextQueuedAt(ctx context.Context, runID uuid.UUID) (*time.Time, error) {
	var next pgtype.Timestamptz
	err := s.pool.QueryRow(ctx, `
		SELECT MIN(next_attempt_at)
		FROM crawl_work
		WHERE run_id = $1 AND status = 'queued'
	`, toUUID(runID)).Scan(&next)
	if err != nil {
		return nil, fmt.Errorf("next queued work for run %s: %w", runID, err)
	}
	if !next.Valid {
		return nil, nil
	}
	at := next.Time
	return &at, nil
}

// MarkRun moves the run to a status and stamps finished_at for terminal states.
func (s *Postgres) MarkRun(ctx context.Context, runID uuid.UUID, status string) error {
	err := s.queries.MarkRun(ctx, database.MarkRunParams{
		Status: pgtype.Text{String: status, Valid: true},
		ID:     toUUID(runID),
	})
	if err != nil {
		return fmt.Errorf("mark run %s %q: %w", runID, status, err)
	}
	return nil
}

// Heartbeat refreshes the run's liveness timestamp.
func (s *Postgres) Heartbeat(ctx context.Context, runID uuid.UUID) error {
	if err := s.queries.Heartbeat(ctx, toUUID(runID)); err != nil {
		return fmt.Errorf("heartbeat run %s: %w", runID, err)
	}
	return nil
}

// Counters returns the run's aggregate progress.
func (s *Postgres) Counters(ctx context.Context, runID uuid.UUID) (ingest.RunCounters, error) {
	row, err := s.queries.RunCounters(ctx, toUUID(runID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ingest.RunCounters{}, fmt.Errorf("counters for run %s: %w", runID, ingest.ErrNotFound)
		}
		return ingest.RunCounters{}, fmt.Errorf("counters for run %s: %w", runID, err)
	}

	return ingest.RunCounters{
		IndexDone:  row.IndexPagesDone,
		DetailDone: row.DetailPagesDone,
		New:        row.RecordsNew,
		Updated:    row.RecordsUpdated,
		Skipped:    row.RecordsSkipped,
		Invalid:    row.RecordsInvalid,
		Requests:   row.HttpRequests,
		Errors:     row.HttpErrors,
	}, nil
}

// ResetFailed requeues every failed item in the run with a fresh attempt count.
// The source predicate keeps a run id from another source from being reset.
func (s *Postgres) ResetFailed(ctx context.Context, source string, runID uuid.UUID) (int64, error) {
	reset, err := s.queries.ResetFailed(ctx, database.ResetFailedParams{
		RunID:  toUUID(runID),
		Source: source,
	})
	if err != nil {
		return 0, fmt.Errorf("reset failed work for run %s: %w", runID, err)
	}
	return reset, nil
}

// counterDelta maps one work outcome to the run-counter increments.
func counterDelta(kind string, out ingest.WorkOutcome) database.UpdateRunCountersParams {
	delta := database.UpdateRunCountersParams{
		HttpRequests: int64(out.Requests),
	}

	if out.ErrText != "" || out.HTTPStatus >= 400 {
		delta.HttpErrors = 1
	}

	switch out.Status {
	case "done", "failed", "skipped":
		switch kind {
		case "index":
			delta.IndexDone = 1
		case "detail":
			delta.DetailDone = 1
		}
	}

	switch {
	case out.Invalid:
		delta.RecordsInvalid = 1
	case out.Published != nil:
		switch {
		case out.Published.Created:
			delta.RecordsNew = 1
		case out.Published.Status == "invalid":
			delta.RecordsInvalid = 1
		case out.Published.Status == "updated",
			out.Published.Status == "applied",
			out.Published.Status == "linked":
			delta.RecordsUpdated = 1
		default:
			delta.RecordsSkipped = 1
		}
	}

	return delta
}

func runFromRow(id pgtype.UUID, source string, status pgtype.Text) ingest.Run {
	return ingest.Run{
		ID:     fromUUID(id),
		Source: source,
		Status: status.String,
	}
}

func toUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}

func fromUUID(id pgtype.UUID) uuid.UUID {
	if !id.Valid {
		return uuid.Nil
	}
	return uuid.UUID(id.Bytes)
}

func toDate(day time.Time) pgtype.Date {
	year, month, date := day.UTC().Date()
	return pgtype.Date{
		Time:  time.Date(year, month, date, 0, 0, 0, 0, time.UTC),
		Valid: true,
	}
}
