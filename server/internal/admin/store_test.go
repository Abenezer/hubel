package admin

import (
	"context"
	"encoding/json"
	"flag"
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
)

var testPool *pgxpool.Pool

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		os.Exit(m.Run())
	}
	ctx := context.Background()
	container, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("hubel_admin_test"),
		postgres.WithUsername("test"),
		postgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(200*time.Second),
		),
	)
	if err != nil {
		panic(err)
	}
	connStr, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		panic(err)
	}
	pool, err := database.NewDatabase(connStr, database.Config{
		MaxOpenConns: 5, MaxIdleConns: 2, ConnMaxLifetime: 5 * time.Minute,
	})
	if err != nil {
		panic(err)
	}
	testPool = pool
	if err := database.RunMigrations(pool); err != nil {
		panic(err)
	}
	code := m.Run()
	pool.Close()
	_ = container.Terminate(ctx)
	os.Exit(code)
}

func setupAdmin(t *testing.T) *Store {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping database test in short mode")
	}
	ctx := context.Background()
	_, err := testPool.Exec(ctx, `
		TRUNCATE businesses, crawl_commands, crawl_worker_state, etrade_crawl_ranges
		RESTART IDENTITY CASCADE
	`)
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `
		UPDATE crawl_control SET desired_state = 'stopped', version = 1, note = '', updated_by = 'system'
	`)
	require.NoError(t, err)
	return NewStore(testPool)
}

func seedBusiness(t *testing.T, name, tin, source string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := testPool.QueryRow(context.Background(), `
		INSERT INTO businesses (tin, registered_name, normalized_name, business_type,
		                        operational_status, data_source, address)
		VALUES ($1, $2::text, lower($2::text), 'sole_proprietorship', 'active', $3, '')
		RETURNING id
	`, tin, name, source).Scan(&id)
	require.NoError(t, err)
	return id
}

func seedOwner(t *testing.T, businessID uuid.UUID) {
	t.Helper()
	_, err := testPool.Exec(context.Background(), `
		INSERT INTO memberships (business_id, user_id, role) VALUES ($1, 'usr_owner', 'owner')
	`, businessID)
	require.NoError(t, err)
}

func seedClaim(t *testing.T, businessID uuid.UUID, status string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := testPool.QueryRow(context.Background(), `
		INSERT INTO membership_claims (business_id, requester_user_id, status, requested_at)
		VALUES ($1, 'usr_requester', $2, now())
		RETURNING id
	`, businessID, status).Scan(&id)
	require.NoError(t, err)
	return id
}

