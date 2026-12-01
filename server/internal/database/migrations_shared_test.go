package database

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// newSharedTestPool starts a PostgreSQL container and returns a connection pool.
// Migrations are not applied; callers choose when to run them.
func newSharedTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	if testing.Short() {
		t.Skip("skipping database test in short mode")
	}

	ctx := context.Background()

	pgContainer, err := postgres.Run(ctx,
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
	require.NoError(t, err, "failed to start PostgreSQL container")
	t.Cleanup(func() {
		if err := pgContainer.Terminate(context.Background()); err != nil {
			t.Logf("failed to terminate PostgreSQL container: %v", err)
		}
	})

	connStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err, "failed to get connection string")

	pool, err := NewDatabase(connStr, Config{
		MaxOpenConns:    5,
		MaxIdleConns:    2,
		ConnMaxLifetime: 5 * time.Minute,
	})
	require.NoError(t, err, "failed to connect to database")
	t.Cleanup(pool.Close)

	return pool
}

// newMigratedSharedPool starts a container and applies every embedded migration.
func newMigratedSharedPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	pool := newSharedTestPool(t)
	require.NoError(t, RunMigrations(pool), "failed to run migrations")
	return pool
}

// gooseDB opens a database/sql connection suitable for driving goose directly.
func gooseDB(t *testing.T, pool *pgxpool.Pool) *sql.DB {
	t.Helper()

	sqlDB := stdlib.OpenDB(*pool.Config().ConnConfig)
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})

	goose.SetBaseFS(migrations)
	require.NoError(t, goose.SetDialect("postgres"))
	return sqlDB
}

func TestSharedIngestionSchema(t *testing.T) {
	pool := newMigratedSharedPool(t)
	ctx := context.Background()

	tables := []string{
		"source_registry",
		"business_sources",
		"business_phones",
		"business_categories",
		"business_attributes",
		"sectors",
		"sector_aliases",
		"business_source_records",
		"business_match_candidates",
		"business_field_provenance",
		"business_conflicts",
		"business_merges",
		"crawl_runs",
		"crawl_work",
		"crawl_usage",
	}

	for _, table := range tables {
		var resolved *string
		err := pool.QueryRow(ctx, "SELECT to_regclass($1)::text", "public."+table).Scan(&resolved)
		require.NoError(t, err, "to_regclass failed for %s", table)
		require.NotNil(t, resolved, "table %s should exist", table)
	}

	rows, err := pool.Query(ctx, "SELECT source, trust_rank FROM source_registry ORDER BY trust_rank")
	require.NoError(t, err)
	defer rows.Close()

	type registrySeed struct {
		source string
		rank   int
	}
	var got []registrySeed
	for rows.Next() {
		var seed registrySeed
		require.NoError(t, rows.Scan(&seed.source, &seed.rank))
		got = append(got, seed)
	}
	require.NoError(t, rows.Err())

	assert.Equal(t, []registrySeed{
		{"owner", 10},
		{"etrade", 20},
		{"manual", 30},
		{"reporterjobs", 35},
		{"ethiojobs", 38},
		{"addisbiz", 40},
		{"ethyp", 45},
		{"hulunem", 47},
		{"shegergebeta", 48},
		{"unknown", 50},
	}, got)
}

