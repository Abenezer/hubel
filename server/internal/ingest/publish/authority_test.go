package publish

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

// isDirectoryTestSource mirrors the registry's directory flag for the test
// helpers, so a publisher test runs with production's config.
func isDirectoryTestSource(source string) bool {
	return source == "addisbiz" || source == "reporterjobs" || source == "ethiojobs" || source == "ethyp" || source == "hulunem" || source == "shegergebeta"
}

// newTestPublisher builds a publisher against the shared test database without
// truncating it. Multi-source tests call setupPublisher once and then add the
// other sources with this helper.
func newTestPublisher(t *testing.T, source string, cfg Config) *Publisher {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	require.NotNil(t, testPool, "postgres test container was not started")

	cfg.Source = source
	cfg.Directory = isDirectoryTestSource(source)
	p, err := New(context.Background(), testPool, cfg)
	require.NoError(t, err)
	return p
}

func setupPublisherConfig(t *testing.T, source string, cfg Config) *Publisher {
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

	cfg.Source = source
	cfg.Directory = isDirectoryTestSource(source)
	p, err := New(ctx, testPool, cfg)
	require.NoError(t, err)
	return p
}

func insertBusinessSourceRaw(t *testing.T, businessID uuid.UUID, source string, rank int, method string) {
	t.Helper()
	_, err := testPool.Exec(context.Background(), `
		INSERT INTO business_sources (
			business_id, source, trust_rank_at_link, link_method, confidence,
			first_linked_at, last_synced_at, status
		) VALUES ($1, $2, $3, $4, 1, now(), now(), 'active')
		ON CONFLICT (business_id, source) DO NOTHING`, businessID, source, rank, method)
	require.NoError(t, err)
}

func insertProvenanceRaw(t *testing.T, businessID uuid.UUID, field, source string, recordID *int64, value any) {
	t.Helper()
	hash, err := canonicalHash(value)
	require.NoError(t, err)

	rec := pgtype.Int8{}
	if recordID != nil {
		rec = pgtype.Int8{Int64: *recordID, Valid: true}
	}
	_, err = testPool.Exec(context.Background(), `
		INSERT INTO business_field_provenance (
			business_id, field, source, source_record_id, value_hash, chosen_at
		) VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (business_id, field) DO UPDATE SET
			source = EXCLUDED.source,
			source_record_id = EXCLUDED.source_record_id,
			value_hash = EXCLUDED.value_hash,
			chosen_at = now()`,
		businessID, field, source, rec, hash)
	require.NoError(t, err)
}

func insertPhoneRawAt(t *testing.T, businessID uuid.UUID, source, kind, number string, observed time.Time) {
	t.Helper()
	_, err := testPool.Exec(context.Background(), `
		INSERT INTO business_phones (business_id, source, kind, number, normalized, is_primary, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $4, false, $5, $5)`, businessID, source, kind, number, observed)
	require.NoError(t, err)
}

func scalarString(t *testing.T, sql string, args ...any) string {
	t.Helper()
	var value string
	require.NoError(t, testPool.QueryRow(context.Background(), sql, args...).Scan(&value))
	return value
}

func jsonText(t *testing.T, raw []byte) string {
	t.Helper()
	var value string
	require.NoError(t, json.Unmarshal(raw, &value))
	return value
}

func jsonFlag(t *testing.T, sql string, id uuid.UUID, name string) bool {
	t.Helper()
	var raw []byte
	require.NoError(t, testPool.QueryRow(context.Background(), sql, id).Scan(&raw))
	var flags map[string]any
	require.NoError(t, json.Unmarshal(raw, &flags))
	present, _ := flags[name].(bool)
	return present
}

func TestReporterjobsIsDirectory(t *testing.T) {
	p := setupPublisher(t, "reporterjobs")
	rec := directoryRecord("rj-1", "REPORTER CO")
	rec.Address = ingest.Address{City: "Addis Ababa", Country: "Ethiopia"}

	res := publishRecord(t, p, rec)
	require.True(t, res.Created)

	b := mustBusiness(t, res.BusinessID)
	assert.Equal(t, "reporterjobs", b.DataSource)
	assert.Equal(t, "other", b.BusinessType)
	assert.Equal(t, "unknown", b.OperationalStatus)
	assert.Equal(t, "reporterjobs", scalarString(t, `
		SELECT source FROM business_field_provenance
		WHERE business_id = $1 AND field = 'data_source'`, res.BusinessID))
	assert.Equal(t, true, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
		res.BusinessID, "unverified_directory"))
}

func TestManualBusinessLinkedByReporterjobsStaysVerified(t *testing.T) {
	pManual := setupPublisher(t, "manual")
	manual := directoryRecord("manual-1", "MANUAL CO")
	manual.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	manual.Website = "https://manual.example"
	first := publishRecord(t, pManual, manual)
	require.True(t, first.Created)

	pReporter := newTestPublisher(t, "reporterjobs", Config{})
	reporter := directoryRecord("rj-1", "MANUAL CO")
	reporter.Phones = manual.Phones
	reporter.Website = manual.Website
	res := publishRecord(t, pReporter, reporter)
	require.True(t, res.Linked)

	assert.Equal(t, false, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
		first.BusinessID, "unverified_directory"),
		"a manual-origin business linked by reporterjobs is not a directory-origin business")
}