func TestStoreOverviewAndCompanies(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()

	memberClaimed := seedBusiness(t, "Alpha Trading PLC", "1000000001", "etrade")
	seedOwner(t, memberClaimed)
	approvedClaimed := seedBusiness(t, "Beta Services", "1000000002", "addisbiz")
	seedClaim(t, approvedClaimed, "approved")
	unclaimed := seedBusiness(t, "Gamma Retail", "1000000003", "manual")
	seedClaim(t, unclaimed, "pending")
	merged := seedBusiness(t, "Merged Co", "1000000004", "manual")
	deleted := seedBusiness(t, "Deleted Co", "1000000005", "manual")

	_, err := testPool.Exec(ctx, `UPDATE businesses SET merged_into = $1 WHERE id = $2`, memberClaimed, merged)
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `UPDATE businesses SET deleted_at = now() WHERE id = $1`, deleted)
	require.NoError(t, err)

	var conflictID int64
	err = testPool.QueryRow(ctx, `
		INSERT INTO business_conflicts (business_id, field, candidate_value, candidate_source,
		                                chosen_value, chosen_source, rule, status)
		VALUES ($1, 'registered_name', '"Gamma Retail LLC"', 'etrade',
		        '"Gamma Retail"', 'manual', 'trust', 'open')
		RETURNING id
	`, unclaimed).Scan(&conflictID)
	require.NoError(t, err)

	_, err = testPool.Exec(ctx, `
		INSERT INTO business_phones (business_id, source, kind, number, is_primary)
		VALUES ($1, 'owner', 'mobile', '0911000000', true)
	`, memberClaimed)
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `
		INSERT INTO business_sources (business_id, source, trust_rank_at_link, link_method, status, last_synced_at)
		VALUES ($1, 'etrade', 20, 'tin', 'active', now())
	`, memberClaimed)
	require.NoError(t, err)

	overview, err := store.Overview(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(3), overview.Businesses.Total)
	assert.Equal(t, int64(2), overview.Businesses.Claimed)
	assert.Equal(t, int64(1), overview.Businesses.Unclaimed)
	assert.Equal(t, int64(3), overview.Businesses.AddedToday)
	assert.Equal(t, int64(1), overview.Claims.Pending)
	assert.Equal(t, int64(1), overview.Claims.Approved)
	assert.Equal(t, int64(1), overview.Conflicts.Open)
	assert.NotEmpty(t, overview.BySource)
	assert.NotEmpty(t, overview.ByStatus)

	items, total, err := store.ListCompanies(ctx, CompanyFilter{Page: 1, PerPage: 50})
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)
	assert.Len(t, items, 3, "merged and deleted rows are excluded by default")

	items, total, err = store.ListCompanies(ctx, CompanyFilter{
		IncludeMerged: true, IncludeDeleted: true, Page: 1, PerPage: 50,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(5), total)
	assert.Len(t, items, 5)

	yes := true
	items, total, err = store.ListCompanies(ctx, CompanyFilter{Claimed: &yes, Page: 1, PerPage: 50})
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	for _, item := range items {
		assert.True(t, item.Claimed)
	}

	no := false
	items, total, err = store.ListCompanies(ctx, CompanyFilter{Claimed: &no, Page: 1, PerPage: 50})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, items, 1)
	assert.Equal(t, unclaimed, items[0].ID)
	assert.True(t, items[0].PendingClaim)
	assert.Equal(t, int64(1), items[0].OpenConflicts)

	items, total, err = store.ListCompanies(ctx, CompanyFilter{Query: "beta serv", Page: 1, PerPage: 50})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, items, 1)
	assert.Equal(t, approvedClaimed, items[0].ID)

	items, total, err = store.ListCompanies(ctx, CompanyFilter{Query: "1000000003", Page: 1, PerPage: 50})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, items, 1)
	assert.Equal(t, unclaimed, items[0].ID)

	items, total, err = store.ListCompanies(ctx, CompanyFilter{Page: 1, PerPage: 2})
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)
	assert.Len(t, items, 2)
	items, total, err = store.ListCompanies(ctx, CompanyFilter{Page: 2, PerPage: 2})
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)
	assert.Len(t, items, 1)

	detail, err := store.Company(ctx, memberClaimed)
	require.NoError(t, err)
	assert.Equal(t, "Alpha Trading PLC", detail.Business.RegisteredName)
	assert.True(t, detail.Business.Claimed)
	require.Len(t, detail.Phones, 1)
	assert.Equal(t, "0911000000", detail.Phones[0].Number)
	require.Len(t, detail.Sources, 1)
	assert.Equal(t, "etrade", detail.Sources[0].Source)

	detail, err = store.Company(ctx, unclaimed)
	require.NoError(t, err)
	require.Len(t, detail.Conflicts, 1)
	assert.Equal(t, "registered_name", detail.Conflicts[0].Field)
	require.Len(t, detail.Claims, 1)
	assert.Equal(t, "pending", detail.Claims[0].Status)

	_, err = store.Company(ctx, uuid.New())
	assert.ErrorIs(t, err, ErrNotFound)

	records, total, err := store.CompanySourceRecords(ctx, memberClaimed, 1, 50)
	require.NoError(t, err)
	assert.Equal(t, int64(0), total)
	assert.Empty(t, records)
}

func TestStoreCompanySourceRecords(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()
	id := seedBusiness(t, "Record Co", "1000000010", "etrade")

	_, err := testPool.Exec(ctx, `
		INSERT INTO business_source_records
			(source, kind, external_key, tin, business_id, source_url, payload, payload_hash, publish_status, first_seen_at, last_seen_at)
		VALUES
			('etrade', 'registration', '1000000010', '1000000010', $1,
			 'https://example.test/1', '{"name":"Record Co"}', 'h1', 'applied', now(), now()),
			('addisbiz', 'detail', 'detail-1', '1000000010', $1,
			 'https://example.test/2', '{"name":"Record Co"}', 'h2', 'applied', now() - interval '1 day', now())
	`, id)
	require.NoError(t, err)

	records, total, err := store.CompanySourceRecords(ctx, id, 1, 1)
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	require.Len(t, records, 1)
	assert.False(t, records[0].FirstSeenAt.Before(time.Now().Add(-time.Minute)), "newest first")
}

