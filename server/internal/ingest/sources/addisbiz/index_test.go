package addisbiz

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func fixtureBody(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return body
}

func parseFixture(t *testing.T, a *Adapter, item ingest.WorkItem, name string) ingest.Result {
	t.Helper()
	res, err := a.Parse(item, fixtureBody(t, name))
	require.NoError(t, err)
	return res
}

func itemsOfKind(res ingest.Result, kind string) []ingest.WorkItem {
	var items []ingest.WorkItem
	for _, item := range res.Next {
		if item.Kind == kind {
			items = append(items, item)
		}
	}
	return items
}

func workKeys(items []ingest.WorkItem) []string {
	keys := make([]string, 0, len(items))
	for _, item := range items {
		keys = append(keys, item.Key)
	}
	return keys
}

func rootWork() ingest.WorkItem {
	return ingest.WorkItem{
		Kind:     "index",
		URL:      BaseURL + DirectoryPath + "/",
		Key:      "root",
		Depth:    0,
		Priority: 0,
	}
}

func TestClassifyDirectoryURLs(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		kind string
		key  string
		ok   bool
	}{
		{"root", "https://addisbiz.com/business-directory/", KindIndex, "/business-directory", true},
		{"sector", "https://addisbiz.com/business-directory/hospitality", KindIndex, "/business-directory/hospitality", true},
		{"subcategory", "https://addisbiz.com/business-directory/hospitality/hotels", KindIndex, "/business-directory/hospitality/hotels", true},
		{"page", "https://addisbiz.com/business-directory/hospitality/hotels?page=2", KindIndex, "/business-directory/hospitality/hotels?page=2", true},
		{"detail", "https://addisbiz.com/business-directory/22378-aaran-hotel", KindDetail, "22378", true},
		{"banner", "https://addisbiz.com/business-directory/bannerclick/3/ps/5", "", "", false},
		{"register", "https://addisbiz.com/business-directory/register-your-business", "", "", false},
		{"off host", "https://example.com/business-directory/hospitality", "", "", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse(tc.raw)
			require.NoError(t, err)
			kind, key, ok := classify(u)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.kind, kind)
			assert.Equal(t, tc.key, key)
		})
	}
}

func TestSeedsRoot(t *testing.T) {
	a := New()

	assert.Equal(t, "addisbiz", a.Name())
	require.Len(t, a.Seeds(), 1)
	assert.Equal(t, ingest.WorkItem{
		Kind:     "index",
		URL:      "https://addisbiz.com/business-directory/",
		Key:      "root",
		Depth:    0,
		Priority: 0,
	}, a.Seeds()[0])
}

func TestRootYieldsSectorItems(t *testing.T) {
	a := New()
	res := parseFixture(t, a, rootWork(), "root.html")

	sectors := itemsOfKind(res, "index")
	require.Len(t, sectors, 4)
	assert.ElementsMatch(t, []string{
		"/business-directory/advertising-promotion",
		"/business-directory/agriculture",
		"/business-directory/hospitality",
		"/business-directory/information-technology",
	}, workKeys(sectors))

	for _, sector := range sectors {
		assert.Equal(t, 1, sector.Depth)
		assert.Equal(t, 0, sector.Priority)
		assert.Equal(t, BaseURL+sector.Key, sector.URL)

		// Navigation, filters, the register path, banners and details must not
		// be mistaken for sectors.
		assert.NotContains(t, sector.URL, "register-your-business")
		assert.NotContains(t, sector.URL, "bannerclick")
		assert.NotContains(t, sector.URL, "?")
		assert.NotContains(t, sector.URL, "-hotel")
	}
}

func TestRootEnqueuesFeaturedDetails(t *testing.T) {
	a := New()
	res := parseFixture(t, a, rootWork(), "root.html")

	details := itemsOfKind(res, "detail")
	require.Len(t, details, 2)
	assert.ElementsMatch(t, []string{"22378", "48562"}, workKeys(details))

	for _, detail := range details {
		assert.Equal(t, 1, detail.Depth)
		assert.Equal(t, 0, detail.Priority)
		assert.Contains(t, detail.URL, BaseURL+DirectoryPath+"/")
	}

	assert.Equal(t, BaseURL+"/business-directory/22378-aaran-hotel", details[0].URL)
	assert.Nil(t, res.Record)
}

