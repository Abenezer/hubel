package store

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"hubel/server/internal/database"
	"hubel/server/internal/ingest"
)

var (
	testPool      *pgxpool.Pool
	testContainer *postgres.PostgresContainer
)

func TestMain(m *testing.M) {
	flag.Parse()

	if testing.Short() {
		os.Exit(m.Run())
	}

	ctx := context.Background()
	container, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("hubel_ingest_test"),
		postgres.WithUsername("test"),
		postgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(200*time.Second),
		),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "start postgres container: %v\n", err)
		os.Exit(1)
	}
	testContainer = container

	connStr, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintf(os.Stderr, "postgres connection string: %v\n", err)
		_ = container.Terminate(ctx)
		os.Exit(1)
	}

	pool, err := database.NewDatabase(connStr, database.Config{
		MaxOpenConns:    10,
		MaxIdleConns:    2,
		ConnMaxLifetime: 5 * time.Minute,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "connect postgres: %v\n", err)
		_ = container.Terminate(ctx)
		os.Exit(1)
	}
	testPool = pool

	if err := database.RunMigrations(pool); err != nil {
		fmt.Fprintf(os.Stderr, "run migrations: %v\n", err)
		pool.Close()
		_ = container.Terminate(ctx)
		os.Exit(1)
	}

	code := m.Run()

	pool.Close()
	if err := container.Terminate(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "terminate postgres container: %v\n", err)
	}
	os.Exit(code)
}

func setupStore(t *testing.T) *Postgres {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	require.NotNil(t, testPool, "postgres test container was not started")

	ctx := context.Background()
	_, err := testPool.Exec(ctx, `TRUNCATE crawl_work, crawl_runs, crawl_usage RESTART IDENTITY`)
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `DELETE FROM source_registry WHERE source LIKE 'test-%'`)
	require.NoError(t, err)

	return New(testPool)
}

func mustCreateRun(t *testing.T, st *Postgres, source string) ingest.Run {
	t.Helper()
	run, err := st.CreateRun(context.Background(), source, map[string]any{
		"min_interval":         "1s",
		"max_depth":            6,
		"daily_request_budget": 100000,
	})
	require.NoError(t, err)
	return run
}

func mustSeed(t *testing.T, st *Postgres, runID uuid.UUID, items ...ingest.WorkItem) {
	t.Helper()
	require.NoError(t, st.SeedWork(context.Background(), runID, items))
}

func countRows(t *testing.T, query string, args ...any) int64 {
	t.Helper()
	var count int64
	require.NoError(t, testPool.QueryRow(context.Background(), query, args...).Scan(&count))
	return count
}

func TestResolveSourceRejectsMissingOrDisabled(t *testing.T) {
	st := setupStore(t)
	ctx := context.Background()

	info, err := st.ResolveSource(ctx, "addisbiz")
	require.NoError(t, err)
	assert.Equal(t, ingest.SourceInfo{
		Source:      "addisbiz",
		DisplayName: "AddisBiz",
		TrustRank:   40,
		Enabled:     true,
	}, info)

	_, err = st.ResolveSource(ctx, "no-such-source")
	require.Error(t, err)

	_, err = testPool.Exec(ctx, `
		INSERT INTO source_registry (source, display_name, kind, trust_rank, enabled)
		VALUES ('test-disabled', 'Test Disabled', 'page', 99, false)
	`)
	require.NoError(t, err)

	_, err = st.ResolveSource(ctx, "test-disabled")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "disabled")
}

func TestTryLockIsPerSource(t *testing.T) {
	st := setupStore(t)
	ctx := context.Background()

	releaseAddisBiz, ok, err := st.TryLock(ctx, "addisbiz")
	require.NoError(t, err)
	require.True(t, ok, "first addisbiz lock should succeed")

	_, ok, err = st.TryLock(ctx, "addisbiz")
	require.NoError(t, err)
	assert.False(t, ok, "second addisbiz lock should fail while the first is held")

	releaseEtrade, ok, err := st.TryLock(ctx, "etrade")
	require.NoError(t, err)
	assert.True(t, ok, "etrade lock is independent of the addisbiz lock")

	releaseEtrade()
	releaseAddisBiz()
	releaseAddisBiz() // release must be idempotent

	releaseAgain, ok, err := st.TryLock(ctx, "addisbiz")
	require.NoError(t, err)
	require.True(t, ok, "addisbiz lock should be available after release")
	releaseAgain()
}