func TestEtradeRecordUpgradesDirectoryRow(t *testing.T) {
	pDirectory := setupPublisher(t, "addisbiz")

	directory := directoryRecord("9101", "AARAN HOTEL")
	directory.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	directory.Website = "https://aaranhotel.example"
	first := publishRecord(t, pDirectory, directory)
	require.True(t, first.Created)

	pEtrade := newTestPublisher(t, "etrade", Config{})

	etrade := etradeRecord("et-9101", "AARAN HOTEL PLC")
	etrade.TIN = "0012345678"
	etrade.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	etrade.Website = "https://aaranhotel.example"
	etrade.Extras = map[string]any{
		"registration_date":  "2020-04-15",
		"operational_status": "active",
		"business_type":      "private_limited_company",
	}

	res := publishRecord(t, pEtrade, etrade)
	require.True(t, res.Linked, "phone+domain+name must cross the auto-link threshold")
	require.False(t, res.Created)
	assert.Equal(t, first.BusinessID, res.BusinessID)

	b := mustBusiness(t, res.BusinessID)
	require.True(t, b.Tin.Valid)
	assert.Equal(t, "0012345678", b.Tin.String)
	assert.Equal(t, "AARAN HOTEL PLC", b.RegisteredName, "etrade legal name wins registered_name")
	require.True(t, b.TradeName.Valid)
	assert.Equal(t, "AARAN HOTEL", b.TradeName.String, "the directory display name is retained")
	assert.Equal(t, "active", b.OperationalStatus)
	assert.Equal(t, "private_limited_company", b.BusinessType)
	require.True(t, b.RegistrationDate.Valid)
	assert.Equal(t, "2020-04-15", b.RegistrationDate.Time.Format("2006-01-02"))
	assert.Equal(t, "addisbiz", b.DataSource, "data_source is the origin and must not change on link")

	assert.Equal(t, 2, scalarInt(t, `
		SELECT count(*) FROM business_sources WHERE business_id = $1`, res.BusinessID))

	assert.Equal(t, "etrade", scalarString(t, `
		SELECT source FROM business_field_provenance
		WHERE business_id = $1 AND field = 'registered_name'`, res.BusinessID))
	assert.Equal(t, "etrade", scalarString(t, `
		SELECT source FROM business_field_provenance
		WHERE business_id = $1 AND field = 'tin'`, res.BusinessID))
	assert.Equal(t, "etrade", scalarString(t, `
		SELECT source FROM business_field_provenance
		WHERE business_id = $1 AND field = 'operational_status'`, res.BusinessID))
}

func TestEtradeCreatesBusinessWithLegalFields(t *testing.T) {
	p := setupPublisher(t, "etrade")

	rec := etradeRecord("et-legal-1", "ASSEFA DEMISSE WELDEMARIAM")
	rec.TIN = "0012345678"
	rec.Extras = map[string]any{
		"trade_name":         "ASSEFA TRADING",
		"registration_date":  "2020-04-15T00:00:00Z",
		"operational_status": "active",
		"business_type":      "sole_proprietorship",
		"paid_up_capital":    float64(80000),
		"source_reg_no":      "AA/BO/01/1/0003563/2012",
		"registered_name_am": "አሰፋ ደምሴ ወልደማርያም",
	}

	res := publishRecord(t, p, rec)
	require.True(t, res.Created)

	b := mustBusiness(t, res.BusinessID)
	require.True(t, b.Tin.Valid)
	assert.Equal(t, "0012345678", b.Tin.String)
	assert.Equal(t, "ASSEFA DEMISSE WELDEMARIAM", b.RegisteredName)
	require.True(t, b.TradeName.Valid)
	assert.Equal(t, "ASSEFA TRADING", b.TradeName.String)
	assert.Equal(t, "sole_proprietorship", b.BusinessType)
	assert.Equal(t, "active", b.OperationalStatus)
	require.True(t, b.RegistrationDate.Valid)
	assert.Equal(t, "2020-04-15", b.RegistrationDate.Time.Format("2006-01-02"))
	require.True(t, b.RegisteredNameAm.Valid)
	assert.Equal(t, "አሰፋ ደምሴ ወልደማርያም", b.RegisteredNameAm.String)
	require.True(t, b.SourceRegNo.Valid)
	assert.Equal(t, "AA/BO/01/1/0003563/2012", b.SourceRegNo.String)
	assert.Equal(t, "etrade", b.DataSource)
	assert.Equal(t, "80000.00", scalarString(t,
		`SELECT paid_up_capital::text FROM businesses WHERE id = $1`, res.BusinessID))
}

