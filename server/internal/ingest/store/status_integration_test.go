package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func TestLatestRunAndRunStatus(t *testing.T) {
	st := setupStore(t)
	ctx := context.Background()

	latest, err := st.LatestRun(ctx, "addisbiz")
	require.NoError(t, err)
	assert.Nil(t, latest, "a source with no runs has no latest run")

	run := mustCreateRun(t, st, "addisbiz")

	_, err = testPool.Exec(ctx, `
		INSERT INTO crawl_work (
			run_id, source, kind, url, external_key, depth, priority, status, attempts, last_error
		) VALUES
			($1, 'addisbiz', 'detail', 'https://example.test/1', '1', 1, 10, 'queued', 0, NULL),
			($1, 'addisbiz', 'detail', 'https://example.test/2', '2', 1, 10, 'running', 1, NULL),
			($1, 'addisbiz', 'detail', 'https://example.test/3', '3', 1, 10, 'failed', 3, 'http 500'),
			($1, 'addisbiz', 'detail', 'https://example.test/4', '4', 1, 10, 'failed', 3, 'http 500'),
			($1, 'addisbiz', 'detail', 'https://example.test/5', '5', 1, 10, 'skipped', 1, NULL)
	`, run.ID)
	require.NoError(t, err)

	_, err = testPool.Exec(ctx, `
		UPDATE crawl_runs
		SET index_pages_done = 2,
		    detail_pages_done = 3,
		    records_new = 4,
		    records_updated = 1,
		    http_requests = 10,
		    http_errors = 2,
		    started_at = now() - interval '10 seconds',
		    last_heartbeat_at = now()
		WHERE id = $1
	`, run.ID)
	require.NoError(t, err)

	latest, err = st.LatestRun(ctx, "addisbiz")
	require.NoError(t, err)
	require.NotNil(t, latest)
	assert.Equal(t, run.ID, latest.ID)
	assert.Equal(t, "running", latest.Status)

	status, err := st.RunStatus(ctx, run.ID)
	require.NoError(t, err)
	assert.Equal(t, run.ID, status.Run.ID)
	assert.Equal(t, "addisbiz", status.Run.Source)
	assert.Equal(t, "running", status.Run.Status)
	assert.Equal(t, ingest.RunCounters{
		IndexDone:  2,
		DetailDone: 3,
		New:        4,
		Updated:    1,
		Requests:   10,
		Errors:     2,
	}, status.Counters)
	assert.Equal(t, int64(1), status.Queued)
	assert.Equal(t, int64(1), status.Running)
	assert.Equal(t, int64(2), status.Failed)
	assert.Equal(t, int64(1), status.Skipped)
	assert.Equal(t, map[string]int64{"http 500": 2}, status.Errors)
	assert.False(t, status.StartedAt.IsZero())
	assert.False(t, status.LastHeartbeatAt.IsZero())
	assert.Greater(t, status.ThroughputPerSecond, 0.0)
	assert.NotNil(t, status.ETA)

	reset, err := st.ResetFailed(ctx, "addisbiz", run.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(2), reset, "only failed work is requeued")

	status, err = st.RunStatus(ctx, run.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(3), status.Queued)
	assert.Equal(t, int64(0), status.Failed)
	assert.Empty(t, status.Errors)
}

func TestStaleSourceRecordsAndMarkIndexed(t *testing.T) {
	st := setupStore(t)
	ctx := context.Background()

	const source = "test-reindex"
	_, err := testPool.Exec(ctx, `
		INSERT INTO source_registry (source, display_name, kind, trust_rank, enabled)
		VALUES ($1, 'Test Reindex', 'page', 99, true)
		ON CONFLICT (source) DO NOTHING
	`, source)
	require.NoError(t, err)

	ids := make([]uuid.UUID, 3)
	for i := range ids {
		require.NoError(t, testPool.QueryRow(ctx, `
			INSERT INTO businesses (registered_name, business_type, operational_status, address)
			VALUES ($1, 'other', 'unknown', '')
			RETURNING id
		`, fmt.Sprintf("REINDEX TEST %d %s", i, uuid.NewString())).Scan(&ids[i]))
	}
	t.Cleanup(func() {
		_, _ = testPool.Exec(context.Background(),
			`DELETE FROM business_source_records WHERE source = $1`, source)
		_, _ = testPool.Exec(context.Background(),
			`DELETE FROM source_registry WHERE source = $1`, source)
		_, _ = testPool.Exec(context.Background(),
			`DELETE FROM businesses WHERE id IN ($1, $2, $3)`, ids[0], ids[1], ids[2])
	})

	insert := func(id uuid.UUID, key string, appliedAt time.Time, indexedAt *time.Time) {
		t.Helper()
		_, err := testPool.Exec(ctx, `
			INSERT INTO business_source_records (
				source, kind, external_key, business_id, source_url, payload, payload_hash,
				publish_status, applied_at, indexed_at
			) VALUES ($1, 'listing', $2, $3, 'https://example.test/' || $2, '{}'::jsonb,
			          'hash', 'applied', $4, $5)
		`, source, key, id, appliedAt, indexedAt)
		require.NoError(t, err)
	}

	applied := time.Now().UTC().Add(-time.Hour)
	older := applied.Add(-time.Minute)
	newer := applied.Add(time.Minute)
	insert(ids[0], "never-indexed", applied, nil)
	insert(ids[1], "indexed-before-apply", applied, &older)
	insert(ids[2], "indexed-after-apply", applied, &newer)

	stale, err := st.StaleSourceRecords(ctx, source, 10)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uuid.UUID{ids[0], ids[1]}, stale)

	// A soft-deleted business is never reindexed.
	_, err = testPool.Exec(ctx, `UPDATE businesses SET deleted_at = now() WHERE id = $1`, ids[0])
	require.NoError(t, err)

	stale, err = st.StaleSourceRecords(ctx, source, 10)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{ids[1]}, stale)

	require.NoError(t, st.MarkIndexed(ctx, source, []uuid.UUID{ids[1]}))
	stale, err = st.StaleSourceRecords(ctx, source, 10)
	require.NoError(t, err)
	assert.Empty(t, stale, "marking a record indexed removes it from the next scan")
}

func TestListRunsOrdersNewestFirstAndPaginates(t *testing.T) {
	st := setupStore(t)
	ctx := context.Background()

	first := mustCreateRun(t, st, "addisbiz")
	_, err := testPool.Exec(ctx, `UPDATE crawl_runs SET status = 'completed', finished_at = now() WHERE id = $1`, first.ID)
	require.NoError(t, err)
	second := mustCreateRun(t, st, "addisbiz")
	_, err = testPool.Exec(ctx, `UPDATE crawl_runs SET status = 'completed', finished_at = now() WHERE id = $1`, second.ID)
	require.NoError(t, err)
	third := mustCreateRun(t, st, "addisbiz")

	for id, hours := range map[uuid.UUID]int{first.ID: 3, second.ID: 2, third.ID: 1} {
		_, err = testPool.Exec(ctx, `UPDATE crawl_runs SET started_at = now() - make_interval(hours => $2) WHERE id = $1`, id, hours)
		require.NoError(t, err)
	}
	require.NoError(t, err)

	runs, total, err := st.ListRuns(ctx, "addisbiz", 1, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)
	require.Len(t, runs, 2)
	assert.Equal(t, third.ID, runs[0].ID)
	assert.Equal(t, second.ID, runs[1].ID)

	runs, total, err = st.ListRuns(ctx, "addisbiz", 2, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)
	require.Len(t, runs, 1)
	assert.Equal(t, first.ID, runs[0].ID)
}
