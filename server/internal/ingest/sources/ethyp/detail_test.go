package ethyp

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func parseFixture(t *testing.T, fixture, key string) *ingest.Record {
	t.Helper()
	res, err := NewWithBase(BaseURL).Parse(ingest.WorkItem{
		Kind:  KindDetail,
		URL:   BaseURL + "/company/" + key + "/profile",
		Key:   key,
		Depth: 3,
	}, readFixture(t, fixture))
	require.NoError(t, err)
	require.NotNil(t, res.Record)
	return res.Record
}

func attributeValue(rec *ingest.Record, key string) string {
	for _, attribute := range rec.Attributes {
		if attribute.Key == key {
			return attribute.Value
		}
	}
	return ""
}

func hasFlag(rec *ingest.Record, flag string) bool {
	for _, attribute := range rec.Attributes {
		if attribute.Key != "capture_flags" {
			continue
		}
		for _, candidate := range strings.Split(attribute.Value, ", ") {
			if candidate == flag {
				return true
			}
		}
	}
	return false
}

func hasPhoneKind(rec *ingest.Record, kind string) bool {
	for _, phone := range rec.Phones {
		if phone.Kind == kind {
			return true
		}
	}
	return false
}

func TestParseDetailReadsJSONLDAndHTML(t *testing.T) {
	rec := parseFixture(t, "company_kalema.html", "365904")
	assert.Equal(t, "Kalema Hotel", rec.Name)
	assert.Equal(t, "Infront of Shire Bus Station", rec.Address.Street)
	assert.Equal(t, "Axum", rec.Address.City)
	assert.Equal(t, "Ethiopia", rec.Address.Country)
	assert.Empty(t, rec.Emails, "the site publishes no public email")
	assert.True(t, hasPhoneKind(rec, "office"))
	assert.True(t, hasPhoneKind(rec, "mobile"))
	assert.Equal(t, "https://kalemahotel.com/", rec.Website)
	assert.Contains(t, rec.Descriptions.Long, "Kalema hotel located")
	require.Len(t, rec.Categories, 1)
	assert.Equal(t, "hotels", rec.Categories[0].CategorySlug)
	assert.Equal(t, "hospitality", rec.Categories[0].SectorSlug)
	assert.Equal(t, "365904", attributeValue(rec, "source_profile_id"))
	assert.Equal(t, "Mr Abrhaley Teklay", attributeValue(rec, "contact_person"))
	assert.Equal(t, "2007", attributeValue(rec, "establishment_year"))
	assert.Equal(t, "11-15", attributeValue(rec, "employees"))
	assert.Equal(t, "19", attributeValue(rec, "years_in_business"))
	assert.NotEmpty(t, attributeValue(rec, "geo"))
	assert.Equal(t, "+19", rec.Raw["years_in_business"])
	assert.False(t, hasFlag(rec, "missing_description"))
	assert.Empty(t, rec.Flags, "capture flags are attributes, never persistent quality flags")
}

func TestParseDetailMergesPartialJSONLDAddressWithHTML(t *testing.T) {
	body := []byte(`<html><head>
<script type="application/ld+json">{"@type":"LocalBusiness","name":"Partial Co","address":{"addressLocality":"Axum","addressCountry":"ET"}}</script>
</head><body><div id="company_item">
<div class="info"><div class="label">Address</div><div class="text location"><div id="company_address">1 Full Street, Axum, Ethiopia</div></div></div>
</div></body></html>`)
	res, err := NewWithBase(BaseURL).Parse(ingest.WorkItem{Kind: KindDetail, URL: BaseURL + "/company/9/partial", Key: "9"}, body)
	require.NoError(t, err)
	assert.Equal(t, "1 Full Street", res.Record.Address.Street,
		"a JSON-LD address without a street must not suppress the HTML street")
	assert.Equal(t, "Axum", res.Record.Address.City)
	assert.Equal(t, "Ethiopia", res.Record.Address.Country)
}

func TestParseDetailKeepsUnmappedCategoryAsIndustryAttribute(t *testing.T) {
	body := []byte(`<html><body><div id="company_item">
<div class="info"><div class="label">Company name</div><div class="text" id="company_name">Unmapped Co</div></div>
<div class="info"><div class="label">Listed in categories</div><div class="tags"><a href="/category/Not_Real" class="profile_category">Not Real</a></div></div>
</div></body></html>`)
	res, err := NewWithBase(BaseURL).Parse(ingest.WorkItem{Kind: KindDetail, URL: BaseURL + "/company/8/unmapped", Key: "8"}, body)
	require.NoError(t, err)
	assert.Empty(t, res.Record.Categories)
	assert.True(t, hasFlag(res.Record, "sector_unmapped"))
	assert.Equal(t, "Not Real", attributeValue(res.Record, "industry"))
	assert.Equal(t, []string{"Not Real"}, res.Record.Raw["industry"])
}

