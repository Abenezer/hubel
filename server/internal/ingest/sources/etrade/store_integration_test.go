package etrade

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"hubel/server/internal/business"
	"hubel/server/internal/database"
	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/publish"
	sharedstore "hubel/server/internal/ingest/store"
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
		postgres.WithDatabase("hubel_etrade_test"),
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
		fmt.Fprintf(os.Stderr, "terminate postgres: %v\n", err)
	}
	os.Exit(code)
}

func newPublisher(t *testing.T, source string) *publish.Publisher {
	t.Helper()
	p, err := publish.New(context.Background(), testPool, publish.Config{
		Source:           source,
		Directory:        source == "addisbiz" || source == "reporterjobs" || source == "ethiojobs",
		AutoLink:         0.90,
		Review:           0.70,
		RejectMemoryDays: 90,
	})
	require.NoError(t, err)
	return p
}

func setupEtrade(t *testing.T) (*PostgresStore, *publish.Publisher) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping database test in short mode")
	}
	require.NotNil(t, testPool, "postgres test container was not started")

	ctx := context.Background()
	_, err := testPool.Exec(ctx, `
		TRUNCATE business_field_provenance, business_conflicts, business_merges,
		         business_match_candidates, business_source_records, business_categories,
		         business_phones, business_sources, businesses,
		         business_licenses, business_managers,
		         etrade_tin_probes, etrade_crawl_ranges, etrade_tin_fetch_jobs,
		         etrade_survey_samples, memberships, profiles, crawl_usage
		RESTART IDENTITY CASCADE`)
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `UPDATE etrade_crawl_state
		SET mode = NULL, last_seen = NULL, current_tin = NULL, note = NULL WHERE id = 1`)
	require.NoError(t, err)

	return NewPostgresStore(testPool, sharedstore.New(testPool)), newPublisher(t, "etrade")
}

func sampleRecord(t *testing.T) *ingest.Record {
	t.Helper()
	reg := fixture[Registration](t, "reg_sole_proprietor.json")
	detail := fixture[LicenseDetail](t, "license_detail_sole.json")
	rec, err := BuildRecord(reg, map[string]*LicenseDetail{detail.LicenceNumber: detail}, legalTypes())
	require.NoError(t, err)
	return rec
}

func effectiveOutcome(rec *ingest.Record) Outcome {
	return Outcome{
		TIN:            rec.TIN,
		Status:         ProbeFetched,
		Record:         rec,
		TinLookups:     1,
		LicenseLookups: 1,
		HTTPRequests:   2,
	}
}

func publishWith(t *testing.T, p *publish.Publisher, rec *ingest.Record) ingest.PublishResult {
	t.Helper()
	ctx := context.Background()
	tx, err := testPool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()

	res, err := p.Publish(ctx, tx, rec)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))
	return res
}

func scalarInt(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, testPool.QueryRow(context.Background(), sql, args...).Scan(&n))
	return n
}

func scalarString(t *testing.T, sql string, args ...any) string {
	t.Helper()
	var value string
	require.NoError(t, testPool.QueryRow(context.Background(), sql, args...).Scan(&value))
	return value
}

func valueHash(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func insertBusinessRaw(t *testing.T, dataSource, name, tin string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := testPool.QueryRow(context.Background(), `
		INSERT INTO businesses (
			registered_name, trade_name, business_type, operational_status,
			address, contact_phone, tin, data_source, normalized_name
		) VALUES ($1::varchar, $1::varchar, 'other', 'unknown', 'Addis Ababa, Ethiopia', NULL,
		          NULLIF($2::text, '')::char(10), $3, lower($1::text))
		RETURNING id`, name, tin, dataSource).Scan(&id)
	require.NoError(t, err)
	return id
}

func makeOwner(t *testing.T, businessID uuid.UUID, name string) {
	t.Helper()
	ctx := context.Background()
	_, err := testPool.Exec(ctx, `
		INSERT INTO memberships (business_id, user_id, role) VALUES ($1, 'owner-1', 'owner')`, businessID)
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `
		INSERT INTO business_sources (
			business_id, source, trust_rank_at_link, link_method, confidence,
			first_linked_at, last_synced_at, status
		) VALUES ($1, 'owner', 10, 'claim', 1, now(), now(), 'active')`, businessID)
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `
		INSERT INTO business_field_provenance (
			business_id, field, source, value_hash, chosen_at
		) VALUES ($1, 'registered_name', 'owner', $2, now())`, businessID, valueHash(t, name))
	require.NoError(t, err)
}

