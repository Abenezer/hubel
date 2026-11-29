package ethiojobs

import (
	"encoding/json"
	"os"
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
	body := string(readFixture(t))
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