func TestReporterjobsSourceSeed(t *testing.T) {
	pool := newMigratedSharedPool(t)
	ctx := context.Background()

	var desired string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT desired_state FROM crawl_control WHERE source='reporterjobs'`).Scan(&desired))
	assert.Equal(t, "stopped", desired)

	var aliases int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM sector_aliases WHERE source='reporterjobs'`).Scan(&aliases))
	assert.Equal(t, 29, aliases)

	_, err := pool.Exec(ctx, `INSERT INTO businesses
		(registered_name, business_type, operational_status, data_source)
		VALUES ('Reporter Test', 'other', 'unknown', 'reporterjobs')`)
	require.NoError(t, err)

	var displayName, kind string
	var rank int
	var enabled, retry, reindex bool
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT display_name, kind, trust_rank, enabled, supports_retry, supports_reindex
		FROM source_registry WHERE source='reporterjobs'`).
		Scan(&displayName, &kind, &rank, &enabled, &retry, &reindex))
	assert.Equal(t, "Ethiopian Reporter Jobs", displayName)
	assert.Equal(t, "page", kind)
	assert.Equal(t, 35, rank)
	assert.True(t, enabled)
	assert.True(t, retry)
	assert.True(t, reindex)
}

func TestReporterjobsMigrationDownRefusesWithData(t *testing.T) {
	pool := newSharedTestPool(t)
	sqlDB := gooseDB(t, pool)
	ctx := context.Background()

	require.NoError(t, goose.Up(sqlDB, "migrations"), "initial Up should succeed")

	_, err := pool.Exec(ctx, `
		INSERT INTO crawl_runs (source, status, started_at, last_heartbeat_at, config)
		VALUES ('reporterjobs', 'running', now(), now(), '{}'::jsonb)`)
	require.NoError(t, err)

	err = goose.DownTo(sqlDB, "migrations", 11)
	require.Error(t, err, "Down must refuse while reporterjobs data exists")
	assert.Contains(t, err.Error(), "cannot remove reporterjobs")
}

func TestSharedIngestionBusinessRelaxations(t *testing.T) {
	pool := newMigratedSharedPool(t)
	ctx := context.Background()

	// Directory-style rows need no TIN, registration date, or contact method.
	_, err := pool.Exec(ctx, `INSERT INTO businesses (registered_name, business_type, operational_status)
		VALUES ('Directory One', 'other', 'unknown')`)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, `INSERT INTO businesses (registered_name, business_type, operational_status)
		VALUES ('Directory Two', 'other', 'unknown')`)
	require.NoError(t, err)

	var address string
	var registrationDate *time.Time
	var tin *string
	err = pool.QueryRow(ctx, `SELECT address, registration_date, tin FROM businesses WHERE registered_name = 'Directory One'`).
		Scan(&address, &registrationDate, &tin)
	require.NoError(t, err)
	assert.Equal(t, "", address)
	assert.Nil(t, registrationDate)
	assert.Nil(t, tin)

	// A TIN remains unique across live rows but is optional.
	_, err = pool.Exec(ctx, `INSERT INTO businesses (tin, registered_name, business_type, operational_status, registration_date)
		VALUES ('1234567890', 'Tin One', 'other', 'unknown', CURRENT_DATE)`)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, `INSERT INTO businesses (tin, registered_name, business_type, operational_status, registration_date)
		VALUES ('1234567890', 'Tin Two', 'other', 'unknown', CURRENT_DATE)`)
	require.Error(t, err, "duplicate TIN should violate the unique index")

	// data_source accepts exactly the known origins.
	for _, source := range []string{"manual", "addisbiz", "etrade", "reporterjobs", "ethiojobs", "ethyp", "hulunem", "shegergebeta"} {
		_, err = pool.Exec(ctx, `INSERT INTO businesses (registered_name, business_type, operational_status, data_source)
			VALUES ($1, 'other', 'unknown', $2)`, "Source "+source, source)
		require.NoError(t, err, "data_source %q should be accepted", source)
	}

	_, err = pool.Exec(ctx, `INSERT INTO businesses (registered_name, business_type, operational_status, data_source)
		VALUES ('Source Other', 'other', 'unknown', 'other')`)
	require.Error(t, err, "data_source 'other' should be rejected")

	// Widen/narrowed columns match the shared ingestion contract.
	var phoneLength int
	err = pool.QueryRow(ctx, `SELECT character_maximum_length FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'businesses' AND column_name = 'contact_phone'`).Scan(&phoneLength)
	require.NoError(t, err)
	assert.Equal(t, 50, phoneLength)

	for _, column := range []string{"registered_name", "trade_name", "registered_name_am"} {
		var length int
		err = pool.QueryRow(ctx, `SELECT character_maximum_length FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name = 'businesses' AND column_name = $1`, column).Scan(&length)
		require.NoError(t, err, "column %s should exist", column)
		assert.Equal(t, 512, length, "column %s should be varchar(512)", column)
	}

	var sourceRegNoLength int
	err = pool.QueryRow(ctx, `SELECT character_maximum_length FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'businesses' AND column_name = 'source_reg_no'`).Scan(&sourceRegNoLength)
	require.NoError(t, err)
	assert.Equal(t, 100, sourceRegNoLength)

	var numericPrecision, numericScale int
	err = pool.QueryRow(ctx, `SELECT numeric_precision, numeric_scale FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'businesses' AND column_name = 'paid_up_capital'`).
		Scan(&numericPrecision, &numericScale)
	require.NoError(t, err)
	assert.Equal(t, 18, numericPrecision)
	assert.Equal(t, 2, numericScale)

	// The remaining shared columns exist.
	for _, column := range []string{
		"website", "source_synced_at", "quality_flags", "merged_into", "normalized_name",
	} {
		var exists bool
		err = pool.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name = 'businesses' AND column_name = $1
		)`, column).Scan(&exists)
		require.NoError(t, err)
		assert.True(t, exists, "column %s should exist", column)
	}
}