func TestWeakerSourceDoesNotReplaceStrongerValue(t *testing.T) {
	pEtrade := setupPublisher(t, "etrade")

	etrade := etradeRecord("et-strong", "AARAN HOTEL PLC")
	etrade.TIN = "0012345678"
	etrade.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	etrade.Website = "https://aaranhotel.example"
	first := publishRecord(t, pEtrade, etrade)
	require.True(t, first.Created)

	pDirectory := newTestPublisher(t, "addisbiz", Config{})
	directory := directoryRecord("dir-weak", "AARAN HOTEL")
	directory.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	directory.Website = "https://aaranhotel.example"

	res := publishRecord(t, pDirectory, directory)
	require.True(t, res.Linked)
	assert.Equal(t, first.BusinessID, res.BusinessID)

	b := mustBusiness(t, res.BusinessID)
	assert.Equal(t, "AARAN HOTEL PLC", b.RegisteredName, "a weaker source never replaces a stronger value")
	assert.Equal(t, "etrade", scalarString(t, `
		SELECT source FROM business_field_provenance
		WHERE business_id = $1 AND field = 'registered_name'`, res.BusinessID))

	var candidateValue, chosenValue []byte
	var candidateSource, chosenSource, rule, status string
	require.NoError(t, testPool.QueryRow(context.Background(), `
		SELECT candidate_value, candidate_source, chosen_value, chosen_source, rule, status
		FROM business_conflicts
		WHERE business_id = $1 AND field = 'registered_name'
		ORDER BY id DESC LIMIT 1`, res.BusinessID).
		Scan(&candidateValue, &candidateSource, &chosenValue, &chosenSource, &rule, &status))
	assert.Equal(t, "AARAN HOTEL", jsonText(t, candidateValue))
	assert.Equal(t, "addisbiz", candidateSource)
	assert.Equal(t, "AARAN HOTEL PLC", jsonText(t, chosenValue))
	assert.Equal(t, "etrade", chosenSource)
	assert.Equal(t, "trust_rank", rule)
	assert.Equal(t, "open", status)
}

func TestOwnerVerifiedFieldIsNeverOverwrittenAndSuggestionIsQueued(t *testing.T) {
	p := setupPublisher(t, "etrade")
	ctx := context.Background()

	businessID := insertBusinessRaw(t, "manual", "OWNER LEGAL NAME", "owner legal name", "0012345678", "", false)
	insertBusinessSourceRaw(t, businessID, "owner", 10, "claim")
	insertProvenanceRaw(t, businessID, "registered_name", "owner", nil, "OWNER LEGAL NAME")

	rec := etradeRecord("et-owner-1", "ETRADE LEGAL NAME")
	rec.TIN = "0012345678"
	res := publishRecord(t, p, rec)
	require.True(t, res.Linked)
	assert.Equal(t, businessID, res.BusinessID)

	b := mustBusiness(t, businessID)
	assert.Equal(t, "OWNER LEGAL NAME", b.RegisteredName, "owner-verified values are never changed automatically")
	assert.Equal(t, "owner", scalarString(t, `
		SELECT source FROM business_field_provenance
		WHERE business_id = $1 AND field = 'registered_name'`, businessID))

	var candidateValue, chosenValue []byte
	var candidateSource, chosenSource, rule, status string
	require.NoError(t, testPool.QueryRow(ctx, `
		SELECT candidate_value, candidate_source, chosen_value, chosen_source, rule, status
		FROM business_conflicts
		WHERE business_id = $1 AND field = 'registered_name'
		ORDER BY id DESC LIMIT 1`, businessID).
		Scan(&candidateValue, &candidateSource, &chosenValue, &chosenSource, &rule, &status))
	assert.Equal(t, "ETRADE LEGAL NAME", jsonText(t, candidateValue))
	assert.Equal(t, "etrade", candidateSource)
	assert.Equal(t, "OWNER LEGAL NAME", jsonText(t, chosenValue))
	assert.Equal(t, "owner", chosenSource)
	assert.Equal(t, "owner_override", rule)
	assert.Equal(t, "open", status)
}

func TestEqualRankDisagreementQueuesReview(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	first := publishRecord(t, p, directoryRecord("equal-1", "AARAN HOTEL"))
	require.True(t, first.Created)

	second := publishRecord(t, p, directoryRecord("equal-1", "AARAN HOTEL PLC"))
	assert.Equal(t, "updated", second.Status)
	assert.Equal(t, first.BusinessID, second.BusinessID)

	b := mustBusiness(t, first.BusinessID)
	assert.Equal(t, "AARAN HOTEL", b.RegisteredName, "equal rank keeps the current value")

	var candidateValue, chosenValue []byte
	var candidateSource, chosenSource, status string
	var rule pgtype.Text
	require.NoError(t, testPool.QueryRow(context.Background(), `
		SELECT candidate_value, candidate_source, chosen_value, chosen_source, rule, status
		FROM business_conflicts
		WHERE business_id = $1 AND field = 'registered_name'
		ORDER BY id DESC LIMIT 1`, first.BusinessID).
		Scan(&candidateValue, &candidateSource, &chosenValue, &chosenSource, &rule, &status))
	assert.Equal(t, "AARAN HOTEL PLC", jsonText(t, candidateValue))
	assert.Equal(t, "addisbiz", candidateSource)
	assert.Equal(t, "AARAN HOTEL", jsonText(t, chosenValue))
	assert.Equal(t, "addisbiz", chosenSource)
	assert.False(t, rule.Valid, "equal rank is not a trust-rank win")
	assert.Equal(t, "open", status)
}

