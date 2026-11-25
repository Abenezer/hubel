package publish

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func TestLegacyContactPhoneSurvivesDirectoryLinkAndRaisesConflict(t *testing.T) {
	p := setupPublisherConfig(t, "addisbiz", Config{AutoLink: 0.60, Review: 0.50})
	ctx := context.Background()

	var manualID pgtype.UUID
	require.NoError(t, testPool.QueryRow(ctx, `
		INSERT INTO businesses (
			tin, registered_name, trade_name, business_type, operational_status, registration_date,
			address, contact_phone, website, data_source, quality_flags, normalized_name
		) VALUES (
			NULL, 'AARAN HOTEL', 'AARAN HOTEL', 'other', 'unknown', NULL,
			'Addis Ababa, Ethiopia', '+251 911 111 111', 'https://aaranhotel.example',
			'manual', '{}'::jsonb, 'aaran hotel'
		) RETURNING id`).Scan(&manualID))
	require.True(t, manualID.Valid)

	rec := directoryRecord("legacy-phone-1", "AARAN HOTEL")
	rec.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251922222222"}}
	rec.Website = "https://aaranhotel.example"

	res := publishRecord(t, p, rec)
	require.True(t, res.Linked)
	assert.Equal(t, uuid.UUID(manualID.Bytes), res.BusinessID)

	assert.Equal(t, 1, scalarInt(t, `
		SELECT count(*) FROM business_phones
		WHERE business_id = $1 AND source = 'manual' AND kind = 'other'
		  AND number = '+251 911 111 111' AND normalized = '251911111111'`, res.BusinessID))
	assert.Equal(t, "+251922222222", scalarString(t,
		`SELECT contact_phone FROM businesses WHERE id = $1`, res.BusinessID),
		"the freshly observed source phone is the recomputed display number")

	var candidateValue, chosenValue []byte
	var candidateSource, chosenSource, rule, status string
	require.NoError(t, testPool.QueryRow(ctx, `
		SELECT candidate_value, candidate_source, chosen_value, chosen_source, rule, status
		FROM business_conflicts
		WHERE business_id = $1 AND field = 'contact_phone' AND rule = 'legacy_phone'
		ORDER BY id DESC LIMIT 1`, res.BusinessID).
		Scan(&candidateValue, &candidateSource, &chosenValue, &chosenSource, &rule, &status))
	assert.Equal(t, "+251 911 111 111", jsonText(t, candidateValue))
	assert.Equal(t, "manual", candidateSource)
	assert.Equal(t, "+251922222222", jsonText(t, chosenValue))
	assert.Equal(t, "addisbiz", chosenSource)
	assert.Equal(t, "open", status)
}

func TestDirectoryPhoneChangeDoesNotRaiseLegacyConflict(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	rec := directoryRecord("phone-change-1", "AARAN HOTEL")
	rec.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	first := publishRecord(t, p, rec)
	require.True(t, first.Created)

	rec.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251922345678"}}
	second := publishRecord(t, p, rec)
	require.Equal(t, "updated", second.Status)

	assert.Equal(t, 0, scalarInt(t, `
		SELECT count(*) FROM business_conflicts
		WHERE business_id = $1 AND field = 'contact_phone' AND rule = 'legacy_phone'`,
		first.BusinessID),
		"a source replacing its own phone is not a legacy-data conflict")
}