func TestSharedMigrationsUpDown(t *testing.T) {
	pool := newSharedTestPool(t)
	sqlDB := gooseDB(t, pool)

	require.NoError(t, goose.Up(sqlDB, "migrations"), "initial Up should succeed")
	require.NoError(t, goose.DownTo(sqlDB, "migrations", 0), "DownTo(0) should succeed")
	require.NoError(t, goose.Up(sqlDB, "migrations"), "second Up should succeed")

	var count int
	err := pool.QueryRow(context.Background(), "SELECT count(*) FROM source_registry").Scan(&count)
	require.NoError(t, err)
	assert.Equal(t, 10, count, "source_registry should have ten seed rows after the second Up")
}

func TestSharedIngestionBackfill(t *testing.T) {
	pool := newSharedTestPool(t)
	sqlDB := gooseDB(t, pool)
	ctx := context.Background()

	require.NoError(t, goose.UpTo(sqlDB, "migrations", 4), "pre-shared migrations should apply")

	var businessID string
	err := pool.QueryRow(ctx, `INSERT INTO businesses
		(tin, registered_name, trade_name, business_type, operational_status, registration_date, address, contact_phone)
		VALUES ('9876543210', '  MiXeD NaMe  ', 'MiXeD Trade', 'private_limited_company', 'active', CURRENT_DATE, 'Addis Ababa', '+251911234567')
		RETURNING id::text`).Scan(&businessID)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, `INSERT INTO memberships (business_id, user_id, role) VALUES ($1, 'owner-user', 'owner')`, businessID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(sqlDB, "migrations"), "shared migration should apply over existing rows")

	var normalizedName string
	err = pool.QueryRow(ctx, `SELECT normalized_name FROM businesses WHERE id = $1`, businessID).Scan(&normalizedName)
	require.NoError(t, err)
	assert.Equal(t, "  mixed name  ", normalizedName)

	var sourceCount int
	err = pool.QueryRow(ctx, `SELECT count(*) FROM business_sources WHERE business_id = $1`, businessID).Scan(&sourceCount)
	require.NoError(t, err)
	assert.Equal(t, 2, sourceCount, "existing business should get manual and owner links")

	var ownerRank int
	var ownerMethod string
	err = pool.QueryRow(ctx, `SELECT trust_rank_at_link, link_method FROM business_sources
		WHERE business_id = $1 AND source = 'owner'`, businessID).Scan(&ownerRank, &ownerMethod)
	require.NoError(t, err)
	assert.Equal(t, 10, ownerRank)
	assert.Equal(t, "claim", ownerMethod)
}