func TestStoreClaims(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()

	firstBusiness := seedBusiness(t, "Claim Co", "2000000001", "manual")
	first := seedClaim(t, firstBusiness, "pending")
	_, err := testPool.Exec(ctx, `UPDATE membership_claims SET requested_at = now() - interval '2 days' WHERE id = $1`, first)
	require.NoError(t, err)

	secondBusiness := seedBusiness(t, "Second Claim Co", "2000000003", "manual")
	prior := seedClaim(t, secondBusiness, "rejected")
	_, err = testPool.Exec(ctx, `UPDATE membership_claims SET requested_at = now() - interval '3 days' WHERE id = $1`, prior)
	require.NoError(t, err)
	second := seedClaim(t, secondBusiness, "pending")
	_, err = testPool.Exec(ctx, `UPDATE membership_claims SET requested_at = now() - interval '1 day' WHERE id = $1`, second)
	require.NoError(t, err)

	approved := seedBusiness(t, "Approved Co", "2000000002", "manual")
	seedClaim(t, approved, "approved")

	claims, total, err := store.ListClaims(ctx, "pending", 1, 50)
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	require.Len(t, claims, 2)
	assert.Equal(t, first, claims[0].ID, "pending claims are oldest first")
	assert.Equal(t, second, claims[1].ID)
	assert.Equal(t, int64(0), claims[0].PriorClaims)
	assert.Equal(t, int64(1), claims[1].PriorClaims)
	assert.Equal(t, "Claim Co", claims[0].BusinessName)

	claims, total, err = store.ListClaims(ctx, "approved", 1, 50)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	assert.Equal(t, "approved", claims[0].Status)

	claims, total, err = store.ListClaims(ctx, "", 1, 1)
	require.NoError(t, err)
	assert.Equal(t, int64(4), total)
	assert.Len(t, claims, 1)
}

func TestStoreConflicts(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()
	business := seedBusiness(t, "Conflict Co", "3000000001", "etrade")

	_, err := testPool.Exec(ctx, `
		INSERT INTO business_conflicts (business_id, field, candidate_value, candidate_source,
		                                chosen_value, chosen_source, rule, status, created_at, resolved_at)
		VALUES
			($1, 'address', '"A"', 'etrade', '"B"', 'manual', 'trust', 'open', now(), NULL),
			($1, 'phone', '"1"', 'addisbiz', '"2"', 'manual', 'trust', 'resolved', now(), now())
	`, business)
	require.NoError(t, err)

	items, total, err := store.ListConflicts(ctx, "open", "", "", 1, 50)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, items, 1)
	assert.Equal(t, "address", items[0].Field)

	items, total, err = store.ListConflicts(ctx, "", "phone", "addisbiz", 1, 50)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, items, 1)
	assert.Equal(t, "phone", items[0].Field)

	items, total, err = store.ListConflicts(ctx, "", "", "", 1, 50)
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	assert.Len(t, items, 2)
}