func TestCommitOutcomeIsIdempotent(t *testing.T) {
	store, pub := setupEtrade(t)
	rec := sampleRecord(t)
	out := effectiveOutcome(rec)

	first, err := store.CommitOutcome(context.Background(), out, pub)
	require.NoError(t, err)
	second, err := store.CommitOutcome(context.Background(), out, pub)
	require.NoError(t, err)

	assert.Equal(t, first, second)
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM businesses`))
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_licenses`))
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM etrade_tin_probes WHERE tin = $1`, rec.TIN))
	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM business_source_records WHERE source = 'etrade'`),
		"one registration and one licence source record")
}

func TestCommitOutcomePublishesThroughSharedPublisher(t *testing.T) {
	store, pub := setupEtrade(t)
	rec := sampleRecord(t)

	id, err := store.CommitOutcome(context.Background(), effectiveOutcome(rec), pub)
	require.NoError(t, err)
	require.NotEqual(t, uuid.Nil, id)

	assert.Equal(t, "etrade", scalarString(t, `SELECT data_source FROM businesses WHERE id = $1`, id))
	assert.Equal(t, rec.TIN, scalarString(t, `SELECT tin::text FROM businesses WHERE id = $1`, id))
	assert.Equal(t, "ASSEFA DEMISSE WELDEMARIAM",
		scalarString(t, `SELECT registered_name FROM businesses WHERE id = $1`, id))
	assert.Equal(t, 2, scalarInt(t, `
		SELECT count(*) FROM business_categories WHERE business_id = $1 AND source = 'etrade'`, id),
		"the subgroup and its ESIC division are published")
	assert.Equal(t, "other", scalarString(t, `
		SELECT sector_slug FROM business_categories
		WHERE business_id = $1 AND category_slug = 'transport-storage-communication'`, id))
}

func TestCommitOutcomeLinksToAddisBizRow(t *testing.T) {
	store, pub := setupEtrade(t)
	directoryPub := newPublisher(t, "addisbiz")

	directory := &ingest.Record{
		SourceKey:    "dir-1",
		Kind:         "listing",
		SourceURL:    "https://addisbiz.com/business-directory/dir-1",
		Name:         "ASSEFA DEMISSE WELDEMARIAM PLC",
		Phones:       []ingest.Phone{{Kind: "mobile", Number: "0913566550"}},
		Address:      ingest.Address{City: "Addis Ababa", Region: "Addis Ababa", Country: "Ethiopia"},
		Sector:       "Transport",
		Category:     "Transport",
		SectorSlug:   "transport",
		CategorySlug: "transport",
	}
	first := publishWith(t, directoryPub, directory)
	require.True(t, first.Created)

	// Simulate the directory row later acquiring the TIN (an earlier etrade
	// lookup or a manual correction). An exact TIN is the strongest link.
	_, err := testPool.Exec(context.Background(),
		`UPDATE businesses SET tin = '0036747459' WHERE id = $1`, first.BusinessID)
	require.NoError(t, err)

	rec := sampleRecord(t)
	id, err := store.CommitOutcome(context.Background(), effectiveOutcome(rec), pub)
	require.NoError(t, err)
	assert.Equal(t, first.BusinessID, id, "an exact TIN link must win")
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM businesses`))
	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM business_sources WHERE business_id = $1`, id))
	assert.Equal(t, "addisbiz", scalarString(t, `SELECT data_source FROM businesses WHERE id = $1`, id),
		"origin never changes on link")
	assert.Equal(t, "ASSEFA DEMISSE WELDEMARIAM PLC", scalarString(t, `SELECT trade_name FROM businesses WHERE id = $1`, id),
		"the directory trade name is retained")
}