func TestDirectoryNeverSetsTIN(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	rec := directoryRecord("no-tin-1", "AARAN HOTEL")
	rec.TIN = "0012345678"
	res := publishRecord(t, p, rec)
	require.True(t, res.Created)

	b := mustBusiness(t, res.BusinessID)
	assert.False(t, b.Tin.Valid, "directory data never sets a TIN")

	assert.Equal(t, "", scalarString(t, `
		SELECT COALESCE(tin::text, '') FROM business_source_records
		WHERE source = 'addisbiz' AND kind = 'listing' AND external_key = 'no-tin-1'`))
	assert.Equal(t, 0, scalarInt(t, `
		SELECT count(*) FROM business_field_provenance
		WHERE business_id = $1 AND field = 'tin'`, res.BusinessID))
}

func TestEtradeRepublishEnrichesPlaceholderDefaults(t *testing.T) {
	p := setupPublisher(t, "etrade")

	base := etradeRecord("et-placeholder-1", "PLACEHOLDER LEGAL NAME")
	base.TIN = "0012345678"
	created := publishRecord(t, p, base)
	require.True(t, created.Created)
	assert.Equal(t, 0, created.Conflicts, "placeholder defaults are not conflicting values")

	b := mustBusiness(t, created.BusinessID)
	assert.Equal(t, "other", b.BusinessType)
	assert.Equal(t, "unknown", b.OperationalStatus)
	assert.Equal(t, 0, scalarInt(t, `
		SELECT count(*) FROM business_field_provenance
		WHERE business_id = $1 AND field IN ('business_type', 'operational_status')`, created.BusinessID),
		"etrade placeholders the record did not supply stay unattributed")

	rich := etradeRecord("et-placeholder-1", "PLACEHOLDER LEGAL NAME")
	rich.TIN = "0012345678"
	rich.Extras = map[string]any{
		"business_type":      "sole_proprietorship",
		"operational_status": "active",
	}
	updated := publishRecord(t, p, rich)
	require.Equal(t, "updated", updated.Status)
	assert.Equal(t, created.BusinessID, updated.BusinessID)

	b = mustBusiness(t, created.BusinessID)
	assert.Equal(t, "sole_proprietorship", b.BusinessType, "a later republish can still supply the real business type")
	assert.Equal(t, "active", b.OperationalStatus)
	assert.Equal(t, "etrade", scalarString(t, `
		SELECT source FROM business_field_provenance
		WHERE business_id = $1 AND field = 'business_type'`, created.BusinessID))
	assert.Equal(t, "etrade", scalarString(t, `
		SELECT source FROM business_field_provenance
		WHERE business_id = $1 AND field = 'operational_status'`, created.BusinessID))
}

