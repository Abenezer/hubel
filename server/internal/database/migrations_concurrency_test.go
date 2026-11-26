package database

import (
	"context"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
)

func TestRunMigrationsConcurrent(t *testing.T) {
	pool := newSharedTestPool(t)
	fsys := fstest.MapFS{
		"00001_slow.sql": &fstest.MapFile{Data: []byte(`-- +goose Up
SELECT pg_sleep(0.2);
CREATE TABLE slow_test (id integer);
-- +goose Down
DROP TABLE slow_test;
`)},
	}

	const workers = 3
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- runMigrations(pool, fsys)
		}()
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}

	var table *string
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT to_regclass('public.slow_test')::text`).Scan(&table))
	require.NotNil(t, table, "slow_test should exist exactly once")
}