func TestCommitOutcomePhoneNameOnlyStaysInReviewBand(t *testing.T) {
	store, pub := setupEtrade(t)
	directoryPub := newPublisher(t, "addisbiz")

	directory := &ingest.Record{
		SourceKey:    "dir-2",
		Kind:         "listing",
		SourceURL:    "https://addisbiz.com/business-directory/dir-2",
		Name:         "ASSEFA DEMISSE WELDEMARIAM PLC",
		Phones:       []ingest.Phone{{Kind: "mobile", Number: "0913566550"}},
		Address:      ingest.Address{City: "Addis Ababa", Region: "Addis Ababa", Country: "Ethiopia"},
		Sector:       "Transport",
		Category:     "Transport",
		SectorSlug:   "transport",
		CategorySlug: "transport",
	}
	first := publishWith(t, directoryPub, directory)
	require.True(t, first.Created)

	rec := sampleRecord(t) // no website, no TIN on the directory row
	id, err := store.CommitOutcome(context.Background(), effectiveOutcome(rec), pub)
	require.NoError(t, err)
	assert.NotEqual(t, first.BusinessID, id,
		"phone+name without a domain/TIN is the review band per the shared spec")
	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM businesses`))
	assert.GreaterOrEqual(t, scalarInt(t, `SELECT count(*) FROM business_match_candidates WHERE status = 'pending'`), 1)
}

func TestCommitOutcomePartialRefreshKeepsDetail(t *testing.T) {
	store, pub := setupEtrade(t)
	ctx := context.Background()
	rec := sampleRecord(t)

	_, err := store.CommitOutcome(ctx, effectiveOutcome(rec), pub)
	require.NoError(t, err)

	licenses := rec.Extras["licenses"].([]LicenseRecord)
	summary := licenses[0]
	summary.DetailFetchedAt = nil
	summary.Status = 0
	summary.ActivityGroups = nil
	summary.Region, summary.Zone, summary.Woreda, summary.Kebele, summary.HouseNo = "", "", "", "", ""
	summary.MobilePhone, summary.RegularPhone = "", ""

	partial := &ingest.Record{
		SourceKey: rec.SourceKey,
		Kind:      rec.Kind,
		SourceURL: rec.SourceURL,
		TIN:       rec.TIN,
		Name:      rec.Name,
		Phones:    rec.Phones,
		Address:   rec.Address,
		Extras: map[string]any{
			"licenses": []LicenseRecord{summary},
			"managers": []ManagerRecord{},
		},
		Flags: []string{"partial_detail"},
		Raw:   map[string]any{"registration": rec.Raw["registration"]},
	}

	out := effectiveOutcome(partial)
	out.Status = ProbePartial
	_, err = store.CommitOutcome(ctx, out, pub)
	require.NoError(t, err)

	assert.Equal(t, 1, scalarInt(t, `SELECT jsonb_array_length(activity_groups) FROM business_licenses`),
		"summary-only refresh must not erase activity groups")
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_licenses WHERE detail_fetched_at IS NOT NULL`))
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_managers`),
		"an empty manager list must not wipe earlier managers")
	var payload string
	require.NoError(t, testPool.QueryRow(ctx, `
		SELECT payload::text FROM business_source_records
		WHERE source = 'etrade' AND kind = 'license'`).Scan(&payload))
	assert.Contains(t, payload, `"detail"`, "the stored licence payload keeps the last good detail")
}

func TestCommitOutcomePreservesManualDataByAuthority(t *testing.T) {
	store, pub := setupEtrade(t)
	ctx := context.Background()
	rec := sampleRecord(t)

	manualID := insertBusinessRaw(t, "manual", "MANUAL LEGAL NAME", rec.TIN)
	_, err := testPool.Exec(ctx, `
		UPDATE businesses
		SET business_type = 'private_limited_company', operational_status = 'inactive',
		    contact_phone = '+251911111111'
		WHERE id = $1`, manualID)
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `
		INSERT INTO business_phones (business_id, source, kind, number, normalized, is_primary)
		VALUES ($1, 'manual', 'mobile', '+251911111111', '251911111111', true)`, manualID)
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `
		INSERT INTO business_sources (
			business_id, source, trust_rank_at_link, link_method, confidence,
			first_linked_at, last_synced_at, status
		) VALUES ($1, 'manual', 30, 'manual', 1, now(), now(), 'active')`, manualID)
	require.NoError(t, err)

	id, err := store.CommitOutcome(ctx, effectiveOutcome(rec), pub)
	require.NoError(t, err)
	require.Equal(t, manualID, id)

	assert.Equal(t, "ASSEFA DEMISSE WELDEMARIAM",
		scalarString(t, `SELECT registered_name FROM businesses WHERE id = $1`, id))
	assert.Equal(t, "sole_proprietorship",
		scalarString(t, `SELECT business_type FROM businesses WHERE id = $1`, id))
	assert.Equal(t, "active",
		scalarString(t, `SELECT operational_status FROM businesses WHERE id = $1`, id))
	assert.Equal(t, 1, scalarInt(t, `
		SELECT count(*) FROM business_phones
		WHERE business_id = $1 AND source = 'manual' AND number = '+251911111111'`, id),
		"manual phones are preserved as source-owned rows")
	assert.Equal(t, "0913566550",
		scalarString(t, `SELECT contact_phone FROM businesses WHERE id = $1`, id),
		"etrade outranks manual for the display phone")
}

func TestMergeBusinessRepointsLicencesAndManagers(t *testing.T) {
	_, _ = setupEtrade(t)
	ctx := context.Background()

	from := insertBusinessRaw(t, "etrade", "FROM", "0011111111")
	into := insertBusinessRaw(t, "manual", "INTO", "0022222222")
	_, err := testPool.Exec(ctx, `
		INSERT INTO business_licenses (business_id, license_number, main_guid)
		VALUES ($1, 'MERGE-L-1', gen_random_uuid())`, from)
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `
		INSERT INTO business_managers (business_id, position, name_en) VALUES ($1, 'Manager', 'MERGE MANAGER')`, from)
	require.NoError(t, err)

	tx, err := testPool.Begin(ctx)
	require.NoError(t, err)
	require.NoError(t, MergeBusiness(ctx, tx, from, into))
	require.NoError(t, tx.Commit(ctx))

	assert.Equal(t, 0, scalarInt(t, `SELECT count(*) FROM business_licenses WHERE business_id = $1`, from))
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_licenses WHERE business_id = $1`, into))
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_managers WHERE business_id = $1`, into))
}

func TestGetDetailFollowsMergeRedirect(t *testing.T) {
	store, pub := setupEtrade(t)
	ctx := context.Background()
	rec := sampleRecord(t)

	loserID, err := store.CommitOutcome(ctx, effectiveOutcome(rec), pub)
	require.NoError(t, err)
	survivorID := insertBusinessRaw(t, "manual", "SURVIVOR", "1234567890")
	_, err = testPool.Exec(ctx, `UPDATE businesses SET merged_into = $2 WHERE id = $1`, loserID, survivorID)
	require.NoError(t, err)

	detail, err := store.GetDetail(ctx, rec.TIN)
	require.NoError(t, err)
	assert.Equal(t, survivorID, detail.ID, "a merged TIN resolves to the survivor")
}

func TestCommitOutcomeRespectsOwnerFields(t *testing.T) {
	store, pub := setupEtrade(t)
	rec := sampleRecord(t)

	ownedID := insertBusinessRaw(t, "manual", "OWNER LEGAL NAME", rec.TIN)
	makeOwner(t, ownedID, "OWNER LEGAL NAME")

	id, err := store.CommitOutcome(context.Background(), effectiveOutcome(rec), pub)
	require.NoError(t, err)
	assert.Equal(t, ownedID, id)
	assert.Equal(t, "OWNER LEGAL NAME", scalarString(t, `SELECT registered_name FROM businesses WHERE id = $1`, id))

	var candidate, chosen, rule, status string
	require.NoError(t, testPool.QueryRow(context.Background(), `
		SELECT candidate_value #>> '{}', chosen_value #>> '{}', rule, status
		FROM business_conflicts
		WHERE business_id = $1 AND field = 'registered_name'
		ORDER BY id DESC LIMIT 1`, id).Scan(&candidate, &chosen, &rule, &status))
	assert.Equal(t, "ASSEFA DEMISSE WELDEMARIAM", candidate)
	assert.Equal(t, "OWNER LEGAL NAME", chosen)
	assert.Equal(t, "owner_override", rule)
	assert.Equal(t, "open", status)
}

func TestCommitOutcomeAbsentAdvancesCursor(t *testing.T) {
	store, pub := setupEtrade(t)
	ctx := context.Background()

	var rangeID uuid.UUID
	require.NoError(t, testPool.QueryRow(ctx, `
		INSERT INTO etrade_crawl_ranges (name, start_tin, end_tin, last_tin, priority, status)
		VALUES ('test-range', 100, 199, 100, 100, 'active') RETURNING id`).Scan(&rangeID))

	_, err := store.CommitOutcome(ctx, Outcome{
		TIN:               "0000000100",
		Status:            ProbeAbsent,
		HTTPStatus:        204,
		RangeID:           rangeID,
		NextTIN:           101,
		ConsecutiveAbsent: 1,
		TinLookups:        1,
		HTTPRequests:      1,
	}, pub)
	require.NoError(t, err)

	assert.EqualValues(t, 101, scalarInt(t, `SELECT last_tin FROM etrade_crawl_ranges WHERE id = $1`, rangeID))
	assert.Equal(t, 0, scalarInt(t, `SELECT hit_count FROM etrade_crawl_ranges WHERE id = $1`, rangeID))
	assert.Equal(t, 1, scalarInt(t, `SELECT consecutive_absent FROM etrade_crawl_ranges WHERE id = $1`, rangeID))
	assert.Equal(t, "absent", scalarString(t, `SELECT status FROM etrade_tin_probes WHERE tin = '0000000100'`))
}

func TestCommitOutcomeCountsUsage(t *testing.T) {
	store, pub := setupEtrade(t)
	rec := sampleRecord(t)
	out := effectiveOutcome(rec)
	out.HTTPRequests = 3
	out.LicenseLookups = 2

	_, err := store.CommitOutcome(context.Background(), out, pub)
	require.NoError(t, err)

	assert.EqualValues(t, 3, scalarInt(t,
		`SELECT http_requests FROM crawl_usage WHERE source = 'etrade' AND day = CURRENT_DATE`))
	assert.Equal(t, 1, scalarInt(t,
		`SELECT (details->>'tin_lookups')::int FROM crawl_usage WHERE source = 'etrade' AND day = CURRENT_DATE`))
	assert.Equal(t, 2, scalarInt(t,
		`SELECT (details->>'license_lookups')::int FROM crawl_usage WHERE source = 'etrade' AND day = CURRENT_DATE`))
}

func TestCommitOutcomeFinishesJob(t *testing.T) {
	store, pub := setupEtrade(t)
	rec := sampleRecord(t)
	ctx := context.Background()

	_, err := testPool.Exec(ctx, `
		INSERT INTO etrade_tin_fetch_jobs (tin, priority, status) VALUES ($1, 100, 'running')`, rec.TIN)
	require.NoError(t, err)

	out := effectiveOutcome(rec)
	out.JobTIN = rec.TIN
	_, err = store.CommitOutcome(ctx, out, pub)
	require.NoError(t, err)

	assert.Equal(t, "done", scalarString(t, `SELECT status FROM etrade_tin_fetch_jobs WHERE tin = $1`, rec.TIN))
	var finished pgtype.Timestamptz
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT finished_at FROM etrade_tin_fetch_jobs WHERE tin = $1`, rec.TIN).Scan(&finished))
	assert.True(t, finished.Valid)
}