func TestParseDetailDoesNotPublishPlaceholderLogo(t *testing.T) {
	body := []byte(`<html><head><link rel="preload" as="image" href="/img/def/yp.webp"></head>
<body><div id="company_item"><div class="info"><div class="label">Company name</div><div class="text" id="company_name">No Logo Co</div></div></div></body></html>`)
	res, err := NewWithBase(BaseURL).Parse(ingest.WorkItem{Kind: KindDetail, URL: BaseURL + "/company/7/nologo", Key: "7"}, body)
	require.NoError(t, err)
	assert.Empty(t, attributeValue(res.Record, "logo_url"))
	assert.Empty(t, res.Record.Raw["logo"])
	assert.True(t, hasFlag(res.Record, "placeholder_logo"))
}

func TestParseDetailFlagsEveryMissingField(t *testing.T) {
	body := []byte(`<html><body><div id="company_item">
<div class="info"><div class="label">Company name</div><div class="text" id="company_name">Only Name Co</div></div>
</div></body></html>`)
	res, err := NewWithBase(BaseURL).Parse(ingest.WorkItem{Kind: KindDetail, URL: BaseURL + "/company/6/minimal", Key: "6"}, body)
	require.NoError(t, err)
	for _, flag := range []string{"missing_description", "missing_address", "missing_website", "no_categories", "placeholder_logo"} {
		assert.True(t, hasFlag(res.Record, flag), flag)
	}
	assert.False(t, hasFlag(res.Record, "invalid_name"))
}

func TestParseDetailRawIgnoresReviewCounterChanges(t *testing.T) {
	a := NewWithBase(BaseURL)
	item := ingest.WorkItem{Kind: KindDetail, URL: BaseURL + "/company/365904/Kalema_Hotel", Key: "365904"}
	first, err := a.Parse(item, readFixture(t, "company_kalema.html"))
	require.NoError(t, err)
	changed := bytes.ReplaceAll(readFixture(t, "company_kalema.html"), []byte("0 Reviews"), []byte("99 Reviews"))
	second, err := a.Parse(item, changed)
	require.NoError(t, err)
	assert.Equal(t, first.Record.Raw, second.Record.Raw)
}

func TestParseDetailAddsRoleLabelledFaxAndDecodesRedir(t *testing.T) {
	rec := parseFixture(t, "company_hilton.html", "363900")
	require.True(t, hasPhoneKind(rec, "fax"))
	assert.Equal(t, "https://www.hilton.com/en/hotels/addhitw-hilton-addis-ababa/", rec.Website)
	assert.Equal(t, "Hilton Worldwide", attributeValue(rec, "contact_person"))
	assert.NotEmpty(t, attributeValue(rec, "working_hours"))
}

func TestParseDetailFallsBackToHTMLWithoutJSONLD(t *testing.T) {
	rec := parseFixture(t, "company_no_jsonld.html", "365904")
	assert.Equal(t, "Kalema Hotel", rec.Name)
	assert.Equal(t, "Axum", rec.Address.City)
	assert.True(t, hasPhoneKind(rec, "mobile"))
	assert.Equal(t, "https://kalemahotel.com/", rec.Website)
}

func TestParseDetailFlagsMissingDescriptionAndInvalidName(t *testing.T) {
	rec := parseFixture(t, "company_no_description.html", "365904")
	assert.True(t, hasFlag(rec, "missing_description"))
	assert.Empty(t, rec.Flags, "capture flags stay attributes so quality flags can clear")

	minimal := []byte(`<html><body><div id="company_item"></div></body></html>`)
	res, err := NewWithBase(BaseURL).Parse(ingest.WorkItem{Kind: KindDetail, URL: BaseURL + "/company/1/x", Key: "1"}, minimal)
	require.NoError(t, err)
	assert.True(t, hasFlag(res.Record, "invalid_name"))
}

func TestParseDetailRawPayloadIsStableAndExcludesCounters(t *testing.T) {
	a := NewWithBase(BaseURL)
	item := ingest.WorkItem{Kind: KindDetail, URL: BaseURL + "/company/365904/Kalema_Hotel", Key: "365904"}
	first, err := a.Parse(item, readFixture(t, "company_kalema.html"))
	require.NoError(t, err)
	second, err := a.Parse(item, readFixture(t, "company_kalema.html"))
	require.NoError(t, err)
	assert.Equal(t, first.Record.Raw, second.Record.Raw)

	raw, err := json.Marshal(first.Record.Raw)
	require.NoError(t, err)
	for _, forbidden := range []string{"review", "photo", "product", "last_update", "registered_with"} {
		assert.NotContains(t, strings.ToLower(string(raw)), forbidden)
	}
}

func TestDetailNameFallsBackToHeadingWithoutJSONLDOrNameBlock(t *testing.T) {
	body := bytes.ReplaceAll(readFixture(t, "company_no_jsonld.html"), []byte(`id="company_name">Kalema Hotel<`), []byte(`id="company_name"><`))
	res, err := NewWithBase(BaseURL).Parse(ingest.WorkItem{Kind: KindDetail, URL: BaseURL + "/company/365904/Kalema_Hotel", Key: "365904"}, body)
	require.NoError(t, err)
	assert.Equal(t, "Kalema Hotel", res.Record.Name)
}