func TestStoreCrawlerSources(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()

	sources, err := store.ListCrawlerSources(ctx)
	require.NoError(t, err)
	require.Len(t, sources, 7, "only page/api sources with a control row are crawlers")
	assert.Equal(t, []string{"etrade", "reporterjobs", "ethiojobs", "addisbiz", "ethyp", "hulunem", "shegergebeta"},
		[]string{sources[0].Source, sources[1].Source, sources[2].Source, sources[3].Source, sources[4].Source, sources[5].Source, sources[6].Source})
	for _, source := range sources {
		assert.True(t, source.SupportsRetry)
		assert.True(t, source.SupportsReindex)
		assert.Nil(t, source.Worker, "the worker has not reported yet")
	}

	_, err = store.GetCrawlerSource(ctx, "owner")
	assert.ErrorIs(t, err, ErrNotCrawler)
	_, err = store.GetCrawlerSource(ctx, "manual")
	assert.ErrorIs(t, err, ErrNotCrawler)
	_, err = store.GetCrawlerSource(ctx, "missing")
	assert.ErrorIs(t, err, ErrNotFound)

	_, err = testPool.Exec(ctx, `
		INSERT INTO crawl_worker_state (source, worker_id, mode, env_enabled, daily_budget, last_seen)
		VALUES ('etrade', 'w1', 'running', false, 30000, now())
	`)
	require.NoError(t, err)
	item, err := store.GetCrawlerSource(ctx, "etrade")
	require.NoError(t, err)
	require.NotNil(t, item.Worker)
	assert.True(t, item.Worker.Online)
	assert.False(t, item.Worker.EnvEnabled)
	assert.Equal(t, int64(30000), item.Worker.DailyBudget)
}

func TestStoreCreateCommand(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()

	cmd, control, err := store.CreateCommand(ctx, "addisbiz", CommandInput{
		Command: "start", RequestedBy: "usr_admin", Note: "kick off",
	})
	require.NoError(t, err)
	assert.Equal(t, "start", cmd.Command)
	assert.Equal(t, "usr_admin", cmd.RequestedBy)
	assert.Equal(t, "running", control.DesiredState)
	assert.Equal(t, int64(2), control.ControlVersion)
	assert.Equal(t, "kick off", control.ControlNote)

	again, control, err := store.CreateCommand(ctx, "addisbiz", CommandInput{
		Command: "start", RequestedBy: "usr_admin", Note: "double click",
	})
	require.NoError(t, err)
	assert.Equal(t, cmd.ID, again.ID, "an identical unconsumed command is deduped")
	assert.Equal(t, int64(2), control.ControlVersion, "dedupe does not bump the version")

	var count int64
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT count(*) FROM crawl_commands WHERE source = 'addisbiz'`).Scan(&count))
	assert.Equal(t, int64(1), count)

	_, _, err = store.CreateCommand(ctx, "addisbiz", CommandInput{
		Command: "pause", RequestedBy: "usr_admin",
	})
	require.NoError(t, err)
	st, err := store.GetCrawlerSource(ctx, "addisbiz")
	require.NoError(t, err)
	assert.Equal(t, "paused", st.DesiredState)
	assert.Equal(t, int64(3), st.ControlVersion)

	_, _, err = store.CreateCommand(ctx, "owner", CommandInput{Command: "start", RequestedBy: "usr_admin"})
	assert.ErrorIs(t, err, ErrNotCrawler)

	_, _, err = store.CreateCommand(ctx, "addisbiz", CommandInput{Command: "bogus", RequestedBy: "usr_admin"})
	assert.ErrorIs(t, err, ErrUnsupportedCommand)

	_, err = testPool.Exec(ctx, `UPDATE source_registry SET supports_retry = false WHERE source = 'addisbiz'`)
	require.NoError(t, err)
	_, _, err = store.CreateCommand(ctx, "addisbiz", CommandInput{Command: "retry", RequestedBy: "usr_admin"})
	assert.ErrorIs(t, err, ErrUnsupportedCommand)

	_, err = testPool.Exec(ctx, `UPDATE source_registry SET supports_retry = true, supports_reindex = true WHERE source = 'addisbiz'`)
	require.NoError(t, err)
	_, _, err = store.CreateCommand(ctx, "addisbiz", CommandInput{
		Command: "retry", Args: []byte(`{"run_id":"` + uuid.NewString() + `"}`), RequestedBy: "usr_admin",
	})
	require.NoError(t, err)
}

func TestStoreCreateCommandBackfillCategoriesIsEtradeOnly(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()

	cmd, _, err := store.CreateCommand(ctx, "etrade", CommandInput{
		Command: "backfill_categories", RequestedBy: "alice",
	})
	require.NoError(t, err)
	assert.Equal(t, "backfill_categories", cmd.Command)

	_, _, err = store.CreateCommand(ctx, "addisbiz", CommandInput{
		Command: "backfill_categories", RequestedBy: "alice",
	})
	assert.ErrorIs(t, err, ErrUnsupportedCommand)
}

func TestStoreListCommands(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()

	_, _, err := store.CreateCommand(ctx, "etrade", CommandInput{Command: "pause", RequestedBy: "alice"})
	require.NoError(t, err)
	_, _, err = store.CreateCommand(ctx, "addisbiz", CommandInput{Command: "start", RequestedBy: "bob"})
	require.NoError(t, err)
	_, _, err = store.CreateCommand(ctx, "addisbiz", CommandInput{Command: "stop", RequestedBy: "alice"})
	require.NoError(t, err)

	items, total, err := store.ListCommands(ctx, "addisbiz", "", 1, 50)
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	assert.Len(t, items, 2)

	items, total, err = store.ListCommands(ctx, "", "alice", 1, 50)
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	for _, item := range items {
		assert.Equal(t, "alice", item.RequestedBy)
	}
}

func TestStoreOfflineStartStopStartKeepsLatestIntent(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()

	first, _, err := store.CreateCommand(ctx, "addisbiz", CommandInput{
		Command: "start", RequestedBy: "admin",
	})
	require.NoError(t, err)
	stopped, control, err := store.CreateCommand(ctx, "addisbiz", CommandInput{
		Command: "stop", RequestedBy: "admin",
	})
	require.NoError(t, err)
	assert.Equal(t, "stopped", control.DesiredState)

	third, control, err := store.CreateCommand(ctx, "addisbiz", CommandInput{
		Command: "start", RequestedBy: "admin",
	})
	require.NoError(t, err)
	assert.NotEqual(t, first.ID, third.ID, "the latest Start must be a new command")
	assert.NotEqual(t, stopped.ID, third.ID)
	assert.Equal(t, "running", control.DesiredState, "the latest Start must win")
	assert.Equal(t, int64(4), control.ControlVersion)

	var count int64
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT count(*) FROM crawl_commands WHERE source = 'addisbiz'`).Scan(&count))
	assert.Equal(t, int64(3), count)
}

