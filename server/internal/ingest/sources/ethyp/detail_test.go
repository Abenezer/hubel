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
	assert.False(t, hasFlag(rec, "missing_description"))
	assert.Empty(t, rec.Flags, "capture flags are attributes, never persistent quality flags")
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