func TestCommitOutcomeWritesLicenceSourceRecords(t *testing.T) {
	store, pub := setupEtrade(t)
	rec := sampleRecord(t)

	id, err := store.CommitOutcome(context.Background(), effectiveOutcome(rec), pub)
	require.NoError(t, err)

	assert.Equal(t, 1, scalarInt(t, `
		SELECT count(*) FROM business_source_records
		WHERE source = 'etrade' AND kind = 'license' AND external_key = 'AACATB/14/673/43371532/2018'`))

	var payload []byte
	require.NoError(t, testPool.QueryRow(context.Background(), `
		SELECT payload FROM business_source_records
		WHERE source = 'etrade' AND kind = 'license'`).Scan(&payload))
	assert.Contains(t, string(payload), `"license_number"`)
	assert.Contains(t, string(payload), `AACATB/14/673/43371532/2018`)
	assert.NotContains(t, string(payload), "BASE64PHOTO")
	assert.Equal(t, id.String(), scalarString(t,
		`SELECT business_id::text FROM business_source_records WHERE source = 'etrade' AND kind = 'license'`))
}

func TestCommitOutcomeAttachesLicencesToClaimedRow(t *testing.T) {
	store, pub := setupEtrade(t)
	rec := sampleRecord(t)

	ownedID := insertBusinessRaw(t, "manual", "OWNER LEGAL NAME", rec.TIN)
	makeOwner(t, ownedID, "OWNER LEGAL NAME")

	id, err := store.CommitOutcome(context.Background(), effectiveOutcome(rec), pub)
	require.NoError(t, err)
	require.NotEqual(t, uuid.Nil, id)
	assert.Equal(t, ownedID, id)
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_licenses WHERE business_id = $1`, id))
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_managers WHERE business_id = $1`, id))
}

