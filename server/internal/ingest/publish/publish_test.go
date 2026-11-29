package publish

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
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

	"hubel/server/internal/database"
	"hubel/server/internal/ingest"
)

var (
	testPool      *pgxpool.Pool
	testContainer *postgres.PostgresContainer
	testQueries   *database.Queries
)

func TestMain(m *testing.M) {
	flag.Parse()

	if testing.Short() {
		os.Exit(m.Run())
	}

	ctx := context.Background()
	container, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("hubel_publish_test"),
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
	testQueries = database.New(pool)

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

func setupPublisher(t *testing.T, source string) *Publisher {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	require.NotNil(t, testPool, "postgres test container was not started")

	ctx := context.Background()
	_, err := testPool.Exec(ctx, `
		TRUNCATE business_field_provenance, business_conflicts, business_merges,
		         business_match_candidates, business_source_records, business_categories,
		         business_phones, business_sources, businesses
		RESTART IDENTITY CASCADE`)
	require.NoError(t, err)

	p, err := New(ctx, testPool, Config{
		Source:           source,
		Directory:        source == "addisbiz" || source == "reporterjobs",
		AutoLink:         0.90,
		Review:           0.70,
		RejectMemoryDays: 90,
	})
	require.NoError(t, err)
	return p
}

func publishRecord(t *testing.T, p *Publisher, rec *ingest.Record) ingest.PublishResult {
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

func directoryRecord(key, name string) *ingest.Record {
	return &ingest.Record{
		SourceKey:    key,
		Kind:         "listing",
		SourceURL:    "https://addisbiz.com/business-directory/" + key + "-listing",
		Name:         name,
		Address:      ingest.Address{City: "Addis Ababa", Region: "Addis Ababa", Country: "Ethiopia"},
		Sector:       "Hospitality",
		Category:     "Hotels",
		SectorSlug:   "hospitality",
		CategorySlug: "hotels",
	}
}

func etradeRecord(key, name string) *ingest.Record {
	return &ingest.Record{
		SourceKey: key,
		Kind:      "listing",
		SourceURL: "https://etrade.gov.et/business/" + key,
		Name:      name,
		Address:   ingest.Address{City: "Addis Ababa", Region: "Addis Ababa", Country: "Ethiopia"},
	}
}

func mustBusiness(t *testing.T, id uuid.UUID) database.Business {
	t.Helper()
	b, err := testQueries.GetBusinessByID(context.Background(), pgtype.UUID{Bytes: id, Valid: true})
	require.NoError(t, err)
	return b
}

func scalarInt(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, testPool.QueryRow(context.Background(), sql, args...).Scan(&n))
	return n
}

func scalarFloat(t *testing.T, sql string, args ...any) float64 {
	t.Helper()
	var f float64
	require.NoError(t, testPool.QueryRow(context.Background(), sql, args...).Scan(&f))
	return f
}

func TestPublishCreatesDirectoryBusiness(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	rec := directoryRecord("1001", "AARAN HOTEL")
	rec.Phones = []ingest.Phone{
		{Kind: "mobile", Number: "+251911234567"},
		{Kind: "office", Number: "+251111234567"},
		{Kind: "fax", Number: "+251111234568"},
	}

	res := publishRecord(t, p, rec)
	require.True(t, res.Created)
	require.False(t, res.Linked)
	require.Equal(t, "applied", res.Status)
	require.NotEqual(t, uuid.Nil, res.BusinessID)

	b := mustBusiness(t, res.BusinessID)
	assert.False(t, b.Tin.Valid, "directory rows must not carry a TIN")
	assert.Equal(t, "AARAN HOTEL", b.RegisteredName)
	require.True(t, b.TradeName.Valid)
	assert.Equal(t, "AARAN HOTEL", b.TradeName.String)
	assert.Equal(t, "other", b.BusinessType)
	assert.Equal(t, "unknown", b.OperationalStatus)
	assert.False(t, b.RegistrationDate.Valid)
	assert.Equal(t, "Addis Ababa, Ethiopia", b.Address)
	assert.Equal(t, "addisbiz", b.DataSource)
	require.True(t, b.NormalizedName.Valid)
	assert.Equal(t, "aaran hotel", b.NormalizedName.String)
	require.True(t, b.ContactPhone.Valid)
	assert.Equal(t, "+251911234567", b.ContactPhone.String)

	var flags map[string]bool
	require.NoError(t, json.Unmarshal(b.QualityFlags, &flags))
	assert.True(t, flags["unverified_directory"])
	assert.True(t, flags["missing_tin"])

	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_sources WHERE business_id = $1 AND source = 'addisbiz' AND trust_rank_at_link = 40`, res.BusinessID))
	assert.Equal(t, 3, scalarInt(t, `SELECT count(*) FROM business_phones WHERE business_id = $1`, res.BusinessID))
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_phones WHERE business_id = $1 AND is_primary`, res.BusinessID))
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_categories WHERE business_id = $1 AND category_slug = 'hotels'`, res.BusinessID))

	record, err := testQueries.GetSourceRecord(context.Background(), database.GetSourceRecordParams{
		Source: "addisbiz", Kind: "listing", ExternalKey: "1001",
	})
	require.NoError(t, err)
	assert.Equal(t, "applied", record.PublishStatus)
	require.True(t, record.BusinessID.Valid)

	assert.GreaterOrEqual(t, scalarInt(t, `SELECT count(*) FROM business_field_provenance WHERE business_id = $1`, res.BusinessID), 8)
	var provSource string
	var provRecord int64
	require.NoError(t, testPool.QueryRow(context.Background(),
		`SELECT source, source_record_id FROM business_field_provenance WHERE business_id = $1 AND field = 'registered_name'`,
		res.BusinessID).Scan(&provSource, &provRecord))
	assert.Equal(t, "addisbiz", provSource)
	assert.Equal(t, record.ID, provRecord)

	var phoneSource string
	var phoneRecord pgtype.Int8
	require.NoError(t, testPool.QueryRow(context.Background(),
		`SELECT source, source_record_id FROM business_field_provenance WHERE business_id = $1 AND field = 'contact_phone'`,
		res.BusinessID).Scan(&phoneSource, &phoneRecord))
	assert.Equal(t, "addisbiz", phoneSource)
	require.True(t, phoneRecord.Valid)
	assert.Equal(t, record.ID, phoneRecord.Int64)
}

func TestPublishWritesContactPhoneProvenance(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	rec := directoryRecord("1003", "AARAN HOTEL")
	rec.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	res := publishRecord(t, p, rec)
	require.True(t, res.Created)

	record, err := testQueries.GetSourceRecord(context.Background(), database.GetSourceRecordParams{
		Source: "addisbiz", Kind: "listing", ExternalKey: "1003",
	})
	require.NoError(t, err)

	var source string
	var recordID pgtype.Int8
	require.NoError(t, testPool.QueryRow(context.Background(),
		`SELECT source, source_record_id FROM business_field_provenance WHERE business_id = $1 AND field = 'contact_phone'`,
		res.BusinessID).Scan(&source, &recordID))
	assert.Equal(t, "addisbiz", source)
	require.True(t, recordID.Valid)
	assert.Equal(t, record.ID, recordID.Int64)
}

func TestPublishSkipsOverlongPhone(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	overlong := strings.Repeat("1", 60)
	rec := directoryRecord("1004", "BEDELE BREWERY SC")
	rec.Phones = []ingest.Phone{
		{Kind: "office", Number: overlong},
		{Kind: "mobile", Number: "+251911234567"},
	}

	res := publishRecord(t, p, rec)
	require.True(t, res.Created)
	assert.Equal(t, "applied", res.Status)

	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_phones WHERE business_id = $1`, res.BusinessID),
		"the over-long phone is skipped, the remaining phone is stored")
	assert.Equal(t, 0, scalarInt(t, `SELECT count(*) FROM business_phones WHERE business_id = $1 AND number = $2`, res.BusinessID, overlong))

	b := mustBusiness(t, res.BusinessID)
	require.True(t, b.ContactPhone.Valid)
	assert.Equal(t, "+251911234567", b.ContactPhone.String)
}