func TestPublishWaitsForBusinessRowLock(t *testing.T) {
	p := setupPublisher(t, "addisbiz")
	ctx := context.Background()

	a := directoryRecord("lock-a", "AARAN HOTEL")
	a.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	a.Website = "https://aaranhotel.example"
	first := publishRecord(t, p, a)
	require.True(t, first.Created)

	tx, err := testPool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `SELECT id FROM businesses WHERE id = $1 FOR UPDATE`, first.BusinessID)
	require.NoError(t, err)

	b := directoryRecord("lock-b", "AARAN HOTEL")
	b.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	b.Website = "https://aaranhotel.example"

	type outcome struct {
		res ingest.PublishResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		txCtx := context.Background()
		tx2, err := testPool.Begin(txCtx)
		if err != nil {
			done <- outcome{err: err}
			return
		}
		res, err := p.Publish(txCtx, tx2, b)
		if err != nil {
			_ = tx2.Rollback(txCtx)
			done <- outcome{err: err}
			return
		}
		done <- outcome{res: res, err: tx2.Commit(txCtx)}
	}()

	deadline := time.Now().Add(10 * time.Second)
	waited := false
	for time.Now().Before(deadline) {
		var waiting int
		require.NoError(t, testPool.QueryRow(ctx,
			`SELECT count(*) FROM pg_locks WHERE NOT granted`).Scan(&waiting))
		if waiting > 0 {
			waited = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	require.True(t, waited, "the second publisher must wait for the business row lock")
	require.NoError(t, tx.Commit(ctx))

	select {
	case out := <-done:
		require.NoError(t, out.err)
		assert.True(t, out.res.Linked)
		assert.Equal(t, first.BusinessID, out.res.BusinessID)
	case <-time.After(10 * time.Second):
		t.Fatal("publisher did not resume after the business row lock was released")
	}
}

func TestPrimaryPhoneFollowsAuthorityAndRecency(t *testing.T) {
	pEtrade := setupPublisher(t, "etrade")

	// Authority: an owner-verified phone stays primary even when a fresher
	// registry phone arrives.
	ownedID := insertBusinessRaw(t, "manual", "OWNED BUSINESS", "owned business", "0055555555", "", false)
	insertBusinessSourceRaw(t, ownedID, "owner", 10, "claim")
	insertPhoneRawAt(t, ownedID, "owner", "mobile", "+251911000000", time.Now().Add(-48*time.Hour))
	insertProvenanceRaw(t, ownedID, "contact_phone", "owner", nil, "+251911000000")

	owned := etradeRecord("et-phone-owner", "OWNED BUSINESS")
	owned.TIN = "0055555555"
	owned.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251922000000"}}
	ownedResult := publishRecord(t, pEtrade, owned)
	require.True(t, ownedResult.Linked)
	assert.Equal(t, ownedID, ownedResult.BusinessID)
	assert.Equal(t, "+251911000000", scalarString(t,
		`SELECT contact_phone FROM businesses WHERE id = $1`, ownedID))
	assert.Equal(t, "owner", scalarString(t, `
		SELECT source FROM business_field_provenance
		WHERE business_id = $1 AND field = 'contact_phone'`, ownedID))

	// Recency: within the same authority, the most recently observed phone is
	// the display number.
	recencyID := insertBusinessRaw(t, "manual", "RECENCY BUSINESS", "recency business", "0066666666", "", false)
	insertBusinessSourceRaw(t, recencyID, "manual", 30, "manual")
	insertPhoneRawAt(t, recencyID, "manual", "office", "+251111000001", time.Now().Add(-72*time.Hour))
	insertPhoneRawAt(t, recencyID, "manual", "office", "+251111000002", time.Now().Add(-1*time.Hour))

	recency := etradeRecord("et-phone-recency", "RECENCY BUSINESS")
	recency.TIN = "0066666666"
	recencyResult := publishRecord(t, pEtrade, recency)
	require.True(t, recencyResult.Linked)
	assert.Equal(t, recencyID, recencyResult.BusinessID)
	assert.Equal(t, "+251111000002", scalarString(t, `
		SELECT contact_phone FROM businesses WHERE id = $1`, recencyID))
	assert.Equal(t, "+251111000002", scalarString(t, `
		SELECT number FROM business_phones
		WHERE business_id = $1 AND is_primary`, recencyID))
}

// anchorSourceRecord pre-links a source record to an existing business, as a
// previous crawl would have done, using a distinct payload so the next publish
// takes the republish path. Authority tests then exercise field precedence
// without depending on the identity match score.
func anchorSourceRecord(t *testing.T, p *Publisher, rec *ingest.Record, businessID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	tx, err := testPool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()

	stale := *rec
	stale.Name = "PREVIOUS PAYLOAD"
	payload, err := json.Marshal(&stale)
	require.NoError(t, err)

	q := p.queries.WithTx(tx)
	_, err = p.store.saveSourceRecord(ctx, q, &stale, payload, sha256Hex(payload), toPgUUID(businessID), "linked")
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))
}

func TestReporterjobsNameRanksAboveAddisbizBelowEtrade(t *testing.T) {
	pAddis := setupPublisher(t, "addisbiz")
	addis := directoryRecord("ab-1", "OLD DIRECTORY NAME")
	first := publishRecord(t, pAddis, addis)
	require.True(t, first.Created)

	pReporter := newTestPublisher(t, "reporterjobs", Config{})
	reporter := directoryRecord("rj-1", "NEW REPORTER NAME")
	anchorSourceRecord(t, pReporter, reporter, first.BusinessID)

	res := publishRecord(t, pReporter, reporter)
	require.Equal(t, "updated", res.Status)

	b := mustBusiness(t, first.BusinessID)
	assert.Equal(t, "NEW REPORTER NAME", b.RegisteredName)
	require.True(t, b.TradeName.Valid)
	assert.Equal(t, "NEW REPORTER NAME", b.TradeName.String)
}

func TestEtradeNameStaysAboveReporterjobs(t *testing.T) {
	pEtrade := setupPublisher(t, "etrade")
	etrade := etradeRecord("et-1", "LEGAL NAME PLC")
	etrade.TIN = "0012345678"
	first := publishRecord(t, pEtrade, etrade)
	require.True(t, first.Created)

	pReporter := newTestPublisher(t, "reporterjobs", Config{})
	reporter := directoryRecord("rj-1", "DISPLAY NAME")
	anchorSourceRecord(t, pReporter, reporter, first.BusinessID)

	res := publishRecord(t, pReporter, reporter)
	require.Equal(t, "updated", res.Status)

	b := mustBusiness(t, first.BusinessID)
	assert.Equal(t, "LEGAL NAME PLC", b.RegisteredName)
	require.True(t, b.TradeName.Valid)
	assert.Equal(t, "DISPLAY NAME", b.TradeName.String)
}

