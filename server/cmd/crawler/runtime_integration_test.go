package main

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"hubel/server/internal/config"
	"hubel/server/internal/database"
	"hubel/server/internal/ingest/pagecrawl"
)

func TestDisabledSourceStillAllowsStatusButNotRun(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping crawler CLI integration test in short mode")
	}

	ctx := context.Background()
	container, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("hubel_crawler_cli_test"),
		postgres.WithUsername("test"),
		postgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(200*time.Second),
		),
	)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = container.Terminate(context.Background())
	})

	connStr, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	newPool := func() (*pgxpool.Pool, error) {
		return database.NewDatabase(connStr, database.Config{
			MaxOpenConns:    5,
			MaxIdleConns:    2,
			ConnMaxLifetime: time.Minute,
		})
	}

	setupPool, err := newPool()
	require.NoError(t, err)
	t.Cleanup(setupPool.Close)
	require.NoError(t, database.RunMigrations(setupPool))

	var runID uuid.UUID
	require.NoError(t, setupPool.QueryRow(ctx, `
		INSERT INTO crawl_runs (source, status, started_at, last_heartbeat_at, config)
		VALUES ('addisbiz', 'running', now(), now(), '{}'::jsonb)
		RETURNING id
	`).Scan(&runID))
	_, err = setupPool.Exec(ctx, `
		UPDATE source_registry SET enabled = false WHERE source = 'addisbiz'
	`)
	require.NoError(t, err)

	cfg := testConfig()
	cfg.DatabaseURL = connStr
	var out bytes.Buffer
	deps := cliDeps{
		LoadConfig: func() (*config.Config, error) { return cfg, nil },
		OpenDB:     func(string) (*pgxpool.Pool, error) { return newPool() },
		Out:        &out,
		Err:        io.Discard,
		Now:        func() time.Time { return testNow },
	}

	err = run([]string{"status", "--source", "addisbiz", "--run", runID.String()}, deps)
	require.NoError(t, err, "status must not require the publisher")
	assert.Contains(t, out.String(), runID.String())

	// A run id from another source must be rejected before any work is reset.
	var foreignRunID uuid.UUID
	require.NoError(t, setupPool.QueryRow(ctx, `
		INSERT INTO crawl_runs (source, status, started_at, last_heartbeat_at, config)
		VALUES ('etrade', 'running', now(), now(), '{}'::jsonb)
		RETURNING id
	`).Scan(&foreignRunID))
	_, err = setupPool.Exec(ctx, `
		INSERT INTO crawl_work (
			run_id, source, kind, url, external_key, depth, priority, status, attempts, last_error
		) VALUES ($1, 'etrade', 'detail', 'https://example.test/foreign', 'foreign', 1, 10, 'failed', 3, 'http 500')
	`, foreignRunID)
	require.NoError(t, err)

	err = run([]string{"retry", "--source", "addisbiz", "--run", foreignRunID.String()}, deps)
	require.Error(t, err)
	assert.ErrorIs(t, err, errUsage)

	var foreignStatus string
	require.NoError(t, setupPool.QueryRow(ctx,
		`SELECT status FROM crawl_work WHERE run_id = $1`, foreignRunID).Scan(&foreignStatus))
	assert.Equal(t, "failed", foreignStatus, "a foreign run's work must not be reset")

	err = run([]string{"run", "--source", "addisbiz"}, deps)
	require.Error(t, err, "run must still refuse a disabled source")
	assert.Contains(t, err.Error(), "disabled")
}

func TestRuntimeIncludesReporterjobs(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping crawler CLI integration test in short mode")
	}

	ctx := context.Background()
	container, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("hubel_crawler_reporterjobs_test"),
		postgres.WithUsername("test"),
		postgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(200*time.Second),
		),
	)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = container.Terminate(context.Background())
	})

	connStr, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	pool, err := database.NewDatabase(connStr, database.Config{
		MaxOpenConns:    5,
		MaxIdleConns:    2,
		ConnMaxLifetime: time.Minute,
	})
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, database.RunMigrations(pool))

	cfg := testConfig()
	cfg.DatabaseURL = connStr
	cfg.ReporterJobsDailyRequestBudget = 4321

	rt, err := newRuntime(ctx, cfg, pool, pagecrawl.Options{}, serveNeeds)
	require.NoError(t, err)
	require.NotNil(t, rt.Sources["reporterjobs"])
	require.NotNil(t, rt.DepsBySource["reporterjobs"].Publish)
	assert.Equal(t, "reporterjobs", rt.DepsBySource["reporterjobs"].Config.Source)
	assert.Equal(t, int64(4321), rt.Budgets["reporterjobs"])
}

func TestRuntimeIncludesEthiojobs(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping crawler CLI integration test in short mode")
	}

	ctx := context.Background()
	container, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("hubel_crawler_ethiojobs_test"),
		postgres.WithUsername("test"),
		postgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(200*time.Second),
		),
	)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = container.Terminate(context.Background())
	})

	connStr, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	pool, err := database.NewDatabase(connStr, database.Config{
		MaxOpenConns:    5,
		MaxIdleConns:    2,
		ConnMaxLifetime: time.Minute,
	})
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, database.RunMigrations(pool))

	cfg := testConfig()
	cfg.DatabaseURL = connStr
	cfg.EthioJobsDailyRequestBudget = 4321

	rt, err := newRuntime(ctx, cfg, pool, pagecrawl.Options{}, serveNeeds)
	require.NoError(t, err)

	require.NotNil(t, rt.Sources["ethiojobs"])
	deps := rt.DepsBySource["ethiojobs"]
	require.NotNil(t, deps.Publish)
	assert.Equal(t, "ethiojobs", deps.Config.Source)
	assert.Equal(t, int64(4321), deps.Config.DailyRequestBudget)
	assert.NotNil(t, rt.DepsBySource["etrade"].Publish, "the etrade block must not replace the map")
	assert.NotNil(t, rt.DepsBySource["reporterjobs"].Publish)
}