func TestPublishIsIdempotent(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	rec := directoryRecord("1002", "AARAN HOTEL")
	rec.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}

	first := publishRecord(t, p, rec)
	require.True(t, first.Created)
	before := mustBusiness(t, first.BusinessID)

	second := publishRecord(t, p, rec)
	assert.Equal(t, "unchanged", second.Status)
	assert.Equal(t, first.BusinessID, second.BusinessID)
	assert.False(t, second.Created)
	assert.False(t, second.Linked)

	after := mustBusiness(t, first.BusinessID)
	assert.Equal(t, before.UpdatedAt.Time, after.UpdatedAt.Time, "unchanged publish must not touch the business row")

	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM businesses`))
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_source_records`))
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_phones`))
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_categories`))
}

func TestPublishReviewsPhoneAndName(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	a := directoryRecord("2001", "AARAN HOTEL")
	a.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}

	b := directoryRecord("2002", "AARAN HOTEL")
	b.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	b.Sector, b.SectorSlug = "Food", "food"
	b.Category, b.CategorySlug = "Restaurants", "restaurants"

	first := publishRecord(t, p, a)
	require.True(t, first.Created)

	second := publishRecord(t, p, b)
	assert.True(t, second.Created)
	assert.False(t, second.Linked)
	assert.NotEqual(t, first.BusinessID, second.BusinessID)
	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM businesses`))

	var status string
	var score float64
	var candidateBusiness uuid.UUID
	var features []byte
	require.NoError(t, testPool.QueryRow(context.Background(), `
		SELECT status, score::float8, business_id, features
		FROM business_match_candidates
		WHERE left_source = 'addisbiz' AND left_key = '2002'`,
	).Scan(&status, &score, &candidateBusiness, &features))
	assert.Equal(t, "pending", status)
	assert.InDelta(t, 0.80, score, 0.001)
	assert.Equal(t, first.BusinessID, candidateBusiness)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(features, &decoded))
	assert.Equal(t, true, decoded["phone_exact"])
	assert.Equal(t, true, decoded["same_city"])
	assert.Equal(t, false, decoded["same_category"])
}

func TestPublishLinksOnPhoneDomainAndName(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	a := directoryRecord("3001", "AARAN HOTEL")
	a.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	a.Website = "https://aaranhotel.example"

	b := directoryRecord("3002", "AARAN HOTEL")
	b.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	b.Website = "https://www.aaranhotel.example/about"

	first := publishRecord(t, p, a)
	require.True(t, first.Created)

	second := publishRecord(t, p, b)
	assert.True(t, second.Linked)
	assert.False(t, second.Created)
	assert.Equal(t, "linked", second.Status)
	assert.Equal(t, first.BusinessID, second.BusinessID)
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM businesses`))
	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM business_source_records WHERE business_id = $1`, first.BusinessID))

	var status string
	require.NoError(t, testPool.QueryRow(context.Background(), `
		SELECT status FROM business_match_candidates
		WHERE left_source = 'addisbiz' AND left_key = '3002'`,
	).Scan(&status))
	assert.Equal(t, "auto_linked", status)
}

func TestPublishDoesNotAutoLinkTwoGovernmentRecords(t *testing.T) {
	p := setupPublisher(t, "etrade")

	a := etradeRecord("et-1", "GOVERNMENT TRADING")
	a.Phones = []ingest.Phone{{Kind: "office", Number: "+251111234567"}}
	a.Website = "https://govtrading.example"

	b := etradeRecord("et-2", "GOVERNMENT TRADING")
	b.Phones = []ingest.Phone{{Kind: "office", Number: "+251111234567"}}
	b.Website = "https://govtrading.example"

	first := publishRecord(t, p, a)
	require.True(t, first.Created)

	second := publishRecord(t, p, b)
	assert.True(t, second.Created)
	assert.False(t, second.Linked)
	assert.NotEqual(t, first.BusinessID, second.BusinessID)
	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM businesses`))

	var status string
	var score float64
	require.NoError(t, testPool.QueryRow(context.Background(), `
		SELECT status, score::float8 FROM business_match_candidates
		WHERE left_source = 'etrade' AND left_key = 'et-2'`,
	).Scan(&status, &score))
	assert.Equal(t, "pending", status)
	assert.GreaterOrEqual(t, score, 0.90, "the pair would have auto-linked without the government rule")
}