func TestSeedWorkDedupes(t *testing.T) {
	st := setupStore(t)
	ctx := context.Background()
	run := mustCreateRun(t, st, "addisbiz")

	item := ingest.WorkItem{
		Kind:     "index",
		URL:      "https://addisbiz.com/business-directory/",
		Key:      "root",
		Depth:    0,
		Priority: 10,
	}
	mustSeed(t, st, run.ID, item)
	mustSeed(t, st, run.ID, item)

	count := countRows(t, `SELECT count(*) FROM crawl_work WHERE run_id = $1`, run.ID)
	assert.Equal(t, int64(1), count, "same (kind,key) inserted twice should produce one row")

	var source, status string
	var nextAttempt time.Time
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT source, status, next_attempt_at FROM crawl_work WHERE run_id = $1`, run.ID,
	).Scan(&source, &status, &nextAttempt))
	assert.Equal(t, "addisbiz", source)
	assert.Equal(t, "queued", status)
	assert.False(t, nextAttempt.IsZero(), "next_attempt_at must never be null")
}

func TestClaimWorkOrdersByPriorityThenID(t *testing.T) {
	st := setupStore(t)
	ctx := context.Background()
	run := mustCreateRun(t, st, "addisbiz")

	mustSeed(t, st, run.ID,
		ingest.WorkItem{Kind: "detail", URL: "https://example.test/100", Key: "k100", Depth: 2, Priority: 100},
		ingest.WorkItem{Kind: "detail", URL: "https://example.test/10a", Key: "k10a", Depth: 2, Priority: 10},
		ingest.WorkItem{Kind: "detail", URL: "https://example.test/10b", Key: "k10b", Depth: 2, Priority: 10},
	)

	var keys []string
	for i := 0; i < 3; i++ {
		work, err := st.ClaimWork(ctx, run.ID)
		require.NoError(t, err)
		require.NotNil(t, work)
		assert.Equal(t, "running", work.Status)
		assert.Equal(t, 1, work.Attempts, "claim must increment attempts")
		assert.Equal(t, run.ID, work.RunID)
		keys = append(keys, work.Key)
	}
	assert.Equal(t, []string{"k10a", "k10b", "k100"}, keys, "lower priority first, then lower id")

	work, err := st.ClaimWork(ctx, run.ID)
	require.NoError(t, err)
	assert.Nil(t, work, "no queued work remains")
}

func TestClaimWorkSkipsLockedRows(t *testing.T) {
	st := setupStore(t)
	ctx := context.Background()
	run := mustCreateRun(t, st, "addisbiz")

	mustSeed(t, st, run.ID,
		ingest.WorkItem{Kind: "index", URL: "https://example.test/first", Key: "first", Depth: 1, Priority: 10},
		ingest.WorkItem{Kind: "index", URL: "https://example.test/second", Key: "second", Depth: 1, Priority: 20},
	)

	// Hold a row lock without changing its status; ClaimWork must skip it.
	tx, err := testPool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()

	var lockedID int64
	require.NoError(t, tx.QueryRow(ctx, `
		SELECT id FROM crawl_work
		WHERE run_id = $1 AND status = 'queued'
		ORDER BY priority, id
		LIMIT 1
		FOR UPDATE
	`, run.ID).Scan(&lockedID))

	work, err := st.ClaimWork(ctx, run.ID)
	require.NoError(t, err)
	require.NotNil(t, work)
	assert.Equal(t, "second", work.Key, "locked row must be skipped")
	assert.NotEqual(t, lockedID, work.ID)

	require.NoError(t, tx.Rollback(ctx))

	work, err = st.ClaimWork(ctx, run.ID)
	require.NoError(t, err)
	require.NotNil(t, work)
	assert.Equal(t, "first", work.Key, "unlocked row is claimable after the lock is released")

	// Two concurrent claims must never return the same row.
	concurrentRun := mustCreateRun(t, st, "etrade")
	mustSeed(t, st, concurrentRun.ID,
		ingest.WorkItem{Kind: "detail", URL: "https://example.test/a", Key: "a", Depth: 1, Priority: 10},
		ingest.WorkItem{Kind: "detail", URL: "https://example.test/b", Key: "b", Depth: 1, Priority: 20},
	)

	type claimResult struct {
		work *ingest.Work
		err  error
	}
	results := make(chan claimResult, 2)
	for i := 0; i < 2; i++ {
		go func() {
			w, err := st.ClaimWork(ctx, concurrentRun.ID)
			results <- claimResult{work: w, err: err}
		}()
	}
	first, second := <-results, <-results
	require.NoError(t, first.err)
	require.NoError(t, second.err)
	require.NotNil(t, first.work)
	require.NotNil(t, second.work)
	assert.NotEqual(t, first.work.ID, second.work.ID, "concurrent claims must get different rows")
}

func TestReclaimStaleRunning(t *testing.T) {
	st := setupStore(t)
	ctx := context.Background()
	run := mustCreateRun(t, st, "addisbiz")

	mustSeed(t, st, run.ID,
		ingest.WorkItem{Kind: "detail", URL: "https://example.test/old", Key: "old", Depth: 2, Priority: 10},
		ingest.WorkItem{Kind: "detail", URL: "https://example.test/fresh", Key: "fresh", Depth: 2, Priority: 20},
	)

	oldWork, err := st.ClaimWork(ctx, run.ID)
	require.NoError(t, err)
	require.NotNil(t, oldWork)
	freshWork, err := st.ClaimWork(ctx, run.ID)
	require.NoError(t, err)
	require.NotNil(t, freshWork)

	_, err = testPool.Exec(ctx,
		`UPDATE crawl_work SET started_at = now() - interval '30 minutes' WHERE id = $1`, oldWork.ID)
	require.NoError(t, err)

	reclaimed, err := st.ReclaimStale(ctx, run.ID, 15*time.Minute)
	require.NoError(t, err)
	assert.Equal(t, int64(1), reclaimed, "only the row older than the lease is reclaimed")

	var status string
	var nextAttempt time.Time
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT status, next_attempt_at FROM crawl_work WHERE id = $1`, oldWork.ID,
	).Scan(&status, &nextAttempt))
	assert.Equal(t, "queued", status)
	assert.WithinDuration(t, time.Now().UTC(), nextAttempt, time.Minute)

	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT status FROM crawl_work WHERE id = $1`, freshWork.ID,
	).Scan(&status))
	assert.Equal(t, "running", status, "fresh running row must not be reclaimed")
}

func TestCompleteWorkInsertsNextAndCounter(t *testing.T) {
	st := setupStore(t)
	ctx := context.Background()
	run := mustCreateRun(t, st, "addisbiz")

	mustSeed(t, st, run.ID, ingest.WorkItem{
		Kind:     "detail",
		URL:      "https://example.test/1-a-business",
		Key:      "1",
		Depth:    3,
		Priority: 10,
	})

	work, err := st.ClaimWork(ctx, run.ID)
	require.NoError(t, err)
	require.NotNil(t, work)

	tx, err := st.Begin(ctx)
	require.NoError(t, err)
	err = st.CompleteWork(ctx, tx, run.ID, work.ID, ingest.WorkOutcome{
		Status:     "done",
		HTTPStatus: 200,
		Requests:   2,
		Published: &ingest.PublishResult{
			BusinessID: uuid.New(),
			Created:    true,
			Status:     "applied",
		},
		Next: []ingest.WorkItem{{
			Kind:     "detail",
			URL:      "https://example.test/2-another-business",
			Key:      "2",
			Depth:    3,
			Priority: 10,
		}},
	})
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))

	var status string
	var httpStatus *int
	var finishedAt *time.Time
	require.NoError(t, testPool.QueryRow(ctx, `
		SELECT status, last_http_status, finished_at
		FROM crawl_work WHERE id = $1
	`, work.ID).Scan(&status, &httpStatus, &finishedAt))
	assert.Equal(t, "done", status)
	require.NotNil(t, httpStatus)
	assert.Equal(t, 200, *httpStatus)
	require.NotNil(t, finishedAt)

	var nextStatus, nextSource string
	require.NoError(t, testPool.QueryRow(ctx, `
		SELECT status, source FROM crawl_work
		WHERE run_id = $1 AND kind = 'detail' AND external_key = '2'
	`, run.ID).Scan(&nextStatus, &nextSource))
	assert.Equal(t, "queued", nextStatus)
	assert.Equal(t, "addisbiz", nextSource)

	counters, err := st.Counters(ctx, run.ID)
	require.NoError(t, err)
	assert.Equal(t, ingest.RunCounters{
		DetailDone: 1,
		New:        1,
		Requests:   2,
	}, counters)

	// Completing the next item again with the same Next key must not duplicate it.
	nextWork, err := st.ClaimWork(ctx, run.ID)
	require.NoError(t, err)
	require.NotNil(t, nextWork)
	assert.Equal(t, "2", nextWork.Key)

	tx, err = st.Begin(ctx)
	require.NoError(t, err)
	err = st.CompleteWork(ctx, tx, run.ID, nextWork.ID, ingest.WorkOutcome{
		Status:     "done",
		HTTPStatus: 200,
		Requests:   1,
		Next: []ingest.WorkItem{{
			Kind:     "detail",
			URL:      "https://example.test/2-another-business",
			Key:      "2",
			Depth:    3,
			Priority: 10,
		}},
	})
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))

	assert.Equal(t, int64(1), countRows(t, `
		SELECT count(*) FROM crawl_work
		WHERE run_id = $1 AND kind = 'detail' AND external_key = '2'
	`, run.ID), "Next insertion must be idempotent")

	counters, err = st.Counters(ctx, run.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(2), counters.DetailDone)
	assert.Equal(t, int64(3), counters.Requests)
}

func TestUsageIsPerDayPerSource(t *testing.T) {
	st := setupStore(t)
	ctx := context.Background()

	day1 := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	day1Later := time.Date(2026, 11, 25, 23, 59, 0, 0, time.UTC)
	day2 := time.Date(2026, 11, 26, 0, 1, 0, 0, time.UTC)

	addUsage := func(source string, day time.Time, requests int, details map[string]int) {
		tx, err := st.Begin(ctx)
		require.NoError(t, err)
		require.NoError(t, st.AddUsage(ctx, tx, source, day, requests, details))
		require.NoError(t, tx.Commit(ctx))
	}

	usage, err := st.Usage(ctx, "addisbiz", day1)
	require.NoError(t, err)
	assert.Equal(t, int64(0), usage, "missing usage row is zero, not an error")

	addUsage("addisbiz", day1, 5, map[string]int{"pages": 5})
	addUsage("addisbiz", day1Later, 3, map[string]int{"pages": 2, "details": 1})

	usage, err = st.Usage(ctx, "addisbiz", day1)
	require.NoError(t, err)
	assert.Equal(t, int64(8), usage, "same UTC day accumulates")

	usage, err = st.Usage(ctx, "addisbiz", day2)
	require.NoError(t, err)
	assert.Equal(t, int64(0), usage, "next UTC day starts at zero")

	addUsage("etrade", day1, 2, nil)

	usage, err = st.Usage(ctx, "etrade", day1)
	require.NoError(t, err)
	assert.Equal(t, int64(2), usage, "sources have independent budgets")

	usage, err = st.Usage(ctx, "addisbiz", day1)
	require.NoError(t, err)
	assert.Equal(t, int64(8), usage, "etrade usage must not affect addisbiz")

	var rawDetails []byte
	require.NoError(t, testPool.QueryRow(ctx, `
		SELECT details FROM crawl_usage WHERE day = $1 AND source = 'addisbiz'
	`, day1).Scan(&rawDetails))
	var details map[string]int64
	require.NoError(t, json.Unmarshal(rawDetails, &details))
	assert.Equal(t, map[string]int64{"pages": 7, "details": 1}, details, "details JSONB is merged")
}

func TestMarkIndexedClampsToAppliedAt(t *testing.T) {
	st := setupStore(t)
	ctx := context.Background()

	var businessID uuid.UUID
	require.NoError(t, testPool.QueryRow(ctx, `
		INSERT INTO businesses (registered_name, business_type, operational_status, address)
		VALUES ('INDEX CLAMP', 'other', 'unknown', 'Addis Ababa')
		RETURNING id`).Scan(&businessID))

	future := time.Now().UTC().Add(2 * time.Hour)
	_, err := testPool.Exec(ctx, `
		INSERT INTO business_source_records (
			source, kind, external_key, business_id, source_url, payload, payload_hash,
			publish_status, first_seen_at, last_seen_at, applied_at
		) VALUES ('addisbiz', 'listing', 'clamp-1', $1, 'https://example.test/clamp-1',
			'{}'::jsonb, 'seed', 'updated', now(), now(), $2)
	`, businessID, future)
	require.NoError(t, err)

	require.NoError(t, st.MarkIndexed(ctx, "addisbiz", []uuid.UUID{businessID}))

	var indexedAt time.Time
	require.NoError(t, testPool.QueryRow(ctx, `
		SELECT indexed_at FROM business_source_records
		WHERE source = 'addisbiz' AND external_key = 'clamp-1'`).Scan(&indexedAt))
	assert.False(t, indexedAt.Before(future.Add(-time.Second)),
		"indexed_at must not be stamped before a skewed applied_at, or the row scans as stale forever")
}

func TestCreateRunEnforcesSingleIncompleteRun(t *testing.T) {
	st := setupStore(t)
	ctx := context.Background()

	run := mustCreateRun(t, st, "addisbiz")

	incomplete, err := st.IncompleteRun(ctx, "addisbiz")
	require.NoError(t, err)
	require.NotNil(t, incomplete)
	assert.Equal(t, run.ID, incomplete.ID)
	assert.Equal(t, "running", incomplete.Status)

	_, err = st.CreateRun(ctx, "addisbiz", nil)
	require.Error(t, err, "a second incomplete run must be rejected")

	require.NoError(t, st.MarkRun(ctx, run.ID, "completed"))
	incomplete, err = st.IncompleteRun(ctx, "addisbiz")
	require.NoError(t, err)
	assert.Nil(t, incomplete)

	next := mustCreateRun(t, st, "addisbiz")
	require.NoError(t, st.MarkRun(ctx, next.ID, "paused"))

	_, err = st.ResumeRun(ctx, "etrade", next.ID)
	require.Error(t, err, "the source predicate must reject a foreign resume")
	var stillPaused string
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT status FROM crawl_runs WHERE id = $1`, next.ID).Scan(&stillPaused))
	assert.Equal(t, "paused", stillPaused, "a refused resume must not mutate the run")

	resumed, err := st.ResumeRun(ctx, "addisbiz", next.ID)
	require.NoError(t, err)
	assert.Equal(t, "running", resumed.Status)
	assert.NoError(t, st.Heartbeat(ctx, next.ID))

	require.NoError(t, st.MarkRun(ctx, next.ID, "failed"))
	_, err = st.ResumeRun(ctx, "addisbiz", next.ID)
	require.Error(t, err, "terminal runs cannot be resumed")

	_, err = st.ResetFailed(ctx, "addisbiz", next.ID)
	require.NoError(t, err)
}
