package database

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMigrationsCreateEtradeSchema proves the etrade migration lands on top of
// the shared ingestion schema: the source-local tables exist, the shared tables
// it depends on are untouched, and the legal columns used by the shared
// publisher are present exactly once.
func TestMigrationsCreateEtradeSchema(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping database test in short mode")
	}

	pool := newMigratedSharedPool(t)
	ctx := context.Background()

	for _, table := range []string{
		"etrade_tin_probes",
		"etrade_crawl_ranges",
		"etrade_tin_fetch_jobs",
		"etrade_crawl_state",
		"etrade_survey_samples",
		"legal_conditions",
		"business_licenses",
		"business_managers",
	} {
		var reg *string
		require.NoError(t, pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, table).Scan(&reg))
		require.NotNil(t, reg, table)
	}

	for _, table := range []string{
		"business_source_records",
		"business_sources",
		"business_field_provenance",
		"business_match_candidates",
		"business_conflicts",
		"crawl_usage",
	} {
		var reg *string
		require.NoError(t, pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, table).Scan(&reg))
		require.NotNil(t, reg, table)
	}

	var n int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_name='businesses' AND column_name IN ('registered_name_am','source_reg_no','paid_up_capital')`).Scan(&n))
	require.Equal(t, 3, n)

	// The seeded legal condition and the singleton crawl state row must exist.
	var codes int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM legal_conditions WHERE code = '1'`).Scan(&codes))
	require.Equal(t, 1, codes)

	var states int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM etrade_crawl_state WHERE id = 1`).Scan(&states))
	require.Equal(t, 1, states)
}