func TestPublishDoesNotLinkOnNameAlone(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	a := directoryRecord("4001", "AARAN HOTEL")
	b := directoryRecord("4002", "AARAN HOTEL")

	first := publishRecord(t, p, a)
	require.True(t, first.Created)

	second := publishRecord(t, p, b)
	assert.True(t, second.Created)
	assert.False(t, second.Linked)
	assert.NotEqual(t, first.BusinessID, second.BusinessID)
	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM businesses`))

	// Name + city + category is 0.40, below the review threshold, so no pair is
	// queued. The important rule is that a name alone never auto-links.
	assert.Equal(t, 0, scalarInt(t, `SELECT count(*) FROM business_match_candidates`))
}

func TestPublishMiddleBandCreatesReviewCandidate(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	a := directoryRecord("5001", "AARAN HOTEL")
	a.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}

	b := directoryRecord("5002", "AARAN HOTEL ADDIS")
	b.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}

	first := publishRecord(t, p, a)
	require.True(t, first.Created)

	second := publishRecord(t, p, b)
	assert.True(t, second.Created)
	assert.False(t, second.Linked)
	assert.NotEqual(t, first.BusinessID, second.BusinessID)

	var status string
	var score float64
	require.NoError(t, testPool.QueryRow(context.Background(), `
		SELECT status, score::float8 FROM business_match_candidates
		WHERE left_source = 'addisbiz' AND left_key = '5002'`,
	).Scan(&status, &score))
	assert.Equal(t, "pending", status)
	assert.GreaterOrEqual(t, score, 0.70)
	assert.Less(t, score, 0.90)
}

func TestPublishLinksExactTIN(t *testing.T) {
	p := setupPublisher(t, "etrade")

	a := etradeRecord("tin-1", "LEGAL NAME ONE")
	a.TIN = "0012345678"

	b := etradeRecord("tin-2", "A DIFFERENT NAME")
	b.TIN = "0012345678"

	first := publishRecord(t, p, a)
	require.True(t, first.Created)

	second := publishRecord(t, p, b)
	assert.True(t, second.Linked)
	assert.False(t, second.Created)
	assert.Equal(t, first.BusinessID, second.BusinessID)
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM businesses`))

	record, err := testQueries.GetSourceRecord(context.Background(), database.GetSourceRecordParams{
		Source: "etrade", Kind: "listing", ExternalKey: "tin-2",
	})
	require.NoError(t, err)
	assert.Equal(t, "linked", record.PublishStatus)
	require.True(t, record.BusinessID.Valid)
	assert.Equal(t, first.BusinessID, uuid.UUID(record.BusinessID.Bytes))
}

