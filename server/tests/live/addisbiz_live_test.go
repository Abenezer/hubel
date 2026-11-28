//go:build live

package live

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/sources/addisbiz"
)

const (
	liveUserAgent  = "HubelBot/1.0 (+https://hubel.example/bot)"
	liveMaxRequest = 4
	liveMaxBody    = 8 << 20
)

// TestAddisBizLivePages is a manual, opt-in smoke test against the public
// AddisBiz directory. It is build-tagged so it never runs in CI, and it makes
// at most four requests with honest identification and at least one second
// between request starts. It reads pages only: no database, no writes.
func TestAddisBizLivePages(t *testing.T) {
	if os.Getenv("ADDISBIZ_LIVE") != "1" {
		t.Skip("set ADDISBIZ_LIVE=1 to run")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	client := &http.Client{
		Timeout: 30 * time.Second,
		// A redirect would be an extra, unthrottled request, so surface it as
		// the non-200 failure instead of following it.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	requests := 0
	fetch := func(rawURL string) []byte {
		t.Helper()
		require.Less(t, requests, liveMaxRequest, "live smoke is limited to %d requests", liveMaxRequest)
		if requests > 0 {
			// Start-to-start spacing: the previous response plus this wait
			// keeps consecutive requests at least one second apart.
			time.Sleep(time.Second)
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		require.NoError(t, err, "build request for %s", rawURL)
		req.Header.Set("User-Agent", liveUserAgent)
		req.Header.Set("Accept", "text/html,application/xhtml+xml")

		requests++
		resp, err := client.Do(req)
		require.NoError(t, err, "GET %s", rawURL)
		defer resp.Body.Close()

		require.Equal(t, http.StatusOK, resp.StatusCode, "GET %s", rawURL)
		body, err := io.ReadAll(io.LimitReader(resp.Body, liveMaxBody))
		require.NoError(t, err, "read %s", rawURL)
		return body
	}

	a := addisbiz.New()

	// 1. The directory root must expose sector pages.
	seeds := a.Seeds()
	require.Len(t, seeds, 1, "the adapter has exactly one seed")
	root := seeds[0]
	require.Equal(t, addisbiz.BaseURL+addisbiz.DirectoryPath+"/", root.URL)

	rootResult, err := a.Parse(root, fetch(root.URL))
	require.NoError(t, err, "parse directory root")
	sectors := itemsOfKind(rootResult, addisbiz.KindIndex)
	require.NotEmpty(t, sectors, "the root must yield sector index items")
	for _, sector := range sectors {
		assert.NotEmpty(t, sector.Key, "sector item key")
		assert.NotEmpty(t, sector.URL, "sector item url")
	}

	// 2. A subcategory page must yield business detail items.
	hotels := ingest.WorkItem{
		Kind:  addisbiz.KindIndex,
		URL:   addisbiz.BaseURL + "/business-directory/hospitality/hotels?page=1",
		Key:   "/business-directory/hospitality/hotels?page=1",
		Depth: 2,
	}
	hotelsResult, err := a.Parse(hotels, fetch(hotels.URL))
	require.NoError(t, err, "parse hotels page")
	details := itemsOfKind(hotelsResult, addisbiz.KindDetail)
	require.NotEmpty(t, details, "the hotels page must yield detail items")
	for _, detail := range details {
		assert.NotEmpty(t, detail.Key, "detail item key")
		assert.NotEmpty(t, detail.URL, "detail item url")
	}

	// 3. A detail page must yield a named record and never a truncated phone.
	detail := ingest.WorkItem{
		Kind:  addisbiz.KindDetail,
		URL:   addisbiz.BaseURL + "/business-directory/22378-aaran-hotel",
		Key:   "22378",
		Depth: 3,
	}
	detailResult, err := a.Parse(detail, fetch(detail.URL))
	require.NoError(t, err, "parse detail page")
	require.NotNil(t, detailResult.Record, "a detail page must yield one record")
	assert.Empty(t, detailResult.Next, "a detail page yields no follow-up work")

	rec := detailResult.Record
	assert.NotEmpty(t, strings.TrimSpace(rec.Name), "the detail record must have a name")
	require.NotEmpty(t, rec.Phones, "this known listing must still yield at least one phone")
	for _, phone := range rec.Phones {
		assert.NotContains(t, phone.Number, "...", "truncated phone must never be recorded")
		assert.NotContains(t, phone.Number, "…", "truncated phone must never be recorded")
		assert.NotEmpty(t, strings.TrimSpace(phone.Number), "phone number must not be empty")
	}
	require.NotEmpty(t, rec.Categories, "a detail page must yield at least one category pair")
	require.NotEmpty(t, rec.Attributes, "a detail page must yield captured attributes")

	// 4. A paid multi-category listing must keep every published pair.
	multi := ingest.WorkItem{
		Kind:  addisbiz.KindDetail,
		URL:   addisbiz.BaseURL + "/business-directory/42239-revaxaddis-trading-plc",
		Key:   "42239",
		Depth: 3,
	}
	multiResult, err := a.Parse(multi, fetch(multi.URL))
	require.NoError(t, err, "parse multi-category detail page")
	require.NotNil(t, multiResult.Record)
	assert.Greater(t, len(multiResult.Record.Categories), 1, "the listing publishes several categories")
	for _, category := range multiResult.Record.Categories {
		assert.NotEmpty(t, category.SectorSlug, "category pair keeps its sector slug")
		assert.NotEmpty(t, category.CategorySlug, "category pair keeps its category slug")
	}

	// The paid listing must exercise the details table, logo, and description
	// capture against the real DOM, not just the fixture.
	captured := make(map[string]string, len(multiResult.Record.Attributes))
	for _, attribute := range multiResult.Record.Attributes {
		captured[attribute.Key] = attribute.Value
	}
	assert.NotEmpty(t, captured["employee_range"], "details table is captured")
	assert.NotEmpty(t, captured["establishment_year"], "establishment year is captured")
	assert.NotEmpty(t, multiResult.Record.Address.Street, "street address is captured")
	assert.NotEmpty(t, captured["logo_url"], "logo is captured")
	assert.NotEmpty(t, captured["description_long"], "long description is captured")
}

func itemsOfKind(result ingest.Result, kind string) []ingest.WorkItem {
	var items []ingest.WorkItem
	for _, item := range result.Next {
		if item.Kind == kind {
			items = append(items, item)
		}
	}
	return items
}
