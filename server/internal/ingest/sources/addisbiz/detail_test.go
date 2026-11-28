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

func TestDetailDropsCurrentBusinessBreadcrumb(t *testing.T) {
	a := New()
	item := ingest.WorkItem{
		Kind:  KindDetail,
		URL:   BaseURL + "/business-directory/4911-covenant-ethiopia-tours",
		Key:   "4911",
		Depth: 3,
	}
	res := parseFixture(t, a, item, "detail_breadcrumb_current.html")

	require.NotNil(t, res.Record)
	rec := res.Record
	assert.Equal(t, "Covenant Ethiopia Tours", rec.Name)
	assert.Equal(t, "Tour / Travel / Car Rental", rec.Sector,
		"the unlinked final business crumb must not shift the sector/category pair")
	assert.Equal(t, "Tour Operators", rec.Category)
	assert.Equal(t, "tour-travel-car-rental", rec.SectorSlug)
	assert.Equal(t, "tour-operators", rec.CategorySlug)
}

func TestDetailDropsLinkedCurrentBreadcrumb(t *testing.T) {
	body := []byte(`<!DOCTYPE html>
<html><body>
  <ol class="breadcrumb">
    <li><a href="https://addisbiz.com/">Home</a></li>
    <li><a href="https://addisbiz.com/business-directory/">Business Directory</a></li>
    <li><a href="https://addisbiz.com/business-directory/hospitality">Hospitality</a></li>
    <li><a href="https://addisbiz.com/business-directory/hospitality/hotels">Hotels</a></li>
    <li><a href="https://addisbiz.com/business-directory/22378-aaran-hotel">AARAN HOTEL</a></li>
  </ol>
  <h1>AARAN HOTEL</h1>
</body></html>`)

	res, err := New().Parse(detailWork(), body)
	require.NoError(t, err)
	require.NotNil(t, res.Record)
	assert.Equal(t, "Hospitality", res.Record.Sector)
	assert.Equal(t, "Hotels", res.Record.Category)
}

func TestDetailKeepsUnlinkedFinalCategory(t *testing.T) {
	body := []byte(`<!DOCTYPE html>
<html><body>
  <ol class="breadcrumb">
    <li><a href="https://addisbiz.com/">Home</a></li>
    <li><a href="https://addisbiz.com/business-directory/">Business Directory</a></li>
    <li><a href="https://addisbiz.com/business-directory/hospitality">Hospitality</a></li>
    <li><span>Hotels</span></li>
  </ol>
  <h1>AARAN HOTEL</h1>
</body></html>`)

	res, err := New().Parse(detailWork(), body)
	require.NoError(t, err)
	require.NotNil(t, res.Record)
	assert.Equal(t, "Hospitality", res.Record.Sector)
	assert.Equal(t, "Hotels", res.Record.Category,
		"an unlinked final category that is not the business name must be kept")
}

func TestDetailSplitsMultipleJSONLDPhones(t *testing.T) {
	body := []byte(`<!DOCTYPE html>
<html><head>
<script type="application/ld+json">
{
  "@context": "https://schema.org",
  "@type": "LocalBusiness",
  "name": "BEDELE BREWERY SC",
  "telephone": "+251 11 439 6378; +251 11 439 6379",
  "address": {
    "@type": "PostalAddress",
    "addressLocality": "Addis Ababa",
    "addressRegion": "Addis Ababa",
    "addressCountry": "Ethiopia"
  }
}
</script>
</head><body><h1>BEDELE BREWERY SC</h1></body></html>`)

	item := ingest.WorkItem{
		Kind:  KindDetail,
		URL:   BaseURL + "/business-directory/4911-bedele-brewery-sc",
		Key:   "4911",
		Depth: 3,
	}
	res, err := New().Parse(item, body)
	require.NoError(t, err)
	require.NotNil(t, res.Record)

	assert.Equal(t, []ingest.Phone{
		{Kind: "office", Number: "+251 11 439 6378"},
		{Kind: "office", Number: "+251 11 439 6379"},
	}, res.Record.Phones)
	for _, phone := range res.Record.Phones {
		assert.NotContains(t, phone.Number, ";", "a joined phone value must be split")
	}
}

func TestDetailDecodesHTMLEntities(t *testing.T) {
	a := New()
	res := parseFixture(t, a, detailWork(), "detail_entities.html")

	require.NotNil(t, res.Record)
	rec := res.Record
	assert.Equal(t, "Meric Media & Digitals", rec.Name)
	assert.Equal(t, "Addis Ababa & Area", rec.Address.City)
	assert.Equal(t, "Media & Advertising", rec.Sector)
	assert.Equal(t, "Digital & Marketing", rec.Category)
	assert.Equal(t, "media-advertising", rec.SectorSlug)
	assert.Equal(t, "digital-marketing", rec.CategorySlug)
}

func TestDetailDecodesDoubleEscapedNameOnce(t *testing.T) {
	body := []byte(`<!DOCTYPE html>
<html><head>
<script type="application/ld+json">
{"@context":"https://schema.org","@type":"LocalBusiness","name":"Meric Media &amp;amp; Digitals"}
</script>
</head><body><h1>Meric Media &amp;amp; Digitals</h1></body></html>`)

	res, err := New().Parse(detailWork(), body)
	require.NoError(t, err)
	require.NotNil(t, res.Record)
	assert.Equal(t, "Meric Media &amp; Digitals", res.Record.Name,
		"only one entity layer is decoded")
}