func TestReporterjobsAddressBeatsAddisbiz(t *testing.T) {
	pAddis := setupPublisher(t, "addisbiz")
	addis := directoryRecord("ab-1", "SAME CO")
	addis.Address = ingest.Address{Street: "OLD STREET", City: "Addis Ababa", Country: "Ethiopia"}
	first := publishRecord(t, pAddis, addis)
	require.True(t, first.Created)

	pReporter := newTestPublisher(t, "reporterjobs", Config{})
	reporter := directoryRecord("rj-1", "SAME CO")
	reporter.Address = ingest.Address{Street: "NEW STREET", City: "Addis Ababa", Country: "Ethiopia"}
	anchorSourceRecord(t, pReporter, reporter, first.BusinessID)

	res := publishRecord(t, pReporter, reporter)
	require.Equal(t, "updated", res.Status)

	b := mustBusiness(t, first.BusinessID)
	assert.Contains(t, b.Address, "NEW STREET")
	assert.NotContains(t, b.Address, "OLD STREET")
}

func TestReporterjobsWebsiteOnlyFillsGaps(t *testing.T) {
	pAddis := setupPublisher(t, "addisbiz")
	addis := directoryRecord("ab-web-1", "WEB CO")
	addis.Website = "https://old.example"
	first := publishRecord(t, pAddis, addis)
	require.True(t, first.Created)

	pReporter := newTestPublisher(t, "reporterjobs", Config{})
	reporter := directoryRecord("rj-web-1", "WEB CO")
	reporter.Website = "https://new.example"
	anchorSourceRecord(t, pReporter, reporter, first.BusinessID)

	res := publishRecord(t, pReporter, reporter)
	require.Equal(t, "updated", res.Status)

	b := mustBusiness(t, first.BusinessID)
	require.True(t, b.Website.Valid)
	assert.Equal(t, "https://old.example", b.Website.String,
		"reporterjobs is appended last for website and only fills an empty field")
}

func TestReporterjobsEmailFillsContactEmail(t *testing.T) {
	p := setupPublisher(t, "reporterjobs")
	rec := directoryRecord("rj-mail-1", "MAIL CO")
	rec.Emails = []string{"info@mailco.example"}
	res := publishRecord(t, p, rec)
	require.True(t, res.Created)

	b := mustBusiness(t, res.BusinessID)
	require.True(t, b.ContactEmail.Valid)
	assert.Equal(t, "info@mailco.example", b.ContactEmail.String)
	assert.Equal(t, false, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
		res.BusinessID, "missing_email"))
}

func TestManualEmailBeatsReporterjobs(t *testing.T) {
	pManual := setupPublisher(t, "manual")
	manual := directoryRecord("manual-mail-1", "MAIL CO")
	manual.Emails = []string{"owner@mailco.example"}
	first := publishRecord(t, pManual, manual)
	require.True(t, first.Created)

	pReporter := newTestPublisher(t, "reporterjobs", Config{})
	reporter := directoryRecord("rj-mail-1", "MAIL CO")
	reporter.Emails = []string{"info@mailco.example"}
	anchorSourceRecord(t, pReporter, reporter, first.BusinessID)

	res := publishRecord(t, pReporter, reporter)
	require.Equal(t, "updated", res.Status)

	b := mustBusiness(t, first.BusinessID)
	require.True(t, b.ContactEmail.Valid)
	assert.Equal(t, "owner@mailco.example", b.ContactEmail.String)
}

func TestPlaceholderEmailIsNotCanonical(t *testing.T) {
	p := setupPublisher(t, "reporterjobs")
	rec := directoryRecord("rj-placeholder-1", "PLACEHOLDER CO")
	rec.Emails = []string{"no-reply@domain.com", "info@real.example"}
	res := publishRecord(t, p, rec)
	require.True(t, res.Created)

	b := mustBusiness(t, res.BusinessID)
	require.True(t, b.ContactEmail.Valid)
	assert.Equal(t, "info@real.example", b.ContactEmail.String)
}

func TestPortalSupportEmailIsNotCanonical(t *testing.T) {
	p := setupPublisher(t, "reporterjobs")
	rec := directoryRecord("rj-portal-1", "PORTAL CO")
	rec.Emails = []string{"support@ethiopianreporterjobs.com"}
	res := publishRecord(t, p, rec)
	require.True(t, res.Created)

	b := mustBusiness(t, res.BusinessID)
	assert.False(t, b.ContactEmail.Valid, "the portal's own support email is never canonical")
	assert.Equal(t, true, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
		res.BusinessID, "missing_email"))

	second := directoryRecord("rj-portal-2", "PORTAL CO TWO")
	second.Emails = []string{"support@ethiopianreporterjobs.com", "info@portaltwo.example"}
	res = publishRecord(t, p, second)
	require.True(t, res.Created)
	b = mustBusiness(t, res.BusinessID)
	require.True(t, b.ContactEmail.Valid)
	assert.Equal(t, "info@portaltwo.example", b.ContactEmail.String)
}

