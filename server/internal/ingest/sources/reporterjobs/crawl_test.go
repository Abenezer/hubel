package reporterjobs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/fetch"
	"hubel/server/internal/ingest/pagecrawl"
)

func profileHTML(name string) string {
	return fmt.Sprintf(`<html><body>
<header><a href="mailto:support@ethiopianreporterjobs.com">support</a></header>
<figure class="jobsearch-jobdetail-list">
  <h1>%s</h1>
  <ul class="jobsearch-jobdetail-options">
    <li><i class="jobsearch-icon jobsearch-maps-and-flags"></i> Addis Ababa, Ethiopia</li>
  </ul>
</figure>
<div class="jobsearch-description"><p>%s profile.</p></div>
</body></html>`, name, name)
}

func TestDryRunCrawlsSitemapToDetails(t *testing.T) {
	var mu sync.Mutex
	hits := make(map[string]int)

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()

		switch r.URL.Path {
		case "/robots.txt":
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, "User-agent: *\nAllow: /\n")
		case "/sitemap_index.xml":
			w.Header().Set("Content-Type", "text/xml")
			fmt.Fprintf(w, `<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
				<sitemap><loc>%s/employer-sitemap1.xml</loc></sitemap>
			</sitemapindex>`, server.URL)
		case "/employer-sitemap1.xml":
			w.Header().Set("Content-Type", "text/xml")
			fmt.Fprintf(w, `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
				<url><loc>%s/company/a/</loc></url>
				<url><loc>%s/company/b/</loc></url>
			</urlset>`, server.URL, server.URL)
		case "/company/a/":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			fmt.Fprint(w, profileHTML("Alpha Co"))
		case "/company/b/":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			fmt.Fprint(w, profileHTML("Beta Co"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	fetcher := fetch.New(fetch.Config{
		UserAgent:   "HubelBot/test",
		MinInterval: time.Millisecond,
		MaxAttempts: 1,
	})

	var out bytes.Buffer
	src := pagecrawl.New(NewWithBase(server.URL), nil, pagecrawl.Options{
		DryRun:      true,
		MaxDetails:  10,
		MaxRequests: 10,
		Out:         &out,
	})
	deps := ingest.Deps{
		Fetch:  fetcher,
		Log:    zerolog.Nop(),
		Config: ingest.Config{MaxDepth: 5},
	}

	require.NoError(t, src.Run(context.Background(), deps))

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	require.Len(t, lines, 2, "one JSON record per company detail")

	names := make([]string, 0, len(lines))
	for _, line := range lines {
		var rec ingest.Record
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		names = append(names, rec.Name)
	}
	assert.ElementsMatch(t, []string{"Alpha Co", "Beta Co"}, names)

	for _, path := range []string{
		"/sitemap_index.xml", "/employer-sitemap1.xml", "/company/a/", "/company/b/",
	} {
		assert.GreaterOrEqual(t, hits[path], 1, "path %s should have been fetched", path)
	}
}