func TestBackfillContactPhonesMigration(t *testing.T) {
	pool := newSharedTestPool(t)
	sqlDB := gooseDB(t, pool)
	ctx := context.Background()

	require.NoError(t, goose.UpTo(sqlDB, "migrations", 6), "migrations before the phone backfill should apply")

	var ownerID, manualID string
	require.NoError(t, pool.QueryRow(ctx, `
		INSERT INTO businesses (registered_name, business_type, operational_status, address, contact_phone)
		VALUES ('OWNER BUSINESS', 'other', 'unknown', 'Addis Ababa', '+251 911 000 001')
		RETURNING id::text`).Scan(&ownerID))
	require.NoError(t, pool.QueryRow(ctx, `
		INSERT INTO businesses (registered_name, business_type, operational_status, address, contact_phone)
		VALUES ('MANUAL BUSINESS', 'other', 'unknown', 'Addis Ababa', '0911-000-002')
		RETURNING id::text`).Scan(&manualID))

	_, err := pool.Exec(ctx, `
		INSERT INTO memberships (business_id, user_id, role) VALUES ($1, 'owner-user', 'owner')`, ownerID)
	require.NoError(t, err)

	var directoryID string
	require.NoError(t, pool.QueryRow(ctx, `
		INSERT INTO businesses (registered_name, business_type, operational_status, address, contact_phone, data_source)
		VALUES ('DIRECTORY BUSINESS', 'other', 'unknown', 'Addis Ababa', '+251 911 000 003', 'addisbiz')
		RETURNING id::text`).Scan(&directoryID))
	_, err = pool.Exec(ctx, `
		INSERT INTO business_phones (business_id, source, kind, number, normalized, is_primary)
		VALUES ($1, 'addisbiz', 'mobile', '+251 911 000 003', '251911000003', true)`, directoryID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(sqlDB, "migrations"), "phone backfill should apply over existing rows")

	for _, tc := range []struct {
		name       string
		businessID string
		source     string
		number     string
		normalized string
	}{
		{name: "owner", businessID: ownerID, source: "owner", number: "+251 911 000 001", normalized: "251911000001"},
		{name: "manual", businessID: manualID, source: "manual", number: "0911-000-002", normalized: "0911000002"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var kind, number, normalized, source string
			var primary bool
			require.NoError(t, pool.QueryRow(ctx, `
				SELECT kind, number, normalized, source, is_primary
				FROM business_phones
				WHERE business_id = $1`, tc.businessID).
				Scan(&kind, &number, &normalized, &source, &primary))
			assert.Equal(t, "other", kind)
			assert.Equal(t, tc.number, number)
			assert.Equal(t, tc.normalized, normalized)
			assert.Equal(t, tc.source, source)
			assert.True(t, primary, "the backfilled phone is the business's only phone")

			var rank int
			var method, status string
			require.NoError(t, pool.QueryRow(ctx, `
				SELECT trust_rank_at_link, link_method, status
				FROM business_sources
				WHERE business_id = $1 AND source = $2`, tc.businessID, tc.source).
				Scan(&rank, &method, &status))
			assert.Equal(t, map[string]int{"owner": 10, "manual": 30}[tc.source], rank)
			assert.Equal(t, "manual", method)
			assert.Equal(t, "active", status)
		})
	}

	assert.Equal(t, 0, scalarCount(t, pool, `
		SELECT count(*) FROM business_sources
		WHERE business_id = $1 AND source IN ('manual', 'owner')`, directoryID),
		"a directory row with a phone row and no owner must not gain manual attribution")

	// Down removes only the backfilled phones; re-applying recreates them
	// without duplicating the source links.
	require.NoError(t, goose.DownTo(sqlDB, "migrations", 6), "phone backfill Down should succeed")
	assert.Equal(t, 0, scalarCount(t, pool, `SELECT count(*) FROM business_phones WHERE business_id IN ($1, $2)`, ownerID, manualID))

	require.NoError(t, goose.Up(sqlDB, "migrations"), "phone backfill should re-apply")
	assert.Equal(t, 1, scalarCount(t, pool, `SELECT count(*) FROM business_phones WHERE business_id = $1`, ownerID))
	assert.Equal(t, 1, scalarCount(t, pool, `SELECT count(*) FROM business_phones WHERE business_id = $1`, manualID))
	assert.Equal(t, 1, scalarCount(t, pool, `SELECT count(*) FROM business_sources WHERE business_id = $1 AND source = 'owner'`, ownerID))
	assert.Equal(t, 1, scalarCount(t, pool, `SELECT count(*) FROM business_sources WHERE business_id = $1 AND source = 'manual'`, manualID))
}

func scalarCount(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var count int
	require.NoError(t, pool.QueryRow(context.Background(), query, args...).Scan(&count))
	return count
}

