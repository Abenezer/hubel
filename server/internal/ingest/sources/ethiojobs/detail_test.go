package ethiojobs

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

const wantName = "RTI International"

func detailItem(slug string) ingest.WorkItem {
	return ingest.WorkItem{Kind: KindDetail, URL: BaseURL + "/companies/" + slug, Key: slug, Depth: 1}
}

func readFixture(t *testing.T) []byte {
	t.Helper()
	body, err := os.ReadFile("testdata/company.html")
	require.NoError(t, err)
	return body
}

func parseFixture(t *testing.T) *ingest.Record {
	t.Helper()
	res, err := New().Parse(detailItem("rti-international"), readFixture(t))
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

func attributeValue(t *testing.T, rec *ingest.Record, key string) string {
	t.Helper()
	attr := attributeByKey(rec, key)
	require.NotNil(t, attr, "attribute %s", key)
	return attr.Value
}

func hasFlag(t *testing.T, rec *ingest.Record, name string) bool {
	t.Helper()
	attr := attributeByKey(rec, "capture_flags")
	require.NotNil(t, attr, "capture_flags attribute")
	var flags []string
	require.NoError(t, json.Unmarshal([]byte(attr.Value), &flags))
	for _, flag := range flags {
		if flag == name {
			return true
		}
	}
	return false
}

// withCompanyField rewrites one key on every company copy inside the page's
// __NEXT_DATA__, leaving the rest of the document intact. The hydration state
// carries a second copy, so mutating only one would make tests flaky.
func withCompanyField(t *testing.T, key, rawJSON string) []byte {
	t.Helper()
	return withCompanyFieldOn(t, string(readFixture(t)), key, rawJSON)
}

// withCompanyFieldOn is withCompanyField against an already-modified page.
func withCompanyFieldOn(t *testing.T, body, key, rawJSON string) []byte {
	t.Helper()
	const open = `<script id="__NEXT_DATA__" type="application/json">`
	start := indexOf(body, open)
	require.GreaterOrEqual(t, start, 0, "fixture must keep the next data script")
	start += len(open)
	end := indexOf(body[start:], "</script>")
	require.GreaterOrEqual(t, end, 0)

	var doc map[string]any
	require.NoError(t, json.Unmarshal([]byte(body[start:start+end]), &doc))

	var value any
	require.NoError(t, json.Unmarshal([]byte(rawJSON), &value))

	var apply func(node any)
	apply = func(node any) {
		switch typed := node.(type) {
		case map[string]any:
			if _, ok := typed["listings_id"]; ok {
				typed[key] = value
			}
			for _, child := range typed {
				apply(child)
			}
		case []any:
			for _, child := range typed {
				apply(child)
			}
		}
	}
	apply(doc)

	payload, err := json.Marshal(doc)
	require.NoError(t, err)
	return []byte(body[:start] + string(payload) + body[start+end:])
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}

func TestParseDetailCapturesStructuredProfile(t *testing.T) {
	rec := parseFixture(t)

	assert.Equal(t, wantName, rec.Name)
	assert.Equal(t, "rti-international", rec.SourceKey)
	assert.Equal(t, "company", rec.Kind)
	assert.Equal(t, BaseURL+"/companies/rti-international", rec.SourceURL)
	assert.Equal(t, "bteka@rti.org", rec.Emails[0])
	assert.Equal(t, "https://www.rti.org/idg", rec.Website)
	assert.Empty(t, rec.Phones)
	assert.Equal(t, "International Development", attributeValue(t, rec, "industry"))
	assert.Equal(t, "Development", attributeValue(t, rec, "sector"))
	assert.Contains(t, rec.Descriptions.Long, "research institutes")
	assert.Contains(t, rec.Descriptions.LongHTML, "<p>")
	assert.Empty(t, rec.Flags, "publisher owns canonical flags")
}

func TestParseDetailAttributesUseStableIDs(t *testing.T) {
	rec := parseFixture(t)
	assert.Equal(t, "3ae22eccbf", attributeValue(t, rec, "source_profile_id"))
	assert.Equal(t, "RTI International", attributeValue(t, rec, "name_legal"))
	assert.NotEmpty(t, attributeValue(t, rec, "logo_url"))
}

func TestParseDetailPayloadIsStable(t *testing.T) {
	first, err := json.Marshal(parseFixture(t))
	require.NoError(t, err)

	// Change every volatile value the page publishes.
	changed := string(readFixture(t))
	changed = replaceOnce(changed, `"active_jobs_count":3`, `"active_jobs_count":17`)
	changed = replaceOnce(changed, `"job_view_count":`, `"job_view_count":9`)
	changed = replaceOnce(changed, `"applications_count":`, `"applications_count":9`)
	changed = replaceOnce(changed, `"id":"eyJpdiI6`, `"id":"eyJpdiI6X`)

	res, err := New().Parse(detailItem("rti-international"), []byte(changed))
	require.NoError(t, err)
	second, err := json.Marshal(res.Record)
	require.NoError(t, err)

	assert.Equal(t, string(first), string(second),
		"counters and encrypted ids must not change the hashed record")
}

func replaceOnce(s, old, new string) string {
	i := indexOf(s, old)
	if i < 0 {
		return s
	}
	return s[:i] + new + s[i+len(old):]
}

func TestParseDetailToleratesContactShapes(t *testing.T) {
	// contacts arrives as {phone,email}, as ["phone","..."], or as [].
	for _, shape := range []string{
		`{"phone":"251114668027","email":"info@example.org"}`,
		`["phone","251114668027"]`,
		`[]`,
	} {
		body := withCompanyField(t, "contacts", shape)
		res, err := New().Parse(detailItem("shape"), body)
		require.NoError(t, err, shape)
		require.NotNil(t, res.Record, shape)
	}
}

func TestTinStaysAnAttribute(t *testing.T) {
	body := withCompanyField(t, "social", `{"tinNumber":"0001796424"}`)
	res, err := New().Parse(detailItem("tin"), body)
	require.NoError(t, err)
	assert.Empty(t, res.Record.TIN, "a directory TIN is never canonical")
	assert.Equal(t, "0001796424", attributeValue(t, res.Record, "tin"))
}

func TestParseDetailFallsBackToRenderedHTML(t *testing.T) {
	body, err := os.ReadFile("testdata/company_no_next_data.html")
	require.NoError(t, err)
	res, err := New().Parse(detailItem("rti-international"), body)
	require.NoError(t, err)
	require.NotNil(t, res.Record)

	assert.Equal(t, wantName, res.Record.Name)
	assert.Equal(t, "International Development", attributeValue(t, res.Record, "industry"))
	assert.NotEmpty(t, attributeValue(t, res.Record, "logo_url"))
	assert.Contains(t, res.Record.Descriptions.Long, "research institutes")
	assert.False(t, hasFlag(t, res.Record, "missing_description"))
	assert.False(t, hasFlag(t, res.Record, "industry_missing"))
}

func TestParseDetailGarbagePayloadStillYieldsRecord(t *testing.T) {
	body := replaceOnce(string(readFixture(t)), `type="application/json"`, `type="x"`)
	body = strings.Replace(body, `</script>`, ``, 1) // unparseable
	res, err := New().Parse(detailItem("broken"), []byte(body))
	require.NoError(t, err)
	require.NotNil(t, res.Record)
	assert.Equal(t, "broken", res.Record.SourceKey)
	assert.NotEmpty(t, res.Record.Name)
}

func TestPortalContactsAreExcluded(t *testing.T) {
	body := withCompanyField(t, "phone", `"0116198020"`)
	res, err := New().Parse(detailItem("portal"), body)
	require.NoError(t, err)
	assert.NotContains(t, fmt.Sprint(res.Record.Phones), "0116198020")
	assert.NotContains(t, fmt.Sprint(res.Record.Emails), "support@ethiojobs.net")
}

func TestFlagsForEmptyProfile(t *testing.T) {
	body := `<figure><h1 class="heading1">Bare Co</h1></figure>`
	body += `<script id="__NEXT_DATA__" type="application/json">` +
		`{"props":{"pageProps":{"company":{"name":"Bare Co","listings_id":"abc",` +
		`"description":"","phone":null,"email":null,"website":null,"industry":null}}}}` +
		`</script>`
	res, err := New().Parse(detailItem("bare"), []byte(body))
	require.NoError(t, err)
	rec := res.Record
	assert.Equal(t, "Bare Co", rec.Name)
	assert.True(t, hasFlag(t, rec, "missing_description"))
	assert.True(t, hasFlag(t, rec, "industry_missing"))
	assert.Empty(t, rec.Categories)
	assert.Nil(t, attributeByKey(rec, "last_job_posted_at"))
	assert.False(t, hasFlag(t, rec, "description_from_job"))
}

func TestWebsiteFallsBackToSocialCompanyURL(t *testing.T) {
	body := withCompanyField(t, "website", `""`)
	body = withCompanyFieldOn(t, string(body), "social", `{"companyUrl":"www.fhi360.example"}`)
	res, err := New().Parse(detailItem("social-site"), body)
	require.NoError(t, err)
	assert.Equal(t, "https://www.fhi360.example", res.Record.Website)
}

func TestTinFromPairArraySocial(t *testing.T) {
	body := withCompanyField(t, "social", `["tinNumber","0001796424"]`)
	res, err := New().Parse(detailItem("social-tin"), body)
	require.NoError(t, err)
	assert.Equal(t, "0001796424", attributeValue(t, res.Record, "tin"))
}

func TestSocialObjectBecomesLinks(t *testing.T) {
	body := withCompanyField(t, "social", `{"Facebook":"https://facebook.com/acme","LinkedIn":"https://linkedin.com/company/acme"}`)
	res, err := New().Parse(detailItem("social-links"), body)
	require.NoError(t, err)

	links := attributeByKey(res.Record, "links")
	require.NotNil(t, links)
	items, ok := links.Raw["items"].([]map[string]string)
	require.True(t, ok)
	assert.Len(t, items, 2)
}

func TestPayloadInsideArrayIsStillFound(t *testing.T) {
	body := `<html><body><h1 class="heading1">Fallback Co</h1>`
	body += `<script id="__NEXT_DATA__" type="application/json">` +
		`{"props":{"pageProps":{"wrapper":{"items":[{"name":"Array Co","listings_id":"arr-1",` +
		`"email":"jobs@array.example","website":null,"industry":null}]}}}}` +
		`</script></body></html>`
	res, err := New().Parse(detailItem("array-co"), []byte(body))
	require.NoError(t, err)
	assert.Equal(t, "Array Co", res.Record.Name)
	assert.Equal(t, []string{"jobs@array.example"}, res.Record.Emails)
}

func TestDescriptionFallsBackToLatestJob(t *testing.T) {
	body, err := os.ReadFile("testdata/company_no_description.html")
	require.NoError(t, err)
	res, err := New().Parse(detailItem("ghion-gas-plc"), body)
	require.NoError(t, err)
	rec := res.Record

	assert.Contains(t, rec.Descriptions.Long, "Role: Gas filling operator")
	assert.Contains(t, rec.Descriptions.LongHTML, "<p>")
	assert.True(t, hasFlag(t, rec, "description_from_job"))
	assert.False(t, hasFlag(t, rec, "missing_description"))

	assert.Equal(t, "job", attributeValue(t, rec, "description_source"))
	assert.Equal(t, "Gas filling operator", attributeValue(t, rec, "job_title"))
	assert.Equal(t, "aMjG7MSmkz-gas-filling-operator", attributeValue(t, rec, "job_slug"))
	assert.Equal(t, "2026-11-08T01:31:18Z", attributeValue(t, rec, "job_published_at"))
	assert.Equal(t, "2026-11-08T01:31:18Z", attributeValue(t, rec, "last_job_posted_at"))
	assert.Equal(t, "Gas filling operator", attributeValue(t, rec, "latest_job_title"))
}

func TestCompanyDescriptionWinsOverJob(t *testing.T) {
	rec := parseFixture(t) // RTI: has a description and one job
	assert.Contains(t, rec.Descriptions.Long, "research institutes")
	assert.Nil(t, attributeByKey(rec, "description_source"))
	assert.False(t, hasFlag(t, rec, "description_from_job"))
	assert.Equal(t, "2026-11-26T13:52:10Z", attributeValue(t, rec, "last_job_posted_at"))
}

func TestJobSelectionToleratesBadDates(t *testing.T) {
	body := withCompanyField(t, "description", `""`)
	body = withCompanyFieldOn(t, string(body), "active_jobs", `[
		{"title":"No date","description":"<p>no date text</p>","date_published":null},
		{"title":"Bad date","description":"<p>bad date text</p>","date_published":"not-a-date"},
		{"title":"Good date","description":"<p>good date text</p>","date_published":"2026-01-02T03:04:05.000000Z"}
	]`)
	res, err := New().Parse(detailItem("bad-dates"), body)
	require.NoError(t, err)
	assert.Equal(t, "job", attributeValue(t, res.Record, "description_source"))
	assert.Equal(t, "Good date", attributeValue(t, res.Record, "job_title"))
	assert.Equal(t, "2026-01-02T03:04:05Z", attributeValue(t, res.Record, "last_job_posted_at"))
	assert.Contains(t, res.Record.Descriptions.Long, "good date text")
}

func TestFallbackPayloadIsStableAcrossCounters(t *testing.T) {
	body, err := os.ReadFile("testdata/company_no_description.html")
	require.NoError(t, err)
	first, err := New().Parse(detailItem("ghion-gas-plc"), body)
	require.NoError(t, err)
	firstJSON, err := json.Marshal(first.Record)
	require.NoError(t, err)

	changed := replaceOnce(string(body), `"job_view_count":1504`, `"job_view_count":999999`)
	changed = replaceOnce(changed, `"active_jobs_count":7`, `"active_jobs_count":70`)
	second, err := New().Parse(detailItem("ghion-gas-plc"), []byte(changed))
	require.NoError(t, err)
	secondJSON, err := json.Marshal(second.Record)
	require.NoError(t, err)

	assert.Equal(t, string(firstJSON), string(secondJSON))
}
