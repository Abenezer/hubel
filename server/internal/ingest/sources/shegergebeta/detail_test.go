package shegergebeta

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func parseDetailFixture(t *testing.T, fixture string, id int64) *ingest.Record {
	t.Helper()
	item := ingest.WorkItem{
		Kind:  KindDetail,
		URL:   New().detailURL(placeTypes[0], id),
		Key:   "8784",
		Depth: 1,
	}
	result, err := NewWithBases(BaseURL, APIURL).Parse(item, readFixture(t, fixture))
	require.NoError(t, err)
	require.NotNil(t, result.Record)
	return result.Record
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
	for _, candidate := range strings.Split(attributeValue(rec, "capture_flags"), ", ") {
		if candidate == flag {
			return true
		}
	}
	return false
}

func TestParseDetailReadsEveryPublishedField(t *testing.T) {
	rec := parseDetailFixture(t, "place_restaurant.json", 8784)

	assert.Equal(t, "Pickles Burger", rec.Name)
	assert.Equal(t, recordKind, rec.Kind)
	assert.Equal(t, "8784", rec.SourceKey)
	assert.Equal(t, "https://shegergebeta.com/restaurants/8784", rec.SourceURL)

	assert.Equal(t, "Gazebo Square", rec.Address.Street)
	assert.Equal(t, "Addis Ababa", rec.Address.City)
	assert.Equal(t, "Bole", rec.Address.Region)
	assert.Equal(t, "Ethiopia", rec.Address.Country)

	require.Len(t, rec.Phones, 2)
	assert.Equal(t, ingest.Phone{Kind: "mobile", Number: "912100210"}, rec.Phones[0])
	assert.Equal(t, ingest.Phone{Kind: "mobile", Number: "998636465"}, rec.Phones[1])
	assert.Equal(t, []string{"Picklesburger@gmail.com"}, rec.Emails)
	assert.Empty(t, rec.Website, "the fixture publishes an empty website")

	assert.Contains(t, rec.Descriptions.Long, "juicy burgers")
	assert.Contains(t, rec.Descriptions.LongHTML, "<p>")

	require.Len(t, rec.Categories, 1)
	assert.Equal(t, "restaurants", rec.Categories[0].CategorySlug)
	assert.Equal(t, "Restaurants", rec.Categories[0].CategoryLabel)
	assert.Equal(t, "food-beverages", rec.Categories[0].SectorSlug)
	assert.Equal(t, "food-beverages", rec.SectorSlug)
	assert.Equal(t, "restaurants", rec.CategorySlug)

	assert.Equal(t, "Restaurants", attributeValue(rec, "business_type"))
	assert.Equal(t, "8784", attributeValue(rec, "source_profile_id"))
	assert.Equal(t, "Gazebo Square, Addis Ababa, Bole, Ethiopia", attributeValue(rec, "address"))
	assert.Equal(t, "Addis & Around", attributeValue(rec, "listing_category"))
	assert.Equal(t, "Bike Parking, Casual, Classy, Delivery", attributeValue(rec, "amenities"))
	assert.Equal(t, "Burger Spot, Lunch Spot, Casual Dining, Dinner Spot, Sandwich Shop", attributeValue(rec, "tags"))
	assert.Equal(t, "Family friendly, Lunch, Indoor Seating, Expat friendly", attributeValue(rec, "ambiances"))
	assert.Contains(t, attributeValue(rec, "social_media"), "Instagram: https://www.instagram.com/picklesburgeraddis")
	assert.Equal(t, "Monday: 09:30-22:00; Tuesday: 09:30-22:00; Wednesday: 09:30-22:00; Thursday: 09:30-22:00; Friday: 09:30-22:00; Saturday: 09:30-22:00; Sunday: 09:30-22:00", attributeValue(rec, "opening_hours"))
	assert.Equal(t, "589 - 650 ETB", attributeValue(rec, "price_range"))
	assert.Equal(t, "4.0", attributeValue(rec, "rating"))
	assert.Equal(t, "1", attributeValue(rec, "rating_count"))
	assert.Equal(t, "0", attributeValue(rec, "likes"))
	assert.Equal(t, "716", attributeValue(rec, "view_count"))
	assert.Equal(t, "9.000331007023961,38.765842580859754", attributeValue(rec, "geo"))
	assert.Equal(t, "https://cdn.hahu.jobs/public/sheger-gebeta/225476fb-1233-4572-b50e-2becf08890d2.png", attributeValue(rec, "logo_url"))
	assert.Equal(t, "9", attributeValue(rec, "photo_count"))
	assert.Equal(t, "4", attributeValue(rec, "menu_count"))
	assert.Empty(t, attributeValue(rec, "takeout"), "false takeout is omitted")

	menus, ok := rec.Raw["menus"].([]map[string]any)
	require.True(t, ok)
	require.Len(t, menus, 4)
	assert.Equal(t, "Double Caramelized Burger", menus[0]["title"])
	assert.Equal(t, "Burger", menus[0]["category"])
	assert.Equal(t, "650", menus[0]["price"])

	assert.Empty(t, rec.Flags, "a complete profile carries no gap flags")
}

