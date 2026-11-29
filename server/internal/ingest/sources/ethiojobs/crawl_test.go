package ethiojobs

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

func payloadPage(name, slug, email string) string {
	return fmt.Sprintf(`<html><body>
<figure><h1 class="heading1">%s</h1></figure>
<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"data":{
  "listings_id":"%s","name":"%s","name_legal":"%s",
  "logo":"files/pictures/%s.jpg",
  "description":"<p>%s profile.</p>",
  "phone":null,"email":"%s","website":"www.%s.example",
  "industry":{"name":"International Development","parent_attribute":{"title":"Development"}},
  "social":[],"active_jobs_count":3,"job_view_count":900
}}}}</script>
</body></html>`, name, slug, name, name, slug, name, email, slug)
}

func htmlOnlyPage(name string) string {
	return fmt.Sprintf(`<html><body>
<h1 class="heading1">%s</h1>
<div class="company-tag">Construction &amp; Engineering</div>
<img class="company-detail-logo" src="https://cdn.example/%s.png"/>
<div class="company-detail-text"><p>%s builds things.</p></div>
</body></html>`, name, name, name)
}

func TestDryRunCrawlsSitemapToCompanies(t *testing.T) {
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
		case "/sitemap-companies.xml":
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprintf(w, `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
				<url><loc>%s/companies/alpha</loc></url>
				<url><loc>%s/companies/beta</loc></url>
			</urlset>`, server.URL, server.URL)
		case "/companies/alpha":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, payloadPage("Alpha Co", "alpha", "jobs@alpha.example"))
		case "/companies/beta":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, htmlOnlyPage("Beta Co"))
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
	require.Len(t, lines, 2, "one JSON record per company")

	names := make([]string, 0, len(lines))
	for _, line := range lines {
		var rec ingest.Record
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		names = append(names, rec.Name)
		assert.NotContains(t, line, "job_view_count")
		assert.NotContains(t, line, "0116198020")
	}
	assert.ElementsMatch(t, []string{"Alpha Co", "Beta Co"}, names)

	for _, path := range []string{"/sitemap-companies.xml", "/companies/alpha", "/companies/beta"} {
		assert.GreaterOrEqual(t, hits[path], 1, "path %s should have been fetched", path)
	}
}