func TestSharedIngestionBlockingIndexes(t *testing.T) {
	pool := newMigratedSharedPool(t)
	ctx := context.Background()

	indexes := []string{
		"idx_business_phones_normalized_last9",
		"idx_businesses_website_domain",
		"idx_businesses_tin_lookup",
	}
	for _, name := range indexes {
		var resolved *string
		err := pool.QueryRow(ctx, "SELECT to_regclass($1)::text", "public."+name).Scan(&resolved)
		require.NoError(t, err, "to_regclass failed for %s", name)
		require.NotNil(t, resolved, "index %s should exist", name)
	}

	// The two expression indexes must be built on the exact predicates the
	// publisher blocks on, otherwise the planner silently falls back to a scan.
	var definition string
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT indexdef FROM pg_indexes
		WHERE schemaname = 'public' AND indexname = 'idx_business_phones_normalized_last9'`,
	).Scan(&definition))
	assert.Contains(t, definition, `"right"(normalized, 9)`)

	require.NoError(t, pool.QueryRow(ctx, `
		SELECT indexdef FROM pg_indexes
		WHERE schemaname = 'public' AND indexname = 'idx_businesses_website_domain'`,
	).Scan(&definition))
	assert.Contains(t, definition, "split_part(")
	assert.Contains(t, definition, "regexp_replace(")
}

func TestCaptureCompleteSchema(t *testing.T) {
	pool := newMigratedSharedPool(t)
	ctx := context.Background()

	var sectors, aliases int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM sectors`).Scan(&sectors))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM sector_aliases WHERE source = 'addisbiz'`).Scan(&aliases))
	assert.Equal(t, 20, sectors)
	assert.Equal(t, 20, aliases)

	var hasSectorID bool
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_name = 'business_categories' AND column_name = 'sector_id'
		)`).Scan(&hasSectorID))
	assert.True(t, hasSectorID)

	var attrs int
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'business_attributes'
		  AND column_name IN ('business_id','source','key','label','value','raw','source_record_id')
	`).Scan(&attrs))
	assert.Equal(t, 7, attrs)
}

func TestCaptureCompleteDownDedupesOldKey(t *testing.T) {
	pool := newSharedTestPool(t)
	sqlDB := gooseDB(t, pool)
	ctx := context.Background()

	require.NoError(t, goose.Up(sqlDB, "migrations"), "initial Up should succeed")

	var businessID string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO businesses
		(registered_name, business_type, operational_status, address, data_source)
		VALUES ('DUAL SECTOR CO', 'other', 'unknown', 'Addis Ababa', 'addisbiz')
		RETURNING id::text`).Scan(&businessID))

	_, err := pool.Exec(ctx, `INSERT INTO business_categories
		(business_id, source, sector_slug, category_slug, sector_label, category_label)
		VALUES ($1, 'addisbiz', 'hospitality', 'hotels', 'Hospitality', 'Hotels')`, businessID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO business_categories
		(business_id, source, sector_slug, category_slug, sector_label, category_label)
		VALUES ($1, 'addisbiz', 'shopping', 'hotels', 'Shopping', 'Hotels')`, businessID)
	require.NoError(t, err)

	require.NoError(t, goose.DownTo(sqlDB, "migrations", 9), "Down must collapse the old key")

	var remaining int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM business_categories WHERE business_id = $1`, businessID).Scan(&remaining))
	assert.Equal(t, 1, remaining, "the old unique key allows one row per category slug")
}

