package reporterjobs

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

const detailFixture = `<html><body>
<header>
  <a href="mailto:support@ethiopianreporterjobs.com">support@ethiopianreporterjobs.com</a>
  <a href="tel:+251116616179">+251116616179</a>
</header>
<figure class="jobsearch-jobdetail-list">
  <img src="https://www.ethiopianreporterjobs.com/wp-content/uploads/bunna.png">
  <figcaption>
    <h1>Bunna Bank</h1>
    <ul class="jobsearch-jobdetail-options">
      <li><i class="jobsearch-icon jobsearch-maps-and-flags"></i>
        Addis Ababa, Ethiopia, Wello-Sefer Garad Building 3rd and 9th floor, ET</li>
      <li><i class="jobsearch-icon jobsearch-internet"></i>
        <a href="http://www.bunnabanksc.com">http://www.bunnabanksc.com</a></li>
      <li><i class="jobsearch-icon jobsearch-mail"></i>
        <a href="mailto:besufekadsharew97@gmail.com">Email: besufekadsharew97@gmail.com</a></li>
      <li><i class="jobsearch-icon jobsearch-technology"></i>
        Telephone: +251-116-147199</li>
    </ul>
    <ul class="jobsearch-jobdetail-media">
      <li><a href="https://facebook.com/BunnaBank">Facebook</a></li>
      <li><a href="https://linkedin.com/company/bunna-bank">LinkedIn</a></li>
    </ul>
  </figcaption>
</figure>
<div class="jobsearch-services-text"><span>Posted Jobs</span><small>0</small></div>
<div class="jobsearch-services-text"><span>Viewed</span><small>2585</small></div>
<div class="jobsearch-services-text"><span>Industry</span>
  <small>Education, Academic</small><small>School / University</small></div>
<div class="jobsearch-services-text"><span>Number of Employees</span><small>101-200</small></div>
<div class="jobsearch-services-text"><span>Type of Employer</span><small>Direct Employer</small></div>
<div class="jobsearch-description">
  <p>Bunna Bank is an Ethiopian bank.</p>
  <p>Contact Information: <a href="mailto:info@bunnabanksc.com">info@bunnabanksc.com</a></p>
</div>
</body></html>`

func detailItem(key string) ingest.WorkItem {
	return ingest.WorkItem{
		Kind:  KindDetail,
		URL:   BaseURL + "/company/" + key + "/",
		Key:   key,
		Depth: 2,
	}
}

func parseDetailFixture(t *testing.T, body string) *ingest.Record {
	t.Helper()
	res, err := New().Parse(detailItem("68218-bunna-bank"), []byte(body))
	require.NoError(t, err)
	require.NotNil(t, res.Record)
	return res.Record
}

func attributeByKey(rec *ingest.Record, key string) *ingest.Attribute {
	for i := range rec.Attributes {
		if rec.Attributes[i].Key == key {
			return &rec.Attributes[i]
		}
	}
	return nil
}

func capturedFlags(t *testing.T, rec *ingest.Record) []string {
	t.Helper()
	attr := attributeByKey(rec, "capture_flags")
	require.NotNil(t, attr, "capture_flags attribute")
	var flags []string
	require.NoError(t, json.Unmarshal([]byte(attr.Value), &flags))
	return flags
}

func TestParseDetailCapturesCompanyProfile(t *testing.T) {
	rec := parseDetailFixture(t, detailFixture)

	assert.Equal(t, "Bunna Bank", rec.Name)
	assert.Equal(t, "68218-bunna-bank", rec.SourceKey)
	assert.Equal(t, "company", rec.Kind)
	assert.Equal(t, BaseURL+"/company/68218-bunna-bank/", rec.SourceURL)
	assert.Equal(t, ingest.Address{
		Street:  "Wello-Sefer Garad Building 3rd and 9th floor",
		City:    "Addis Ababa",
		Country: "Ethiopia",
	}, rec.Address)
	assert.Equal(t, "http://www.bunnabanksc.com", rec.Website)
	assert.Equal(t, []ingest.Phone{{Kind: "office", Number: "+251-116-147199"}}, rec.Phones)
	assert.Equal(t, []string{"besufekadsharew97@gmail.com", "info@bunnabanksc.com"}, rec.Emails)
	assert.Equal(t, "Education, Academic", rec.Sector)
	assert.Equal(t, "Education, Academic", rec.Category)
	assert.Equal(t, "education-academic", rec.SectorSlug)
	assert.Equal(t, "education-academic", rec.CategorySlug)
	require.Len(t, rec.Categories, 2)
	assert.Equal(t, "Education, Academic", rec.Categories[0].SectorLabel)
	assert.Equal(t, "School / University", rec.Categories[1].SectorLabel)
	assert.Equal(t, "school-university", rec.Categories[1].CategorySlug)
	assert.Contains(t, rec.Descriptions.Long, "Ethiopian bank")
	assert.Contains(t, rec.Descriptions.LongHTML, "<p>")
	assert.Empty(t, rec.Flags, "publisher owns canonical flags")
	assert.NotContains(t, rec.Descriptions.Long, "support@ethiopianreporterjobs.com")
	assert.NotContains(t, fmt.Sprint(rec.Phones), "251116616179")
	assert.NotContains(t, fmt.Sprint(rec.Raw), "Viewed")
	assert.NotContains(t, fmt.Sprint(rec.Raw), "Posted Jobs")

	expected := map[string]string{
		"business_name":     "Bunna Bank",
		"website":           "http://www.bunnabanksc.com",
		"employee_range":    "101-200",
		"employer_type":     "Direct Employer",
		"address_raw":       "Addis Ababa, Ethiopia, Wello-Sefer Garad Building 3rd and 9th floor, ET",
		"email":             "besufekadsharew97@gmail.com",
		"email_2":           "info@bunnabanksc.com",
		"industry":          "Education, Academic",
		"industry_2":        "School / University",
		"source_profile_id": "68218",
	}
	for key, want := range expected {
		attr := attributeByKey(rec, key)
		require.NotNil(t, attr, "attribute %s", key)
		assert.Equal(t, want, attr.Value, "attribute %s", key)
	}

	logo := attributeByKey(rec, "logo_url")
	require.NotNil(t, logo)
	assert.Equal(t, "https://www.ethiopianreporterjobs.com/wp-content/uploads/bunna.png", logo.Value)

	description := attributeByKey(rec, "description_long")
	require.NotNil(t, description)
	assert.Contains(t, description.Value, "Ethiopian bank")
	assert.Contains(t, description.Raw["html"], "<p>")

	telephone := attributeByKey(rec, "telephone")
	require.NotNil(t, telephone)
	assert.Contains(t, telephone.Value, "+251-116-147199")

	links := attributeByKey(rec, "links")
	require.NotNil(t, links)
	items, ok := links.Raw["items"].([]map[string]string)
	require.True(t, ok, "links raw items")
	assert.True(t, hasLink(items, "social", "https://facebook.com/BunnaBank"), "facebook social link")
	assert.True(t, hasLink(items, "website", "http://www.bunnabanksc.com"), "website link")

	assert.Empty(t, capturedFlags(t, rec))
}