func TestEthiojobsNameRanksBelowReporterjobsAboveAddisbiz(t *testing.T) {
	pAddis := setupPublisher(t, "addisbiz")
	addis := directoryRecord("ab-1", "OLD NAME")
	first := publishRecord(t, pAddis, addis)
	require.True(t, first.Created)

	pReporter := newTestPublisher(t, "reporterjobs", Config{})
	reporter := directoryRecord("rj-1", "REPORTER NAME")
	anchorSourceRecord(t, pReporter, reporter, first.BusinessID)
	publishRecord(t, pReporter, reporter)

	pEthio := newTestPublisher(t, "ethiojobs", Config{})
	ethio := directoryRecord("ej-1", "ETHIO NAME")
	anchorSourceRecord(t, pEthio, ethio, first.BusinessID)
	res := publishRecord(t, pEthio, ethio)
	require.Equal(t, "updated", res.Status)

	b := mustBusiness(t, first.BusinessID)
	assert.Equal(t, "REPORTER NAME", b.RegisteredName, "reporterjobs outranks ethiojobs")
	assert.Equal(t, "REPORTER NAME", b.TradeName.String)
}

func TestEthiojobsNameBeatsAddisbiz(t *testing.T) {
	pAddis := setupPublisher(t, "addisbiz")
	addis := directoryRecord("ab-2", "ADDIS NAME")
	first := publishRecord(t, pAddis, addis)

	pEthio := newTestPublisher(t, "ethiojobs", Config{})
	ethio := directoryRecord("ej-2", "ETHIO NAME")
	anchorSourceRecord(t, pEthio, ethio, first.BusinessID)
	require.Equal(t, "updated", publishRecord(t, pEthio, ethio).Status)

	b := mustBusiness(t, first.BusinessID)
	assert.Equal(t, "ETHIO NAME", b.RegisteredName)
}

func TestEthiojobsWebsiteOnlyFillsGaps(t *testing.T) {
	pAddis := setupPublisher(t, "addisbiz")
	addis := directoryRecord("ab-web", "WEB CO")
	addis.Website = "https://old.example"
	first := publishRecord(t, pAddis, addis)

	pEthio := newTestPublisher(t, "ethiojobs", Config{})
	ethio := directoryRecord("ej-web", "WEB CO")
	ethio.Website = "https://new.example"
	anchorSourceRecord(t, pEthio, ethio, first.BusinessID)
	require.Equal(t, "updated", publishRecord(t, pEthio, ethio).Status)

	assert.Equal(t, "https://old.example", mustBusiness(t, first.BusinessID).Website.String)
}

func TestEthiojobsEmailFillsButDoesNotOutrankReporterjobs(t *testing.T) {
	pReporter := setupPublisher(t, "reporterjobs")
	reporter := directoryRecord("rj-mail", "MAIL CO")
	reporter.Emails = []string{"info@mailco.example"}
	first := publishRecord(t, pReporter, reporter)

	pEthio := newTestPublisher(t, "ethiojobs", Config{})
	ethio := directoryRecord("ej-mail", "MAIL CO")
	ethio.Emails = []string{"person@mailco.example"}
	anchorSourceRecord(t, pEthio, ethio, first.BusinessID)
	require.Equal(t, "updated", publishRecord(t, pEthio, ethio).Status)

	assert.Equal(t, "info@mailco.example", mustBusiness(t, first.BusinessID).ContactEmail.String)
}

func TestEthiojobsIsDirectory(t *testing.T) {
	p := setupPublisher(t, "ethiojobs")
	res := publishRecord(t, p, directoryRecord("ej-dir", "DIRECTORY CO"))
	require.True(t, res.Created)

	assert.Equal(t, true, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
		res.BusinessID, "unverified_directory"),
		"ethiojobs rows keep the directory marker after their own publish")
}

func TestEthypIsDirectory(t *testing.T) {
	p := setupPublisher(t, "ethyp")
	res := publishRecord(t, p, directoryRecord("ey-dir", "DIRECTORY CO"))
	require.True(t, res.Created)

	assert.Equal(t, true, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
		res.BusinessID, "unverified_directory"))
	assert.Equal(t, true, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
		res.BusinessID, "missing_tin"))
}

func TestHulunemIsDirectory(t *testing.T) {
	p := setupPublisher(t, "hulunem")
	res := publishRecord(t, p, directoryRecord("hl-dir", "DIRECTORY CO"))
	require.True(t, res.Created)

	assert.Equal(t, true, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
		res.BusinessID, "unverified_directory"))
	assert.Equal(t, true, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
		res.BusinessID, "missing_tin"))
}

func TestShegerGebetaIsDirectory(t *testing.T) {
	p := setupPublisher(t, "shegergebeta")
	res := publishRecord(t, p, directoryRecord("sg-dir", "DIRECTORY CO"))
	require.True(t, res.Created)

	assert.Equal(t, true, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
		res.BusinessID, "unverified_directory"))
	assert.Equal(t, true, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
		res.BusinessID, "missing_tin"))
}

