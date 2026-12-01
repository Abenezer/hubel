package hulunem

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func parseDetailFixture(t *testing.T, fixture, key string) *ingest.Record {
	t.Helper()
	item := ingest.WorkItem{
		Kind:  KindDetail,
		URL:   BaseURL + "/place/" + key + "/",
		Key:   key,
		Depth: 3,
	}
	res, err := NewWithBase(BaseURL).Parse(item, readFixture(t, fixture))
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

func TestParseDetailReadsJSONLDAndHTML(t *testing.T) {
	rec := parseDetailFixture(t, "company_hotel.html", "ethiopia/addis-ababa/addis-ababa/ethiopian-skylight-hotel")

	assert.Equal(t, "Ethiopian Skylight Hotel", rec.Name)
	assert.Equal(t, recordKind, rec.Kind)
	assert.Equal(t, "ethiopia/addis-ababa/addis-ababa/ethiopian-skylight-hotel", rec.SourceKey)
	assert.Equal(t, "Africa Avenue / Bole Road", rec.Address.Street)
	assert.Equal(t, "Addis Ababa", rec.Address.City)
	assert.Equal(t, "Addis Ababa", rec.Address.Region)
	assert.Equal(t, "Ethiopia", rec.Address.Country)
	assert.Empty(t, rec.Phones, "contact details are intentionally not collected")
	assert.Empty(t, rec.Emails, "contact details are intentionally not collected")
	assert.Empty(t, rec.Website, "the site only exposes the site via a disallowed API redirect")

	assert.Contains(t, rec.Descriptions.Long, "unparalleled hospitality")
	assert.NotEmpty(t, rec.Descriptions.LongHTML)

	require.Len(t, rec.Categories, 1)
	assert.Equal(t, "hotels", rec.Categories[0].CategorySlug)
	assert.Equal(t, "Hotels", rec.Categories[0].CategoryLabel)
	assert.Equal(t, "hospitality", rec.Categories[0].SectorSlug)
	assert.Equal(t, "Hospitality", rec.Categories[0].SectorLabel)
	assert.Equal(t, "hospitality", rec.SectorSlug)
	assert.Equal(t, "hotels", rec.CategorySlug)

	assert.Equal(t, "Hotel", attributeValue(rec, "business_type"))
	assert.Equal(t, "7919", attributeValue(rec, "source_profile_id"))
	assert.Equal(t, "Free Parking, Wi-Fi, Wheelchair accessible", attributeValue(rec, "amenities"))
	assert.Equal(t, "Family-friendly, Reservations", attributeValue(rec, "services"))
	assert.Equal(t, "Monday: Open 24 hours; Tuesday: Open 24 hours", attributeValue(rec, "opening_hours"))
	assert.Equal(t, "$$$$", attributeValue(rec, "price_range"))
	assert.Equal(t, "4.6", attributeValue(rec, "rating"))
	assert.Equal(t, "5", attributeValue(rec, "rating_count"))
	assert.Equal(t, "#4 of 369 hotels in Addis Ababa", attributeValue(rec, "rank"))
	assert.Equal(t, "2024-10-29", attributeValue(rec, "last_updated"))
	assert.Equal(t, "8.988,38.79", attributeValue(rec, "geo"))
	assert.Equal(t, "https://hulunem.com/wp-content/uploads/2024/12/skylight4.jpg?v=wm2", attributeValue(rec, "logo_url"))

	assert.Empty(t, rec.Flags, "a complete profile carries no gap flags")
}

func TestParseDetailFallsBackToHTMLWithoutJSONLD(t *testing.T) {
	rec := parseDetailFixture(t, "company_no_jsonld.html", "ethiopia/tigray/aksum/kalema-hotel")

	assert.Equal(t, "Kalema Hotel", rec.Name)
	assert.Equal(t, "Infront of Shire Bus Station", rec.Address.Street)
	assert.Equal(t, "Aksum", rec.Address.City)
	assert.Contains(t, rec.Descriptions.Long, "centre of Aksum")
	require.Len(t, rec.Categories, 1)
	assert.Equal(t, "hotels", rec.Categories[0].CategorySlug)
	assert.Equal(t, "hospitality", rec.Categories[0].SectorSlug)
	assert.Empty(t, attributeValue(rec, "business_type"))
	assert.Equal(t, "Wi-Fi", attributeValue(rec, "amenities"))
}

func TestParseDetailDropsStreetThatRepeatsCity(t *testing.T) {
	rec := parseDetailFixture(t, "company_bank.html", "ethiopia/addis-ababa/addis-ababa/awash-bank")

	assert.Equal(t, "Bole Road", rec.Address.Street)
	assert.Equal(t, "Addis Ababa", rec.Address.City)
	require.Len(t, rec.Categories, 1)
	assert.Equal(t, "business-professional-services", rec.Categories[0].SectorSlug)
	assert.Equal(t, "BankOrCreditUnion", attributeValue(rec, "business_type"))
}

func TestParseDetailFlagsMissingFields(t *testing.T) {
	rec := parseDetailFixture(t, "company_minimal.html", "ethiopia/addis-ababa/addis-ababa/mystery")
	assert.True(t, hasFlag(rec, "missing_description"))
	assert.True(t, hasFlag(rec, "missing_address"))
	assert.True(t, hasFlag(rec, "no_categories"))
	assert.True(t, hasFlag(rec, "missing_logo"))
	assert.False(t, hasFlag(rec, "invalid_name"))

	minimal := []byte(`<html><body><div class="lp-main"></div></body></html>`)
	res, err := NewWithBase(BaseURL).Parse(ingest.WorkItem{
		Kind: KindDetail,
		URL:  BaseURL + "/place/ethiopia/addis-ababa/addis-ababa/x/",
		Key:  "ethiopia/addis-ababa/addis-ababa/x",
	}, minimal)
	require.NoError(t, err)
	assert.True(t, hasFlag(res.Record, "invalid_name"))
}

func TestParseDetailRawIsStableAndExcludesVolatileFields(t *testing.T) {
	a := NewWithBase(BaseURL)
	item := ingest.WorkItem{
		Kind: KindDetail,
		URL:  BaseURL + "/place/ethiopia/addis-ababa/addis-ababa/ethiopian-skylight-hotel/",
		Key:  "ethiopia/addis-ababa/addis-ababa/ethiopian-skylight-hotel",
	}
	first, err := a.Parse(item, readFixture(t, "company_hotel.html"))
	require.NoError(t, err)
	second, err := a.Parse(item, readFixture(t, "company_hotel.html"))
	require.NoError(t, err)
	assert.Equal(t, first.Record.Raw, second.Record.Raw)

	raw, err := json.Marshal(first.Record.Raw)
	require.NoError(t, err)
	for _, volatile := range []string{"review", "photo", `"rating"`, "rating_count", "last_update"} {
		assert.NotContains(t, string(raw), volatile)
	}
}