func hasLink(items []map[string]string, kind, href string) bool {
	for _, item := range items {
		if item["kind"] == kind && item["href"] == href {
			return true
		}
	}
	return false
}

func TestParseDetailFlagsPlaceholderLogo(t *testing.T) {
	body := strings.Replace(detailFixture,
		"https://www.ethiopianreporterjobs.com/wp-content/uploads/bunna.png",
		"https://www.ethiopianreporterjobs.com/wp-content/uploads/bb-1.png", 1)
	rec := parseDetailFixture(t, body)
	assert.Contains(t, capturedFlags(t, rec), "placeholder_logo")
}

func TestParseDetailFlagsMissingAndForeignData(t *testing.T) {
	body := `<figure class="jobsearch-jobdetail-list">
	  <h1>Foreign Co</h1>
	  <ul class="jobsearch-jobdetail-options">
	    <li><i class="jobsearch-maps-and-flags"></i> Dubai, United Arab Emirates, ET</li>
	  </ul>
	</figure>`
	rec := parseDetailFixture(t, body)
	assert.Equal(t, "Foreign Co", rec.Name)
	assert.Equal(t, ingest.Address{Street: "Dubai, United Arab Emirates"}, rec.Address)
	assert.Empty(t, rec.Emails)
	assert.Empty(t, rec.Phones)
	assert.Empty(t, rec.Categories)
	flags := capturedFlags(t, rec)
	assert.Contains(t, flags, "missing_description")
	assert.Contains(t, flags, "outside_ethiopia")
	assert.Contains(t, flags, "industry_missing")
}

func TestParseDetailEmptyNameIsStillReturned(t *testing.T) {
	res, err := New().Parse(detailItem("no-name"), []byte(`<html><body><p>nothing here</p></body></html>`))
	require.NoError(t, err)
	require.NotNil(t, res.Record)
	assert.Empty(t, res.Record.Name)
	assert.Equal(t, "no-name", res.Record.SourceKey)
}

func TestParseDetailIgnoresVolatileCounters(t *testing.T) {
	first := parseDetailFixture(t, detailFixture)
	changed := strings.NewReplacer(
		"<small>0</small>", "<small>37</small>",
		"<small>2585</small>", "<small>99999</small>",
	).Replace(detailFixture)
	second := parseDetailFixture(t, changed)

	firstPayload, err := json.Marshal(first)
	require.NoError(t, err)
	secondPayload, err := json.Marshal(second)
	require.NoError(t, err)
	assert.Equal(t, string(firstPayload), string(secondPayload),
		"posted-job and view counters must not change the hashed record")
}

func TestParseDetailFallsBackToPageHeading(t *testing.T) {
	body := `<html><body>
	<figure class="jobsearch-jobdetail-list">
	  <ul class="jobsearch-jobdetail-options">
	    <li><i class="jobsearch-icon jobsearch-maps-and-flags"></i> Addis Ababa, Ethiopia</li>
	  </ul>
	</figure>
	<h1>Fallback Co</h1>
	</body></html>`
	rec := parseDetailFixture(t, body)
	assert.Equal(t, "Fallback Co", rec.Name)
}

func TestParseDetailReadsBareTechnologyPhone(t *testing.T) {
	body := strings.Replace(detailFixture, "Telephone: +251-116-147199", "+251-116-147199", 1)
	rec := parseDetailFixture(t, body)
	assert.Equal(t, []ingest.Phone{{Kind: "office", Number: "+251-116-147199"}}, rec.Phones)
}