func TestPublishInvalidEmptyName(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	rec := directoryRecord("6001", "   ")
	res := publishRecord(t, p, rec)

	assert.Equal(t, "invalid", res.Status)
	assert.Equal(t, uuid.Nil, res.BusinessID)
	assert.False(t, res.Created)
	assert.Equal(t, 0, scalarInt(t, `SELECT count(*) FROM businesses`))
	assert.Equal(t, 0, scalarInt(t, `SELECT count(*) FROM business_phones`))
	assert.Equal(t, 0, scalarInt(t, `SELECT count(*) FROM business_field_provenance`))

	record, err := testQueries.GetSourceRecord(context.Background(), database.GetSourceRecordParams{
		Source: "addisbiz", Kind: "listing", ExternalKey: "6001",
	})
	require.NoError(t, err)
	assert.Equal(t, "invalid", record.PublishStatus)
	assert.False(t, record.BusinessID.Valid)
}

func TestPublishSkipsDeletedBusiness(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	rec := directoryRecord("7001", "AARAN HOTEL")
	rec.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}

	first := publishRecord(t, p, rec)
	require.True(t, first.Created)
	before := mustBusiness(t, first.BusinessID)

	_, err := testPool.Exec(context.Background(), `UPDATE businesses SET deleted_at = now() WHERE id = $1`, first.BusinessID)
	require.NoError(t, err)

	changed := directoryRecord("7001", "AARAN HOTEL")
	changed.Phones = []ingest.Phone{
		{Kind: "mobile", Number: "+251911234567"},
		{Kind: "office", Number: "+251111234567"},
	}

	res := publishRecord(t, p, changed)
	assert.Equal(t, "skipped_deleted", res.Status)
	assert.Equal(t, first.BusinessID, res.BusinessID)
	assert.False(t, res.Created)
	assert.False(t, res.Linked)

	record, err := testQueries.GetSourceRecord(context.Background(), database.GetSourceRecordParams{
		Source: "addisbiz", Kind: "listing", ExternalKey: "7001",
	})
	require.NoError(t, err)
	assert.Equal(t, "skipped_deleted", record.PublishStatus)

	// No field or phone writes: the business and its single phone are untouched.
	var afterName, afterAddress string
	var deletedAt pgtype.Timestamptz
	require.NoError(t, testPool.QueryRow(context.Background(), `
		SELECT registered_name, address, deleted_at FROM businesses WHERE id = $1`,
		first.BusinessID).Scan(&afterName, &afterAddress, &deletedAt))
	assert.Equal(t, before.RegisteredName, afterName)
	assert.Equal(t, before.Address, afterAddress)
	assert.True(t, deletedAt.Valid)
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_phones WHERE business_id = $1`, first.BusinessID))
}

func TestPublishManualCandidateLeavesFieldsUntouched(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	ctx := context.Background()
	var manualID pgtype.UUID
	require.NoError(t, testPool.QueryRow(ctx, `
		INSERT INTO businesses (
			tin, registered_name, trade_name, business_type, operational_status, registration_date,
			address, contact_phone, website, data_source, quality_flags, normalized_name
		) VALUES (
			NULL, 'AARAN HOTEL LEGACY', 'AARAN HOTEL', 'other', 'unknown', NULL,
			'Addis Ababa, Ethiopia', '+251911999999', 'https://aaranhotel.example',
			'manual', '{}'::jsonb, 'aaran hotel'
		) RETURNING id`).Scan(&manualID))
	require.True(t, manualID.Valid)

	_, err := testPool.Exec(ctx, `
		INSERT INTO business_sources (business_id, source, trust_rank_at_link, link_method, first_linked_at, last_synced_at, status)
		VALUES ($1, 'manual', 30, 'manual', now(), now(), 'active')`, manualID)
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `
		INSERT INTO business_phones (business_id, source, kind, number, normalized, is_primary)
		VALUES ($1, 'manual', 'mobile', '+251911999999', '+251911999999', true)`, manualID)
	require.NoError(t, err)

	rec := directoryRecord("8001", "AARAN HOTEL")
	rec.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911999999"}}
	rec.Website = "https://aaranhotel.example"

	res := publishRecord(t, p, rec)
	assert.True(t, res.Linked)
	assert.Equal(t, uuid.UUID(manualID.Bytes), res.BusinessID)

	b := mustBusiness(t, res.BusinessID)
	assert.Equal(t, "AARAN HOTEL LEGACY", b.RegisteredName)
	require.True(t, b.TradeName.Valid)
	assert.Equal(t, "AARAN HOTEL", b.TradeName.String)
	assert.Equal(t, "Addis Ababa, Ethiopia", b.Address)
	assert.Equal(t, "other", b.BusinessType)
	assert.Equal(t, "unknown", b.OperationalStatus)
	assert.Equal(t, "manual", b.DataSource)
	require.True(t, b.ContactPhone.Valid)
	assert.Equal(t, "+251911999999", b.ContactPhone.String, "manual rank beats addisbiz")

	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM business_sources WHERE business_id = $1`, res.BusinessID))
	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM business_phones WHERE business_id = $1`, res.BusinessID))
	assert.Equal(t, 0, scalarInt(t, `SELECT count(*) FROM business_field_provenance WHERE business_id = $1 AND field IN ('registered_name', 'trade_name', 'address', 'business_type', 'operational_status')`, res.BusinessID))

	var phoneSource string
	var phoneRecord pgtype.Int8
	require.NoError(t, testPool.QueryRow(context.Background(),
		`SELECT source, source_record_id FROM business_field_provenance WHERE business_id = $1 AND field = 'contact_phone'`,
		res.BusinessID).Scan(&phoneSource, &phoneRecord))
	assert.Equal(t, "manual", phoneSource)
	assert.False(t, phoneRecord.Valid, "the addisbiz record does not own the primary phone")
}

func insertBusinessRaw(t *testing.T, dataSource, name, normalizedName, tin, website string, deleted bool) uuid.UUID {
	t.Helper()

	tinValue := pgtype.Text{}
	if tin != "" {
		tinValue = pgtype.Text{String: tin, Valid: true}
	}
	websiteValue := pgtype.Text{}
	if website != "" {
		websiteValue = pgtype.Text{String: website, Valid: true}
	}
	deletedAt := pgtype.Timestamptz{}
	if deleted {
		deletedAt = pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true}
	}

	var id pgtype.UUID
	require.NoError(t, testPool.QueryRow(context.Background(), `
		INSERT INTO businesses (
			tin, registered_name, business_type, operational_status, registration_date,
			address, website, data_source, quality_flags, normalized_name, deleted_at
		) VALUES ($1, $2, 'other', 'unknown', NULL, 'Addis Ababa, Ethiopia', $3, $4, '{}'::jsonb, $5, $6)
		RETURNING id`,
		tinValue, name, websiteValue, dataSource, normalizedName, deletedAt).Scan(&id))
	require.True(t, id.Valid)
	return uuid.UUID(id.Bytes)
}

func insertPhoneRaw(t *testing.T, businessID uuid.UUID, source, kind, number string) {
	t.Helper()
	_, err := testPool.Exec(context.Background(), `
		INSERT INTO business_phones (business_id, source, kind, number, normalized, is_primary)
		VALUES ($1, $2, $3, $4, $4, false)`, businessID, source, kind, number)
	require.NoError(t, err)
}

func insertCategoryRaw(t *testing.T, businessID uuid.UUID, source, sectorSlug, categorySlug string) {
	t.Helper()
	_, err := testPool.Exec(context.Background(), `
		INSERT INTO business_categories (
			business_id, source, sector_slug, category_slug, sector_label, category_label
		) VALUES ($1, $2, $3, $4, $3, $4)`, businessID, source, sectorSlug, categorySlug)
	require.NoError(t, err)
}

func insertSourceRecordRaw(t *testing.T, source, kind, key, tin string, businessID uuid.UUID) {
	t.Helper()
	_, err := testPool.Exec(context.Background(), `
		INSERT INTO business_source_records (
			source, kind, external_key, tin, business_id, source_url, payload, payload_hash,
			publish_status, first_seen_at, last_seen_at, applied_at
		) VALUES ($1, $2, $3, NULLIF($4::text, '')::char(10), $5, $6, '{}'::jsonb, 'seed', 'linked', now(), now(), now())`,
		source, kind, key, tin, businessID, "https://example.test/"+key)
	require.NoError(t, err)
}

func TestPublishTINLookupDistinguishesLiveAndDeleted(t *testing.T) {
	p := setupPublisher(t, "etrade")

	deletedID := insertBusinessRaw(t, "etrade", "DELETED TIN", "deleted tin", "0077777777", "", true)
	liveID := insertBusinessRaw(t, "etrade", "LIVE TIN", "live tin", "0077777777", "", false)

	liveRec := etradeRecord("tin-live-pick", "DIFFERENT NAME")
	liveRec.TIN = "0077777777"
	liveResult := publishRecord(t, p, liveRec)
	require.True(t, liveResult.Linked)
	assert.Equal(t, liveID, liveResult.BusinessID)
	assert.NotEqual(t, deletedID, liveResult.BusinessID)

	onlyDeletedID := insertBusinessRaw(t, "etrade", "ONLY DELETED TIN", "only deleted tin", "0088888888", "", true)
	deletedRec := etradeRecord("tin-deleted-only", "DIFFERENT NAME")
	deletedRec.TIN = "0088888888"
	deletedResult := publishRecord(t, p, deletedRec)
	assert.Equal(t, "skipped_deleted", deletedResult.Status)
	assert.Equal(t, onlyDeletedID, deletedResult.BusinessID)

	assert.Equal(t, 3, scalarInt(t, `SELECT count(*) FROM businesses`))
	record, err := testQueries.GetSourceRecord(context.Background(), database.GetSourceRecordParams{
		Source: "etrade", Kind: "listing", ExternalKey: "tin-deleted-only",
	})
	require.NoError(t, err)
	assert.Equal(t, "skipped_deleted", record.PublishStatus)
}

func TestPublishLinksSourceRecordTIN(t *testing.T) {
	p := setupPublisher(t, "etrade")

	businessID := insertBusinessRaw(t, "addisbiz", "AARAN HOTEL", "aaran hotel", "", "", false)
	insertSourceRecordRaw(t, "etrade", "listing", "seed-tin", "0012345678", businessID)

	rec := etradeRecord("source-tin-new", "TOTALLY DIFFERENT NAME")
	rec.TIN = "0012345678"
	res := publishRecord(t, p, rec)

	assert.True(t, res.Linked)
	assert.False(t, res.Created)
	assert.Equal(t, businessID, res.BusinessID)
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM businesses`))

	b := mustBusiness(t, businessID)
	assert.Equal(t, "addisbiz", b.DataSource, "origin must not change on link")

	record, err := testQueries.GetSourceRecord(context.Background(), database.GetSourceRecordParams{
		Source: "etrade", Kind: "listing", ExternalKey: "source-tin-new",
	})
	require.NoError(t, err)
	assert.Equal(t, "linked", record.PublishStatus)
	require.True(t, record.BusinessID.Valid)
	assert.Equal(t, businessID, uuid.UUID(record.BusinessID.Bytes))
}