func TestEthypSourceSeed(t *testing.T) {
	pool := newMigratedSharedPool(t)
	ctx := context.Background()

	var desired string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT desired_state FROM crawl_control WHERE source='ethyp'`).Scan(&desired))
	assert.Equal(t, "stopped", desired)

	var aliases int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM sector_aliases WHERE source='ethyp'`).Scan(&aliases))
	assert.Equal(t, 20, aliases)

	_, err := pool.Exec(ctx, `INSERT INTO businesses
		(registered_name, business_type, operational_status, data_source)
		VALUES ('Ethyp Test', 'other', 'unknown', 'ethyp')`)
	require.NoError(t, err)

	var displayName, kind string
	var rank int
	var enabled, retry, reindex bool
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT display_name, kind, trust_rank, enabled, supports_retry, supports_reindex
		FROM source_registry WHERE source='ethyp'`).
		Scan(&displayName, &kind, &rank, &enabled, &retry, &reindex))
	assert.Equal(t, "Ethiopia YP", displayName)
	assert.Equal(t, "page", kind)
	assert.Equal(t, 45, rank)
	assert.True(t, enabled)
	assert.True(t, retry)
	assert.True(t, reindex)
}

func TestHulunemSourceSeed(t *testing.T) {
	pool := newMigratedSharedPool(t)
	ctx := context.Background()

	var desired string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT desired_state FROM crawl_control WHERE source='hulunem'`).Scan(&desired))
	assert.Equal(t, "stopped", desired)

	var aliases int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM sector_aliases WHERE source='hulunem'`).Scan(&aliases))
	assert.Equal(t, 20, aliases)

	_, err := pool.Exec(ctx, `INSERT INTO businesses
		(registered_name, business_type, operational_status, data_source)
		VALUES ('Hulunem Test', 'other', 'unknown', 'hulunem')`)
	require.NoError(t, err)

	var displayName, kind string
	var rank int
	var enabled, retry, reindex bool
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT display_name, kind, trust_rank, enabled, supports_retry, supports_reindex
		FROM source_registry WHERE source='hulunem'`).
		Scan(&displayName, &kind, &rank, &enabled, &retry, &reindex))
	assert.Equal(t, "Hulunem", displayName)
	assert.Equal(t, "page", kind)
	assert.Equal(t, 47, rank)
	assert.True(t, enabled)
	assert.True(t, retry)
	assert.True(t, reindex)
}

func TestShegerGebetaSourceSeed(t *testing.T) {
	pool := newMigratedSharedPool(t)
	ctx := context.Background()

	var desired string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT desired_state FROM crawl_control WHERE source='shegergebeta'`).Scan(&desired))
	assert.Equal(t, "stopped", desired)

	var aliases int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM sector_aliases WHERE source='shegergebeta'`).Scan(&aliases))
	assert.Equal(t, 20, aliases)

	_, err := pool.Exec(ctx, `INSERT INTO businesses
		(registered_name, business_type, operational_status, data_source)
		VALUES ('Sheger Gebeta Test', 'other', 'unknown', 'shegergebeta')`)
	require.NoError(t, err)

	var displayName, kind string
	var rank int
	var enabled, retry, reindex bool
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT display_name, kind, trust_rank, enabled, supports_retry, supports_reindex
		FROM source_registry WHERE source='shegergebeta'`).
		Scan(&displayName, &kind, &rank, &enabled, &retry, &reindex))
	assert.Equal(t, "Sheger Gebeta", displayName)
	assert.Equal(t, "page", kind)
	assert.Equal(t, 48, rank)
	assert.True(t, enabled)
	assert.True(t, retry)
	assert.True(t, reindex)
}

func TestEthiojobsSourceSeed(t *testing.T) {
	pool := newMigratedSharedPool(t)
	ctx := context.Background()

	var desired string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT desired_state FROM crawl_control WHERE source='ethiojobs'`).Scan(&desired))
	assert.Equal(t, "stopped", desired)

	var aliases int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM sector_aliases WHERE source='ethiojobs'`).Scan(&aliases))
	assert.Equal(t, 20, aliases)

	_, err := pool.Exec(ctx, `INSERT INTO businesses
		(registered_name, business_type, operational_status, data_source)
		VALUES ('Ethio Test', 'other', 'unknown', 'ethiojobs')`)
	require.NoError(t, err)

	var displayName, kind string
	var rank int
	var enabled, retry, reindex bool
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT display_name, kind, trust_rank, enabled, supports_retry, supports_reindex
		FROM source_registry WHERE source='ethiojobs'`).
		Scan(&displayName, &kind, &rank, &enabled, &retry, &reindex))
	assert.Equal(t, "Ethiojobs", displayName)
	assert.Equal(t, "page", kind)
	assert.Equal(t, 38, rank)
	assert.True(t, enabled)
	assert.True(t, retry)
	assert.True(t, reindex)
}