func TestParseDetailFlagsMissingFields(t *testing.T) {
	body := []byte(`{"data":{"placesByPk":{"id":1,"name":"","type":"MYSTERY","status":"ACTIVE"}}}`)
	result, err := New().Parse(ingest.WorkItem{Kind: KindDetail, Key: "1", URL: "https://shegergebeta.com/x/1"}, body)
	require.NoError(t, err)
	require.NotNil(t, result.Record)
	rec := result.Record

	assert.True(t, hasFlag(rec, "invalid_name"))
	assert.True(t, hasFlag(rec, "missing_description"))
	assert.True(t, hasFlag(rec, "missing_address"))
	assert.True(t, hasFlag(rec, "missing_contact"))
	assert.True(t, hasFlag(rec, "no_categories"))
	assert.True(t, hasFlag(rec, "sector_unmapped"))
	assert.True(t, hasFlag(rec, "missing_logo"))
	assert.Empty(t, rec.Categories)
}

func TestContactPhoneKindHandlesPublishedPrefixes(t *testing.T) {
	assert.Equal(t, "mobile", contactPhoneKind("912100210"))
	assert.Equal(t, "mobile", contactPhoneKind("0912100210"))
	assert.Equal(t, "mobile", contactPhoneKind("+251912100210"))
	assert.Equal(t, "office", contactPhoneKind("0111551234"))
	assert.Equal(t, "office", contactPhoneKind(""))
}

func TestParseDetailHandlesDeletedPlace(t *testing.T) {
	result, err := New().Parse(
		ingest.WorkItem{Kind: KindDetail, Key: "1", URL: "https://shegergebeta.com/x/1"},
		[]byte(`{"data":{"placesByPk":null}}`),
	)
	require.NoError(t, err)
	assert.Nil(t, result.Record)
}

func TestParseDetailReportsGraphQLErrors(t *testing.T) {
	_, err := New().Parse(
		ingest.WorkItem{Kind: KindDetail, Key: "1", URL: "https://shegergebeta.com/x/1"},
		[]byte(`{"errors":[{"message":"boom"}]}`),
	)
	require.ErrorIs(t, err, ingest.ErrPermanent)
	assert.Contains(t, err.Error(), "boom")
}

func TestParseDetailRawIsStableAndExcludesVolatileFields(t *testing.T) {
	a := NewWithBases(BaseURL, APIURL)
	item := ingest.WorkItem{Kind: KindDetail, Key: "8784", URL: "https://shegergebeta.com/restaurants/8784"}
	fixture := readFixture(t, "place_restaurant.json")

	first, err := a.Parse(item, fixture)
	require.NoError(t, err)
	second, err := a.Parse(item, fixture)
	require.NoError(t, err)
	assert.Equal(t, first.Record.Raw, second.Record.Raw)

	raw, err := json.Marshal(first.Record.Raw)
	require.NoError(t, err)
	for _, volatile := range []string{`"rating"`, "rating_count", "view_count", "sumLikes", `"avgRating"`} {
		assert.NotContains(t, string(raw), volatile)
	}
}