func TestPublishSourceRecordTINMismatchIsHardReject(t *testing.T) {
	p := setupPublisher(t, "etrade")

	businessID := insertBusinessRaw(t, "addisbiz", "AARAN HOTEL", "aaran hotel", "", "https://aaranhotel.example", false)
	insertPhoneRaw(t, businessID, "addisbiz", "mobile", "+251911234567")
	insertCategoryRaw(t, businessID, "addisbiz", "hospitality", "hotels")
	insertSourceRecordRaw(t, "etrade", "listing", "seed-tin-mismatch", "0012345678", businessID)

	rec := etradeRecord("source-tin-mismatch", "AARAN HOTEL")
	rec.TIN = "0087654321"
	rec.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	rec.Website = "https://aaranhotel.example"
	rec.Sector, rec.SectorSlug = "Hospitality", "hospitality"
	rec.Category, rec.CategorySlug = "Hotels", "hotels"

	res := publishRecord(t, p, rec)
	assert.True(t, res.Created)
	assert.False(t, res.Linked)
	assert.NotEqual(t, businessID, res.BusinessID)
	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM businesses`))

	var status string
	require.NoError(t, testPool.QueryRow(context.Background(), `
		SELECT status FROM business_match_candidates
		WHERE left_source = 'etrade' AND left_key = 'source-tin-mismatch'`,
	).Scan(&status))
	assert.Equal(t, "rejected", status)
}

func TestPublishExactBlockingCandidatesSurviveLimit(t *testing.T) {
	p := setupPublisher(t, "addisbiz")
	ctx := context.Background()

	// Fifty-five name-only lookalikes fill the trigram cap. The exact phone and
	// domain candidates must still be returned and queued.
	_, err := testPool.Exec(ctx, `
		INSERT INTO businesses (
			registered_name, business_type, operational_status, address, data_source,
			quality_flags, normalized_name
		)
		SELECT 'AARAN HOTEL', 'other', 'unknown', 'Addis Ababa, Ethiopia', 'addisbiz',
		       '{}'::jsonb, 'aaran hotel'
		FROM generate_series(1, 55)`)
	require.NoError(t, err)

	phoneID := insertBusinessRaw(t, "addisbiz", "AARAN HOTELS", "aaran hotels", "", "", false)
	insertPhoneRaw(t, phoneID, "addisbiz", "mobile", "+251911000001")
	insertCategoryRaw(t, phoneID, "addisbiz", "hospitality", "hotels")

	domainID := insertBusinessRaw(t, "addisbiz", "AARAN HOTEL", "aaran hotel", "", "https://aaranhotel.example", false)
	insertCategoryRaw(t, domainID, "addisbiz", "hospitality", "hotels")

	rec := directoryRecord("limit-1", "AARAN HOTEL")
	rec.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911000001"}}
	rec.Website = "https://aaranhotel.example"

	res := publishRecord(t, p, rec)
	assert.True(t, res.Created)
	assert.False(t, res.Linked)
	assert.Equal(t, 58, scalarInt(t, `SELECT count(*) FROM businesses`))
	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM business_match_candidates`))

	var status string
	require.NoError(t, testPool.QueryRow(ctx, `
		SELECT status FROM business_match_candidates
		WHERE left_source = 'addisbiz' AND left_key = 'limit-1' AND business_id = $1`,
		phoneID).Scan(&status))
	assert.Equal(t, "pending", status, "exact phone candidate must survive the 50-row cap")

	require.NoError(t, testPool.QueryRow(ctx, `
		SELECT status FROM business_match_candidates
		WHERE left_source = 'addisbiz' AND left_key = 'limit-1' AND business_id = $1`,
		domainID).Scan(&status))
	assert.Equal(t, "pending", status, "exact domain candidate must survive the 50-row cap")
}