func TestStoreRedundantStateCommandDoesNotBumpVersion(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()

	_, control, err := store.CreateCommand(ctx, "addisbiz", CommandInput{
		Command: "start", RequestedBy: "admin",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), control.ControlVersion)

	// Pretend the worker consumed the first command; a redundant Start while
	// already running is audit-only and must not invalidate a completion guard.
	_, err = testPool.Exec(ctx, `UPDATE crawl_commands SET consumed_at = now(), consumed_by = 'w'`)
	require.NoError(t, err)
	_, control, err = store.CreateCommand(ctx, "addisbiz", CommandInput{
		Command: "start", RequestedBy: "admin",
	})
	require.NoError(t, err)
	assert.Equal(t, "running", control.DesiredState)
	assert.Equal(t, int64(2), control.ControlVersion)
}

// A nil slice marshals as JSON null, which breaks clients that call .map on
// every collection. The detail response must always carry arrays.
func TestNewCompanyDetailMarshalsEmptyCollectionsAsArrays(t *testing.T) {
	raw, err := json.Marshal(newCompanyDetail(Company{}))
	require.NoError(t, err)

	var payload map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &payload))

	for _, key := range []string{
		"sources", "claims", "conflicts", "phones", "categories", "attributes", "licenses", "managers",
	} {
		assert.JSONEq(t, "[]", string(payload[key]), key)
	}
}

func TestStoreCompanyCapturedAttributes(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()
	businessID := seedBusiness(t, "CAPTURE CO", "1000000099", "addisbiz")

	_, err := testPool.Exec(ctx, `
		INSERT INTO business_attributes (business_id, source, key, label, value, raw)
		VALUES ($1, 'addisbiz', 'employee_range', 'Number of Employees', '10-25', '{"href":""}')`,
		businessID)
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `
		INSERT INTO business_attributes (business_id, source, key, label, value, raw)
		VALUES ($1, 'addisbiz', 'addisbiz.service-area', 'Service Area', 'Nationwide', '{}')`,
		businessID)
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `
		INSERT INTO business_categories (business_id, source, sector_slug, category_slug, sector_label, category_label)
		VALUES ($1, 'addisbiz', 'space-mining', 'asteroids', 'Space Mining', 'Asteroids')`,
		businessID)
	require.NoError(t, err)

	detail, err := store.Company(ctx, businessID)
	require.NoError(t, err)
	require.Len(t, detail.Attributes, 2)
	assert.Equal(t, "addisbiz.service-area", detail.Attributes[0].Key)
	assert.Equal(t, "Nationwide", detail.Attributes[0].Value)

	require.Len(t, detail.Categories, 1)
	assert.Nil(t, detail.Categories[0].SectorID, "unmapped categories expose a null sector")
}

