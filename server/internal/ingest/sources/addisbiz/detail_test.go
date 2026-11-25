package addisbiz

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func detailWork() ingest.WorkItem {
	return ingest.WorkItem{
		Kind:     KindDetail,
		URL:      BaseURL + "/business-directory/22378-aaran-hotel",
		Key:      "22378",
		Depth:    3,
		Priority: 0,
	}
}

func TestDetailBuildsRecordFromJSONLD(t *testing.T) {
	a := New()
	res := parseFixture(t, a, detailWork(), "detail_normal.html")

	require.NotNil(t, res.Record)
	assert.Empty(t, res.Next, "a detail page only ever yields one record")

	rec := res.Record
	assert.Equal(t, "22378", rec.SourceKey)
	assert.Equal(t, "listing", rec.Kind)
	assert.Equal(t, detailWork().URL, rec.SourceURL)
	assert.Equal(t, "AARAN HOTEL", rec.Name)
	assert.Equal(t, []ingest.Phone{
		{Kind: "mobile", Number: "+251915741674"},
		{Kind: "office", Number: "+251116392240"},
		{Kind: "fax", Number: "+251116392240"},
	}, rec.Phones)
	assert.Equal(t, ingest.Address{
		City:    "Addis Ababa",
		Region:  "Addis Ababa",
		Country: "Ethiopia",
	}, rec.Address)
	assert.Equal(t, "https://aaranhotel.example/", rec.Website)
	assert.Equal(t, "Hospitality", rec.Sector)
	assert.Equal(t, "Hotels", rec.Category)
	assert.Equal(t, "hospitality", rec.SectorSlug)
	assert.Equal(t, "hotels", rec.CategorySlug)
	assert.Equal(t, []string{"unverified_directory", "missing_tin"}, rec.Flags)

	jsonld, ok := rec.Raw["jsonld"].(map[string]any)
	require.True(t, ok, "Raw must keep the LocalBusiness JSON-LD object")
	assert.Equal(t, "AARAN HOTEL", jsonld["name"])

	phoneLines, ok := rec.Raw["phones"].([]string)
	require.True(t, ok, "Raw must keep the visible phone labels")
	assert.ElementsMatch(t, []string{
		"Mobile: +251915741674",
		"Telephone: +251116392240",
		"Fax: +251116392240",
	}, phoneLines)

	crumbs, ok := rec.Raw["breadcrumbs"].([]string)
	require.True(t, ok, "Raw must keep the breadcrumb labels")
	assert.Equal(t, []string{"Hospitality", "Hotels"}, crumbs)
	assert.Equal(t, "https://aaranhotel.example/", rec.Raw["website"])
}

func TestDetailFallsBackWhenJSONLDMissing(t *testing.T) {
	a := New()
	res := parseFixture(t, a, detailWork(), "detail_no_jsonld.html")

	require.NotNil(t, res.Record)
	rec := res.Record
	assert.Equal(t, "ADEA HOTEL", rec.Name, "the h1 is the fallback name and whitespace is collapsed")
	require.Len(t, rec.Phones, 2)
	assert.Equal(t, ingest.Phone{Kind: "mobile", Number: "0911 223 344"}, rec.Phones[0])
	assert.Equal(t, ingest.Phone{Kind: "office", Number: "+251 11 112 23 44"}, rec.Phones[1])

	assert.Contains(t, rec.Flags, "jsonld_missing")
	assert.Contains(t, rec.Flags, "missing_address")
	assert.Contains(t, rec.Flags, "missing_website")
	assert.NotContains(t, rec.Flags, "invalid")
	assert.Equal(t, "Hospitality", rec.Sector)
	assert.Equal(t, "Hotels", rec.Category)
	assert.Equal(t, "hospitality", rec.SectorSlug)
	assert.Equal(t, "hotels", rec.CategorySlug)
}

func TestDetailReadsWebsiteAnchor(t *testing.T) {
	a := New()
	res := parseFixture(t, a, detailWork(), "detail_website.html")

	require.NotNil(t, res.Record)
	rec := res.Record
	assert.Equal(t, "https://aaranhotel.example", rec.Website,
		"javascript/mailto anchors must be rejected and the external contact link used instead")
	assert.Equal(t, "https://aaranhotel.example", rec.Raw["website"])
	assert.NotContains(t, rec.Flags, "missing_website")
}

func TestDetailWithNoPhoneSetsFlag(t *testing.T) {
	a := New()
	res := parseFixture(t, a, detailWork(), "detail_no_phone.html")

	require.NotNil(t, res.Record)
	rec := res.Record
	assert.Empty(t, rec.Phones)
	assert.Contains(t, rec.Flags, "missing_phone")
	assert.NotContains(t, rec.Flags, "invalid")
}

func TestTruncatedCardPhoneIsNeverUsed(t *testing.T) {
	a := New()
	res := parseFixture(t, a, detailWork(), "detail_no_phone.html")

	require.NotNil(t, res.Record)
	assert.Empty(t, res.Record.Phones)
	assert.Contains(t, res.Record.Flags, "missing_phone")
	for _, phone := range res.Record.Phones {
		assert.NotContains(t, phone.Number, "...")
	}

	lines, _ := res.Record.Raw["phones"].([]string)
	for _, line := range lines {
		assert.NotContains(t, line, "...")
	}
}

func TestVisiblePhonesDropsTruncatedValues(t *testing.T) {
	phones, lines := visiblePhones(`Mobile: +25111433...
Telephone: +25191122…
Fax: +251116392240`)

	assert.Equal(t, []ingest.Phone{{Kind: "fax", Number: "+251116392240"}}, phones)
	assert.Equal(t, []string{"Fax: +251116392240"}, lines)
}

func TestDetailWithNoNameIsInvalid(t *testing.T) {
	a := New()
	res := parseFixture(t, a, detailWork(), "detail_malformed.html")

	require.NotNil(t, res.Record, "a structurally valid page still yields a record")
	rec := res.Record
	assert.Empty(t, rec.Name)
	assert.Contains(t, rec.Flags, "invalid")
	assert.Contains(t, rec.Flags, "jsonld_missing")
	assert.Equal(t, "22378", rec.SourceKey)
	assert.Equal(t, detailWork().URL, rec.SourceURL)
	assert.Equal(t, "listing", rec.Kind)
}