func TestPublishStoresEveryCategoryPair(t *testing.T) {
	p := setupPublisher(t, "addisbiz")
	rec := directoryRecord("2002", "REVAXADDIS TRADING PLC")
	rec.Categories = []ingest.Category{
		{SectorLabel: "Business & Professional Services", SectorSlug: "business-professional-services",
			CategoryLabel: "Electro-Mechanical Works", CategorySlug: "electro-mechanical-works"},
		{SectorLabel: "Construction, Engineering & Real Estate", SectorSlug: "construction",
			CategoryLabel: "Electro-Mechanical Works", CategorySlug: "electro-mechanical-works"},
	}
	res := publishRecord(t, p, rec)

	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM business_categories WHERE business_id = $1`, res.BusinessID))
	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM business_categories WHERE business_id = $1 AND sector_id IS NOT NULL`, res.BusinessID))
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_categories bc JOIN sectors s ON s.id = bc.sector_id
		WHERE bc.business_id = $1 AND s.slug = 'construction'`, res.BusinessID))
}

func TestPublishLeavesUnmappedSectorNull(t *testing.T) {
	p := setupPublisher(t, "addisbiz")
	rec := directoryRecord("2003", "NEW SECTOR CO")
	rec.Categories = []ingest.Category{{SectorLabel: "Space Mining", SectorSlug: "space-mining",
		CategoryLabel: "Asteroids", CategorySlug: "asteroids"}}
	res := publishRecord(t, p, rec)

	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_categories
		WHERE business_id = $1 AND sector_slug = 'space-mining' AND sector_id IS NULL`, res.BusinessID))
}