func TestTryLockExcludesSecondEtradeWorker(t *testing.T) {
	store, _ := setupEtrade(t)
	ctx := context.Background()
	shared := sharedstore.New(testPool)

	release, ok, err := store.TryLock(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	defer release()

	_, ok, err = store.TryLock(ctx)
	require.NoError(t, err)
	assert.False(t, ok, "a second etrade worker must not acquire the lock")

	releaseAddis, ok, err := shared.TryLock(ctx, "addisbiz")
	require.NoError(t, err)
	require.True(t, ok, "addisbiz has an independent lock")
	releaseAddis()

	_, err = store.Usage(ctx, time.Now())
	require.NoError(t, err)
}

func TestGetDetailReturnsLicencesManagersAndClaimState(t *testing.T) {
	store, pub := setupEtrade(t)
	rec := sampleRecord(t)
	ctx := context.Background()

	id, err := store.CommitOutcome(ctx, effectiveOutcome(rec), pub)
	require.NoError(t, err)

	detail, err := store.GetDetail(ctx, rec.TIN)
	require.NoError(t, err)
	require.NotNil(t, detail)
	assert.Equal(t, id, detail.ID)
	assert.Equal(t, business.ClaimUnclaimed, detail.ClaimState)
	require.Len(t, detail.Licenses, 1)
	assert.Equal(t, "AACATB/14/673/43371532/2018", detail.Licenses[0].LicenseNumber)
	require.NotNil(t, detail.Licenses[0].RenewedTo)
	assert.Equal(t, "2026-07-07", *detail.Licenses[0].RenewedTo)
	require.Len(t, detail.Managers, 1)
	assert.Equal(t, "ASSEFA DEMISSE", *detail.Managers[0].NameEN)
	assert.Equal(t, []string{"etrade"}, detail.Sources)

	_, err = testPool.Exec(ctx, `INSERT INTO memberships (business_id, user_id, role) VALUES ($1, 'owner-1', 'owner')`, id)
	require.NoError(t, err)
	detail, err = store.GetDetail(ctx, rec.TIN)
	require.NoError(t, err)
	assert.Equal(t, business.ClaimClaimed, detail.ClaimState)

	_, err = testPool.Exec(ctx, `INSERT INTO profiles (business_id, publish_status) VALUES ($1, 'published')`, id)
	require.NoError(t, err)
	detail, err = store.GetDetail(ctx, rec.TIN)
	require.NoError(t, err)
	assert.Equal(t, business.ClaimPublished, detail.ClaimState)
}

func TestEnqueueFetchAndClaimJob(t *testing.T) {
	store, _ := setupEtrade(t)
	ctx := context.Background()
	tin := "0036747459"

	queued, err := store.EnqueueFetch(ctx, tin)
	require.NoError(t, err)
	require.True(t, queued)
	job, err := store.ClaimJob(ctx)
	require.NoError(t, err)
	require.NotNil(t, job)
	assert.Equal(t, tin, job.TIN)

	require.NoError(t, store.FinishJob(ctx, tin, "done", ""))
	assert.Equal(t, "done", scalarString(t, `SELECT status FROM etrade_tin_fetch_jobs WHERE tin = $1`, tin))
}

func TestWorkerHealthy(t *testing.T) {
	store, _ := setupEtrade(t)
	ctx := context.Background()

	healthy, err := store.WorkerHealthy(ctx, time.Minute)
	require.NoError(t, err)
	assert.False(t, healthy, "no heartbeat yet")

	require.NoError(t, store.Heartbeat(ctx, "run", "", ""))
	healthy, err = store.WorkerHealthy(ctx, time.Minute)
	require.NoError(t, err)
	assert.True(t, healthy)

	require.NoError(t, store.Heartbeat(ctx, "disabled", "", ""))
	healthy, err = store.WorkerHealthy(ctx, time.Minute)
	require.NoError(t, err)
	assert.False(t, healthy, "a disabled worker is not available for cache-through")
}

func TestStatusCountsProbesAndUsage(t *testing.T) {
	store, pub := setupEtrade(t)
	rec := sampleRecord(t)
	ctx := context.Background()
	_, err := store.CommitOutcome(ctx, effectiveOutcome(rec), pub)
	require.NoError(t, err)

	status, err := store.Status(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 1, status.Totals[ProbeFetched])
	assert.EqualValues(t, 2, status.Today.HTTPRequests)
	assert.False(t, status.Worker.LastSeen.IsZero())
	if len(status.RecentErrors) > 0 {
		assert.Equal(t, string(ProbeFailed), status.RecentErrors[0].Status)
	}
}

func TestEnqueueDueTINsQueuesPastDueProbes(t *testing.T) {
	store, _ := setupEtrade(t)
	ctx := context.Background()

	_, err := testPool.Exec(ctx, `
		INSERT INTO etrade_tin_probes (tin, status, next_attempt_at)
		VALUES ('0000000042', 'failed', now() - interval '1 hour')`)
	require.NoError(t, err)

	n, err := store.EnqueueDueTINs(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	assert.Equal(t, "queued", scalarString(t,
		`SELECT status FROM etrade_tin_fetch_jobs WHERE tin = '0000000042'`))
}

func TestCompleteRangeDoesNotCountAProbe(t *testing.T) {
	store, _ := setupEtrade(t)
	ctx := context.Background()

	var rangeID uuid.UUID
	require.NoError(t, testPool.QueryRow(ctx, `
		INSERT INTO etrade_crawl_ranges (name, start_tin, end_tin, last_tin, priority, status, probe_count)
		VALUES ('complete-me', 100, 105, 105, 100, 'active', 7) RETURNING id`).Scan(&rangeID))

	rng := &Range{ID: rangeID, Name: "complete-me", StartTIN: 100, EndTIN: 105, LastTIN: 105}
	require.NoError(t, store.CompleteRange(ctx, rng))

	assert.Equal(t, "done", scalarString(t,
		`SELECT status FROM etrade_crawl_ranges WHERE id = $1`, rangeID))
	assert.Equal(t, 7, scalarInt(t,
		`SELECT probe_count FROM etrade_crawl_ranges WHERE id = $1`, rangeID))
}

func TestEnqueueFetchReportsExistingDoneJob(t *testing.T) {
	store, _ := setupEtrade(t)
	ctx := context.Background()
	const tin = "0036747459"

	_, err := testPool.Exec(ctx,
		`INSERT INTO etrade_tin_fetch_jobs (tin, priority, status, finished_at) VALUES ($1, 100, 'done', now())`, tin)
	require.NoError(t, err)

	queued, err := store.EnqueueFetch(ctx, tin)
	require.NoError(t, err)
	assert.False(t, queued, "a done job must not be advertised as queued")
	assert.Equal(t, "done", scalarString(t,
		`SELECT status FROM etrade_tin_fetch_jobs WHERE tin = $1`, tin))

	_, err = testPool.Exec(ctx, `UPDATE etrade_tin_fetch_jobs SET status = 'failed' WHERE tin = $1`, tin)
	require.NoError(t, err)
	queued, err = store.EnqueueFetch(ctx, tin)
	require.NoError(t, err)
	assert.True(t, queued, "a failed job is requeued")
}

func TestStatusQueueAndThroughput(t *testing.T) {
	store, _ := setupEtrade(t)
	ctx := context.Background()

	_, err := testPool.Exec(ctx, `
		INSERT INTO etrade_tin_fetch_jobs (tin, status) VALUES
			('3000000001', 'queued'),
			('3000000002', 'queued'),
			('3000000003', 'running')
	`)
	require.NoError(t, err)

	_, err = testPool.Exec(ctx, `
		INSERT INTO etrade_tin_probes (tin, status, next_attempt_at, fetched_at) VALUES
			('4000000001', 'failed',  now() - interval '1 minute', NULL),
			('4000000002', 'skipped', NULL, NULL),
			('4000000003', 'fetched', NULL, now() - interval '10 minutes'),
			('4000000004', 'fetched', NULL, now() - interval '2 hours')
	`)
	require.NoError(t, err)

	status, err := store.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(2), status.Queue.Queued)
	assert.Equal(t, int64(1), status.Queue.Running)
	assert.Equal(t, int64(1), status.Queue.Failed)
	assert.Equal(t, int64(1), status.Queue.Skipped)
	assert.Equal(t, int64(1), status.Queue.DueProbes)
	assert.InDelta(t, 1.0/3600.0, status.ThroughputPerSecond, 0.00001,
		"only probes completed in the last hour count toward throughput")
}