func TestDetailDoesNotDoubleDecodeDOMText(t *testing.T) {
	body := []byte(`<!DOCTYPE html>
<html><body><h1>Meric &amp;amp; Digitals</h1></body></html>`)

	res, err := New().Parse(detailWork(), body)
	require.NoError(t, err)
	require.NotNil(t, res.Record)
	assert.Equal(t, "Meric &amp; Digitals", res.Record.Name,
		"DOM text is already decoded by the HTML parser, so it is not unescaped again")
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

func TestDetailReadsAllCategoryPairs(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_multi_category.html")
	rec := res.Record

	require.Len(t, rec.Categories, 3, "duplicates across both blocks collapse")
	require.Len(t, rec.Categories[0].Path, 2)
	assert.Equal(t, ingest.Category{
		SectorLabel:   "Business & Professional Services",
		CategoryLabel: "Electro-Mechanical Works",
		SectorSlug:    "business-professional-services",
		CategorySlug:  "electro-mechanical-works",
		Path: []ingest.CategoryLink{
			{Label: "Business & Professional Services", Slug: "business-professional-services", URL: "https://addisbiz.com/business-directory/business-professional-services"},
			{Label: "Electro-Mechanical Works", Slug: "electro-mechanical-works", URL: "https://addisbiz.com/business-directory/business-professional-services/electro-mechanical-works"},
		},
	}, rec.Categories[0])
	assert.Equal(t, "construction", rec.Categories[1].SectorSlug)
	assert.Equal(t, "electro-mechanical-works", rec.Categories[1].CategorySlug,
		"the same subcategory under a second sector must survive")
	assert.Equal(t, "importers", rec.Categories[2].SectorSlug)

	assert.Equal(t, "Business & Professional Services", rec.Sector, "legacy fields use the first pair")
	assert.Equal(t, "Electro-Mechanical Works", rec.Category)
	assert.Equal(t, "business-professional-services", rec.SectorSlug)
	assert.Equal(t, "electro-mechanical-works", rec.CategorySlug)
	assert.NotContains(t, rec.Flags, "category_incomplete")
}

func TestDetailCategoryFallsBackToBreadcrumb(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_normal.html")
	require.Len(t, res.Record.Categories, 1)
	assert.Equal(t, "hospitality", res.Record.Categories[0].SectorSlug)
	assert.Equal(t, "hotels", res.Record.Categories[0].CategorySlug)
}

func TestDetailFlagsIncompleteCategory(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_malformed.html")
	assert.Contains(t, res.Record.Flags, "category_incomplete")
}

func attributesByKey(attrs []ingest.Attribute) map[string]ingest.Attribute {
	out := make(map[string]ingest.Attribute, len(attrs))
	for _, a := range attrs {
		out[a.Key] = a
	}
	return out
}

func TestDetailCapturesDescriptions(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_rich.html")
	rec := res.Record

	assert.Equal(t, "Leading HVAC supplier in Ethiopia.", rec.Descriptions.Short)
	assert.Contains(t, rec.Descriptions.Long, "We deliver cooling and air conditioning")
	assert.Contains(t, rec.Descriptions.LongHTML, "<h3>")
	assert.Contains(t, rec.Descriptions.ShortHTML, "Leading HVAC")

	byKey := attributesByKey(rec.Attributes)
	assert.Equal(t, "Leading HVAC supplier in Ethiopia.", byKey["description_short"].Value)
	html, ok := byKey["description_short"].Raw["html"].(string)
	require.True(t, ok)
	assert.Contains(t, html, "Leading HVAC")
	assert.Contains(t, byKey["description_long"].Value, "We deliver cooling")
}

func TestDetailCapturesDetailsTable(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_rich.html")
	byKey := attributesByKey(res.Record.Attributes)

	assert.Equal(t, "REVAXADDIS TRADING PLC", byKey["business_name"].Value)
	assert.Equal(t, "Private Limited Company (PLC)", byKey["business_type"].Value)
	assert.Equal(t, "10-25", byKey["employee_range"].Value)
	assert.Equal(t, "2010", byKey["establishment_year"].Value)
	assert.Equal(t, "Samson Mesfin", byKey["general_manager"].Value)
	assert.Equal(t, "Jan 21, 2026", byKey["verified_on"].Value)
	assert.Equal(t, "+251955111117", byKey["mobile_1"].Value)
	assert.Equal(t, "Nationwide", byKey["addisbiz.service-area"].Value,
		"unknown labels survive under a namespaced key")
	assert.Equal(t, "Service Area", byKey["addisbiz.service-area"].Label)
}

func TestDetailCapturesLogoAndLinks(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_rich.html")
	byKey := attributesByKey(res.Record.Attributes)

	assert.Equal(t, "https://addisbiz.com/logo.png", byKey["logo_url"].Value)
	items, ok := byKey["links"].Raw["items"].([]map[string]string)
	require.True(t, ok)
	assert.Contains(t, items, map[string]string{"kind": "website", "href": "https://revax.example", "text": "Website"})
	assert.Contains(t, items, map[string]string{"kind": "social", "href": "https://facebook.com/revax", "text": "Facebook"})
	assert.Contains(t, items, map[string]string{"kind": "mailto", "href": "mailto:sales@revax.example", "text": "Email"})
}

func TestDetailCapturesStreetAddress(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_rich.html")
	assert.Equal(t, "Bole Road, Tower 5", res.Record.Address.Street)
	assert.Equal(t, "Addis Ababa", res.Record.Address.City)
}

func TestDetailWithNoDetailsTableStillSucceeds(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_entities.html")
	require.NotNil(t, res.Record)
	assert.NotContains(t, res.Record.Flags, "invalid")
}