func TestPublishReplacesCapturedAttributes(t *testing.T) {
	p := setupPublisher(t, "addisbiz")
	rec := directoryRecord("2004", "ATTRIBUTE CO")
	rec.Attributes = []ingest.Attribute{
		{Key: "employee_range", Label: "Number of Employees", Value: "10-25"},
		{Key: "addisbiz.service-area", Label: "Service Area", Value: "Nationwide"},
	}
	res := publishRecord(t, p, rec)
	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM business_attributes WHERE business_id = $1`, res.BusinessID))

	rec.Attributes = []ingest.Attribute{{Key: "employee_range", Label: "Number of Employees", Value: "25-50"}}
	publishRecord(t, p, rec)

	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_attributes WHERE business_id = $1`, res.BusinessID))
	var value string
	require.NoError(t, testPool.QueryRow(context.Background(),
		`SELECT value FROM business_attributes WHERE business_id = $1 AND key = 'employee_range'`,
		res.BusinessID).Scan(&value))
	assert.Equal(t, "25-50", value)
}

func TestFindNameCandidatesMatchesAnyCategorySlug(t *testing.T) {
	p := setupPublisher(t, "addisbiz")
	first := directoryRecord("3001", "SHARED CATEGORY CO")
	first.Categories = []ingest.Category{
		{SectorLabel: "Hospitality", SectorSlug: "hospitality", CategoryLabel: "Hotels", CategorySlug: "hotels"},
		{SectorLabel: "Food & Beverages", SectorSlug: "food-beverages", CategoryLabel: "Restaurants", CategorySlug: "restaurants"},
	}
	res := publishRecord(t, p, first)

	rows, err := testQueries.FindNameCandidates(context.Background(), database.FindNameCandidatesParams{
		Name: "shared category co", Source: "addisbiz",
		CategorySlugs: []string{"restaurants"},
	})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.True(t, rows[0].SameCategory, "a secondary category must count")
	assert.Equal(t, res.BusinessID, fromPgUUID(rows[0].ID))
}
