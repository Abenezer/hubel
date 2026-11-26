package control

import (
	"context"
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
)

func newTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping database test in short mode")
	}

	ctx := context.Background()
	container, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("hubel_test"),
		postgres.WithUsername("test"),
		postgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(200*time.Second),
		),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Terminate(context.Background()) })

	connStr, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	pool, err := database.NewDatabase(connStr, database.Config{
		MaxOpenConns:    5,
		MaxIdleConns:    2,
		ConnMaxLifetime: 5 * time.Minute,
	})
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, database.RunMigrations(pool))
	return pool
}

func TestControlStore(t *testing.T) {
	pool := newTestPool(t)
	store := NewPostgres(pool)
	ctx := context.Background()

	t.Run("get seeded state and missing source", func(t *testing.T) {
		st, err := store.Get(ctx, "addisbiz")
		require.NoError(t, err)
		assert.Equal(t, DesiredStopped, st.DesiredState)
		assert.Equal(t, int64(1), st.Version)

		_, err = store.Get(ctx, "nope")
		assert.ErrorIs(t, err, ErrNoControlRow)
	})

	t.Run("guarded completion respects the version", func(t *testing.T) {
		_, err := pool.Exec(ctx, `UPDATE crawl_control SET desired_state='running', version=5 WHERE source='addisbiz'`)
		require.NoError(t, err)

		ok, err := store.CompleteRunGuarded(ctx, "addisbiz", 5, "run finished", "worker:w1")
		require.NoError(t, err)
		assert.True(t, ok)

		st, err := store.Get(ctx, "addisbiz")
		require.NoError(t, err)
		assert.Equal(t, DesiredStopped, st.DesiredState)
		assert.Equal(t, int64(6), st.Version)
		assert.Equal(t, "run finished", st.Note)
		assert.Equal(t, "worker:w1", st.UpdatedBy)

		ok, err = store.CompleteRunGuarded(ctx, "addisbiz", 5, "again", "worker:w1")
		require.NoError(t, err)
		assert.False(t, ok, "the same version cannot complete twice")
	})

	t.Run("operator intent wins a completion race", func(t *testing.T) {
		_, err := pool.Exec(ctx, `UPDATE crawl_control SET desired_state='running', version=10 WHERE source='addisbiz'`)
		require.NoError(t, err)
		// Operator pressed stop after the worker read version 9.
		_, err = pool.Exec(ctx, `UPDATE crawl_control SET desired_state='paused', version=11 WHERE source='addisbiz'`)
		require.NoError(t, err)

		ok, err := store.CompleteRunGuarded(ctx, "addisbiz", 9, "run finished", "worker:w1")
		require.NoError(t, err)
		assert.False(t, ok)

		st, err := store.Get(ctx, "addisbiz")
		require.NoError(t, err)
		assert.Equal(t, DesiredPaused, st.DesiredState)
	})

	t.Run("pending commands filter by type and order", func(t *testing.T) {
		_, err := pool.Exec(ctx, `DELETE FROM crawl_commands WHERE source='addisbiz'`)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `
			INSERT INTO crawl_commands (source, command, args, requested_by, requested_at) VALUES
			('addisbiz','reindex','{}','u1', now() - interval '1 minute'),
			('addisbiz','retry','{}','u1', now() - interval '2 minutes'),
			('addisbiz','start','{}','u1', now())
		`)
		require.NoError(t, err)

		cmds, err := store.PendingCommands(ctx, "addisbiz", []string{CommandRetry, CommandReindex}, 10)
		require.NoError(t, err)
		require.Len(t, cmds, 2)
		assert.Equal(t, CommandRetry, cmds[0].Command)
		assert.Equal(t, CommandReindex, cmds[1].Command)

		cmds, err = store.PendingCommands(ctx, "addisbiz", []string{CommandStart}, 1)
		require.NoError(t, err)
		require.Len(t, cmds, 1)
		assert.Equal(t, CommandStart, cmds[0].Command)
	})

	t.Run("claim is atomic", func(t *testing.T) {
		var id int64
		err := pool.QueryRow(ctx, `
			INSERT INTO crawl_commands (source, command, args, requested_by)
			VALUES ('addisbiz','retry','{}','u2') RETURNING id
		`).Scan(&id)
		require.NoError(t, err)

		type result struct {
			ok  bool
			err error
		}
		results := make(chan result, 2)
		for i := 0; i < 2; i++ {
			go func() {
				_, ok, err := store.ClaimCommand(ctx, id, "worker")
				results <- result{ok: ok, err: err}
			}()
		}
		first := <-results
		second := <-results
		require.NoError(t, first.err)
		require.NoError(t, second.err)
		assert.True(t, first.ok != second.ok, "exactly one claim must win")
	})

	t.Run("finish command records the outcome", func(t *testing.T) {
		var id int64
		err := pool.QueryRow(ctx, `
			INSERT INTO crawl_commands (source, command, args, requested_by)
			VALUES ('addisbiz','reindex','{}','u3') RETURNING id
		`).Scan(&id)
		require.NoError(t, err)
		_, ok, err := store.ClaimCommand(ctx, id, "worker")
		require.NoError(t, err)
		require.True(t, ok)

		require.NoError(t, store.FinishCommand(ctx, id, "error", "boom"))
		var result, errText string
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT result, error FROM crawl_commands WHERE id=$1`, id).Scan(&result, &errText))
		assert.Equal(t, "error", result)
		assert.Equal(t, "boom", errText)
	})

	t.Run("heartbeat upserts every field", func(t *testing.T) {
		runID := uuid.New()
		err := store.Heartbeat(ctx, WorkerState{
			Source: "addisbiz", WorkerID: "w1", Mode: "running", EnvEnabled: false,
			DailyBudget: 123, CurrentRunID: &runID, CurrentItem: "page 2", Note: "hi",
		})
		require.NoError(t, err)

		st, err := store.GetWorkerState(ctx, "addisbiz")
		require.NoError(t, err)
		require.NotNil(t, st)
		assert.Equal(t, "w1", st.WorkerID)
		assert.Equal(t, "running", st.Mode)
		assert.False(t, st.EnvEnabled)
		assert.Equal(t, int64(123), st.DailyBudget)
		require.NotNil(t, st.CurrentRunID)
		assert.Equal(t, runID, *st.CurrentRunID)
		assert.Equal(t, "page 2", st.CurrentItem)
		assert.False(t, st.LastSeen.IsZero())

		require.NoError(t, store.Heartbeat(ctx, WorkerState{
			Source: "addisbiz", WorkerID: "w1", Mode: "paused", EnvEnabled: true, DailyBudget: 123,
		}))
		st, err = store.GetWorkerState(ctx, "addisbiz")
		require.NoError(t, err)
		assert.Equal(t, "paused", st.Mode)
		assert.True(t, st.EnvEnabled)
		assert.Nil(t, st.CurrentRunID)
	})

	t.Run("missing worker state is nil", func(t *testing.T) {
		st, err := store.GetWorkerState(ctx, "etrade")
		require.NoError(t, err)
		assert.Nil(t, st)
	})
}