func TestHulunemWebsiteOnlyFillsGaps(t *testing.T) {
	pAddis := setupPublisher(t, "addisbiz")
	addis := directoryRecord("ab-hl-web", "WEB CO")
	addis.Website = "https://old.example"
	first := publishRecord(t, pAddis, addis)
	require.True(t, first.Created)

	pHulunem := newTestPublisher(t, "hulunem", Config{})
	hulunem := directoryRecord("hl-web", "WEB CO")
	hulunem.Website = "https://new.example"
	anchorSourceRecord(t, pHulunem, hulunem, first.BusinessID)

	require.Equal(t, "updated", publishRecord(t, pHulunem, hulunem).Status)

	b := mustBusiness(t, first.BusinessID)
	require.True(t, b.Website.Valid)
	assert.Equal(t, "https://old.example", b.Website.String,
		"hulunem is last for website and only fills an empty field")
}

func TestEthypWebsiteOnlyFillsGaps(t *testing.T) {
	pAddis := setupPublisher(t, "addisbiz")
	addis := directoryRecord("ab-ey-web", "WEB CO")
	addis.Website = "https://old.example"
	first := publishRecord(t, pAddis, addis)
	require.True(t, first.Created)

	pEthyp := newTestPublisher(t, "ethyp", Config{})
	ethyp := directoryRecord("ey-web", "WEB CO")
	ethyp.Website = "https://new.example"
	anchorSourceRecord(t, pEthyp, ethyp, first.BusinessID)

	require.Equal(t, "updated", publishRecord(t, pEthyp, ethyp).Status)

	b := mustBusiness(t, first.BusinessID)
	require.True(t, b.Website.Valid)
	assert.Equal(t, "https://old.example", b.Website.String,
		"ethyp is last for website and only fills an empty field")
}

func TestEthypAddressOnlyFillsGaps(t *testing.T) {
	pAddis := setupPublisher(t, "addisbiz")
	addis := directoryRecord("ab-ey-addr", "ADDRESS CO")
	addis.Address = ingest.Address{Street: "OLD STREET", City: "Addis Ababa", Country: "Ethiopia"}
	first := publishRecord(t, pAddis, addis)
	require.True(t, first.Created)

	pEthyp := newTestPublisher(t, "ethyp", Config{})
	ethyp := directoryRecord("ey-addr", "ADDRESS CO")
	ethyp.Address = ingest.Address{Street: "NEW STREET", City: "Addis Ababa", Country: "Ethiopia"}
	anchorSourceRecord(t, pEthyp, ethyp, first.BusinessID)

	require.Equal(t, "updated", publishRecord(t, pEthyp, ethyp).Status)

	b := mustBusiness(t, first.BusinessID)
	assert.Contains(t, b.Address, "OLD STREET")
	assert.NotContains(t, b.Address, "NEW STREET")
}

func TestEthiojobsFillsEmptyWebsite(t *testing.T) {
	pManual := setupPublisher(t, "manual")
	manual := directoryRecord("manual-web", "GAP CO")
	first := publishRecord(t, pManual, manual)
	require.True(t, first.Created)
	assert.False(t, mustBusiness(t, first.BusinessID).Website.Valid)

	pEthio := newTestPublisher(t, "ethiojobs", Config{})
	ethio := directoryRecord("ej-gap", "GAP CO")
	ethio.Website = "https://gap.example"
	anchorSourceRecord(t, pEthio, ethio, first.BusinessID)
	require.Equal(t, "updated", publishRecord(t, pEthio, ethio).Status)

	b := mustBusiness(t, first.BusinessID)
	require.True(t, b.Website.Valid)
	assert.Equal(t, "https://gap.example", b.Website.String)
}

func TestEthiojobsPortalEmailIsNotCanonical(t *testing.T) {
	p := setupPublisher(t, "ethiojobs")
	rec := directoryRecord("ej-portal", "PORTAL CO")
	rec.Emails = []string{"support@ethiojobs.net"}
	res := publishRecord(t, p, rec)
	require.True(t, res.Created)

	b := mustBusiness(t, res.BusinessID)
	assert.False(t, b.ContactEmail.Valid)
	assert.Equal(t, true, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
		res.BusinessID, "missing_email"))
}

func TestEthiojobsDirectoryPublisherSeedsFlags(t *testing.T) {
	p := setupPublisher(t, "ethiojobs")
	res := publishRecord(t, p, directoryRecord("ej-seed", "SEED CO"))
	require.True(t, res.Created)

	flags := qualityFlags(t, res.BusinessID)
	assert.Equal(t, true, flags["unverified_directory"])
	assert.Equal(t, true, flags["missing_tin"])
}

// qualityFlags returns a business's decoded JSON flags.
func qualityFlags(t *testing.T, id uuid.UUID) map[string]any {
	t.Helper()
	var raw []byte
	require.NoError(t, testPool.QueryRow(context.Background(),
		`SELECT quality_flags FROM businesses WHERE id = $1`, id).Scan(&raw))
	var flags map[string]any
	require.NoError(t, json.Unmarshal(raw, &flags))
	return flags
}