func TestCreateRange(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()

	got, err := store.CreateRange(ctx, RangeInput{Prefix: "0067", MaxWidth: 1_000_000}, "u-admin")
	require.NoError(t, err)
	assert.Equal(t, "manual-0067000000-0067999999", got.Name)
	assert.Equal(t, "queued", got.Status)
	assert.Equal(t, int64(67_000_000), got.StartTIN)
	assert.Equal(t, int64(67_999_999), got.EndTIN)
	assert.Equal(t, int64(67_000_000), got.LastTIN)
	assert.Equal(t, 10, got.Priority)

	_, err = store.CreateRange(ctx, RangeInput{Prefix: "0067", MaxWidth: 1_000_000}, "u-admin")
	assert.ErrorIs(t, err, ErrRangeExists)

	var command string
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT command FROM crawl_commands WHERE source='etrade' ORDER BY id DESC LIMIT 1`).Scan(&command))
	assert.Equal(t, "range_add", command)
}

func TestUpdateRangeClampsCursor(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()
	created, err := store.CreateRange(ctx, RangeInput{Prefix: "0067", MaxWidth: 1_000_000}, "u-admin")
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `UPDATE etrade_crawl_ranges SET last_tin = 67500000 WHERE id = $1`, created.ID)
	require.NoError(t, err)

	start, end := int64(67_600_000), int64(67_700_000)
	got, err := store.UpdateRange(ctx, created.ID, RangePatch{StartTIN: &start, EndTIN: &end, MaxWidth: 1_000_000}, "u-admin")
	require.NoError(t, err)
	assert.Equal(t, int64(67_600_000), got.StartTIN)
	assert.Equal(t, int64(67_600_000), got.LastTIN)

	var command string
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT command FROM crawl_commands WHERE source='etrade' ORDER BY id DESC LIMIT 1`).Scan(&command))
	assert.Equal(t, "range_update", command)
}

func TestUpdateRangePausesAndDeleteRemoves(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()
	created, err := store.CreateRange(ctx, RangeInput{Prefix: "0068", MaxWidth: 1_000_000}, "u-admin")
	require.NoError(t, err)

	paused := "paused"
	got, err := store.UpdateRange(ctx, created.ID, RangePatch{Status: &paused, MaxWidth: 1_000_000}, "u-admin")
	require.NoError(t, err)
	assert.Equal(t, "paused", got.Status)

	require.NoError(t, store.DeleteRange(ctx, created.ID, "u-admin"))
	_, err = store.UpdateRange(ctx, created.ID, RangePatch{Status: &paused, MaxWidth: 1_000_000}, "u-admin")
	assert.ErrorIs(t, err, ErrNotFound)

	var command string
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT command FROM crawl_commands WHERE source='etrade' ORDER BY id DESC LIMIT 1`).Scan(&command))
	assert.Equal(t, "range_delete", command)
}

func TestUpdateRangeAllowsActiveBounds(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()
	created, err := store.CreateRange(ctx, RangeInput{Prefix: "0067", MaxWidth: 1_000_000}, "u-admin")
	require.NoError(t, err)
	_, err = testPool.Exec(ctx,
		`UPDATE etrade_crawl_ranges SET status='active', last_tin=67500000 WHERE id = $1`, created.ID)
	require.NoError(t, err)

	start, end := int64(67_600_000), int64(67_800_000)
	got, err := store.UpdateRange(ctx, created.ID,
		RangePatch{StartTIN: &start, EndTIN: &end, MaxWidth: 1_000_000}, "u-admin")
	require.NoError(t, err)
	assert.Equal(t, "active", got.Status)
	assert.Equal(t, int64(67_600_000), got.LastTIN)
}