func TestEtradeEnrichmentRefreshesQualityFlags(t *testing.T) {
	pDirectory := setupPublisher(t, "addisbiz")

	directory := directoryRecord("flags-dir-1", "AARAN HOTEL")
	directory.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	directory.Website = "https://aaranhotel.example"
	first := publishRecord(t, pDirectory, directory)
	require.True(t, first.Created)

	flags := qualityFlagsOf(t, first.BusinessID)
	assert.Equal(t, true, flags["missing_tin"])
	assert.NotContains(t, flags, "missing_phone")
	assert.NotContains(t, flags, "missing_website")
	assert.Equal(t, true, flags["unverified_directory"])

	pEtrade := newTestPublisher(t, "etrade", Config{})
	etrade := etradeRecord("et-flags-1", "AARAN HOTEL")
	etrade.TIN = "0012345678"
	etrade.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	etrade.Website = "https://aaranhotel.example"
	etrade.Extras = map[string]any{
		"registration_date":  "2020-04-15",
		"operational_status": "active",
		"business_type":      "private_limited_company",
	}

	res := publishRecord(t, pEtrade, etrade)
	require.True(t, res.Linked)
	assert.Equal(t, first.BusinessID, res.BusinessID)

	b := mustBusiness(t, res.BusinessID)
	require.True(t, b.Tin.Valid)
	flags = qualityFlagsOf(t, res.BusinessID)
	assert.NotContains(t, flags, "missing_tin", "an enriched directory row must lose missing_tin")
	assert.NotContains(t, flags, "unverified_directory", "an etrade link removes the unverified marker")
	assert.NotContains(t, flags, "missing_phone")
	assert.NotContains(t, flags, "missing_website")
}

func TestDroppingOnlyPhoneClearsContactPhone(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	first := publishRecord(t, p, func() *ingest.Record {
		rec := directoryRecord("flags-drop-phone", "AARAN HOTEL")
		rec.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
		return rec
	}())
	require.True(t, first.Created)
	assert.Equal(t, "+251911234567", scalarString(t,
		`SELECT contact_phone FROM businesses WHERE id = $1`, first.BusinessID))

	second := directoryRecord("flags-drop-phone", "AARAN HOTEL")
	res := publishRecord(t, p, second)
	require.Equal(t, "updated", res.Status)

	var contact *string
	require.NoError(t, testPool.QueryRow(context.Background(),
		`SELECT contact_phone FROM businesses WHERE id = $1`, first.BusinessID).Scan(&contact))
	assert.Nil(t, contact, "a withdrawn last phone must not leave a stale display number")
	assert.Equal(t, 0, scalarInt(t, `
		SELECT count(*) FROM business_phones WHERE business_id = $1`, first.BusinessID))
	assert.Equal(t, 0, scalarInt(t, `
		SELECT count(*) FROM business_field_provenance
		WHERE business_id = $1 AND field = 'contact_phone'`, first.BusinessID))

	flags := qualityFlagsOf(t, first.BusinessID)
	assert.Equal(t, true, flags["missing_phone"])
}

func TestWithdrawnDirectoryWebsiteIsCleared(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	first := publishRecord(t, p, func() *ingest.Record {
		rec := directoryRecord("flags-drop-website", "AARAN HOTEL")
		rec.Website = "https://aaranhotel.example"
		return rec
	}())
	require.True(t, first.Created)
	assert.Equal(t, "https://aaranhotel.example", scalarString(t,
		`SELECT website FROM businesses WHERE id = $1`, first.BusinessID))

	second := directoryRecord("flags-drop-website", "AARAN HOTEL")
	res := publishRecord(t, p, second)
	require.Equal(t, "updated", res.Status)

	var website *string
	require.NoError(t, testPool.QueryRow(context.Background(),
		`SELECT website FROM businesses WHERE id = $1`, first.BusinessID).Scan(&website))
	assert.Nil(t, website, "the source that owns website withdrew it")
	assert.Equal(t, 0, scalarInt(t, `
		SELECT count(*) FROM business_field_provenance
		WHERE business_id = $1 AND field = 'website'`, first.BusinessID))

	flags := qualityFlagsOf(t, first.BusinessID)
	assert.Equal(t, true, flags["missing_website"])
}

func qualityFlagsOf(t *testing.T, businessID uuid.UUID) map[string]any {
	t.Helper()
	b := mustBusiness(t, businessID)
	flags := make(map[string]any)
	require.NoError(t, json.Unmarshal(b.QualityFlags, &flags))
	return flags
}