func TestSectorYieldsSubcategoryItems(t *testing.T) {
	a := New()
	item := ingest.WorkItem{
		Kind:  "index",
		URL:   BaseURL + "/business-directory/hospitality",
		Key:   "/business-directory/hospitality",
		Depth: 1,
	}
	res := parseFixture(t, a, item, "sector.html")

	subcategories := itemsOfKind(res, "index")
	require.Len(t, subcategories, 3)
	assert.ElementsMatch(t, []string{
		"/business-directory/hospitality/cafes",
		"/business-directory/hospitality/hotels",
		"/business-directory/hospitality/restaurants",
	}, workKeys(subcategories))

	for _, subcategory := range subcategories {
		assert.Equal(t, 2, subcategory.Depth)
		assert.Equal(t, BaseURL+subcategory.Key, subcategory.URL)
		assert.NotContains(t, subcategory.URL, "?")
	}

	// A sector page lists businesses, but only its subcategories are queued at
	// this depth.
	assert.Empty(t, itemsOfKind(res, "detail"))
	assert.NotContains(t, workKeys(subcategories), "/business-directory/register-your-business")
	assert.NotContains(t, workKeys(subcategories), "/business-directory/hospitality")
}

func TestSubcategoryYieldsDetailsAndPagination(t *testing.T) {
	a := New()
	item := ingest.WorkItem{
		Kind:  "index",
		URL:   BaseURL + "/business-directory/hospitality/hotels?page=2",
		Key:   "/business-directory/hospitality/hotels?page=2",
		Depth: 2,
	}
	res := parseFixture(t, a, item, "subcategory.html")

	details := itemsOfKind(res, "detail")
	require.Len(t, details, 2, "duplicate detail links and off-host links must not add work")
	assert.ElementsMatch(t, []string{"22378", "17373"}, workKeys(details))
	for _, detail := range details {
		assert.Equal(t, 3, detail.Depth)
		assert.Contains(t, detail.URL, BaseURL+DirectoryPath+"/")
	}

	pages := itemsOfKind(res, "index")
	require.Len(t, pages, 2, "page 1, max+1, and off-host pagination must be ignored")
	assert.ElementsMatch(t, []string{
		"/business-directory/hospitality/hotels?page=2",
		"/business-directory/hospitality/hotels?page=3",
	}, workKeys(pages))
	for _, page := range pages {
		assert.Equal(t, 3, page.Depth)
		assert.Equal(t, BaseURL+page.Key, page.URL)
	}

	assert.Equal(t, BaseURL+"/business-directory/22378-aaran-hotel", details[0].URL)
	assert.Nil(t, res.Record)
}

func TestDuplicateLinksAreDedupedWithinResult(t *testing.T) {
	a := New()
	body := []byte(`<!DOCTYPE html>
<html><body>
  <a href="/business-directory/hospitality">Hospitality</a>
  <a href="https://addisbiz.com/business-directory/hospitality">Hospitality again</a>
  <a href="/business-directory/22378-aaran-hotel">AARAN HOTEL</a>
  <a href="https://addisbiz.com/business-directory/22378-aaran-hotel/">AARAN HOTEL again</a>
</body></html>`)

	res, err := a.Parse(rootWork(), body)
	require.NoError(t, err)
	require.Len(t, res.Next, 2)
	assert.ElementsMatch(t, []string{
		"/business-directory/hospitality",
		"22378",
	}, workKeys(res.Next))
}

func TestMalformedHTMLDoesNotPanic(t *testing.T) {
	a := New()
	body := []byte(`<html><body><div><a href="https://addisbiz.com/business-directory/hospitality">Hospitality<a href=`)

	var (
		res ingest.Result
		err error
	)
	require.NotPanics(t, func() {
		res, err = a.Parse(rootWork(), body)
	})
	require.NoError(t, err)
	assert.NotNil(t, res)
}
