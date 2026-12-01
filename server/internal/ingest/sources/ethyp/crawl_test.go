package ethyp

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

func crawlDetailHTML(name string) string {
	return fmt.Sprintf(`<html><head>
<script type="application/ld+json">{"@type":"LocalBusiness","name":"%s","address":{"streetAddress":"1 Test Street","addressLocality":"Addis Ababa","addressCountry":"ET"},"url":"https://%s.example","telephone":"+251111111111"}</script>
</head><body><div id="company_item">
<div class="info"><div class="label">E-mail address</div><div class="text">Send Enquiry</div></div>
<div class="info"><div class="label">Listed in categories</div><div class="tags"><a href="/category/Hotels" class="profile_category">Hotels</a></div></div>
<div class="info"><div class="label">Company description</div><div class="text desc">%s profile.</div></div>
</div></body></html>`, name, strings.ToLower(strings.ReplaceAll(name, " ", "-")), name)
}

func TestDryRunCrawlsBrowseToCategoryPagesToDetails(t *testing.T) {
	var mu sync.Mutex
	hits := make(map[string]int)

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()

		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		switch r.URL.Path {
		case "/robots.txt":
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, "User-agent: *\nAllow: /\n")
		case "/browse-business-directory":
			fmt.Fprintf(w, `<html><body><h2 class="cath2"><a href="/category/Hotels">Tourism</a></h2>
<ul class="icats"><li><a href="/category/Hotels">Hotels<span>3</span></a></li>
<li><div class="icats_empty">Churches<span>0</span></div></li></ul></body></html>`)
		case "/category/Hotels":
			fmt.Fprintf(w, `<html><body><div id="listings">
<div class="company" data-cmpid="101"><h3><a href="/company/101/Alpha_Hotel">Alpha Hotel</a></h3></div>
<div class="company" data-cmpid="102"><h3><a href="/company/102/Beta_Hotel">Beta Hotel</a></h3></div>
<div class="pages_container"><ul>
<li><a href="/category/Hotels/2" class="pages_no">2</a></li>
<li><a href="/category/Hotels/2" class="pages_arrow" rel="next">next</a></li>
</ul></div></div></body></html>`)
		case "/category/Hotels/2":
			fmt.Fprintf(w, `<html><body><div id="listings">
<div class="company" data-cmpid="101"><h3><a href="/company/101/Alpha_Hotel">Alpha Hotel</a></h3></div>
<div class="company" data-cmpid="103"><h3><a href="/company/103/Gamma_Hotel">Gamma Hotel</a></h3></div>
</div></body></html>`)
		case "/company/101/Alpha_Hotel":
			fmt.Fprint(w, crawlDetailHTML("Alpha Hotel"))
		case "/company/102/Beta_Hotel":
			fmt.Fprint(w, crawlDetailHTML("Beta Hotel"))
		case "/company/103/Gamma_Hotel":
			fmt.Fprint(w, crawlDetailHTML("Gamma Hotel"))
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
		MaxRequests: 20,
		Out:         &out,
	})
	deps := ingest.Deps{
		Fetch:  fetcher,
		Log:    zerolog.Nop(),
		Config: ingest.Config{MaxDepth: 6},
	}

	require.NoError(t, src.Run(context.Background(), deps))

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	require.Len(t, lines, 3, "one JSON record per company id")

	names := make([]string, 0, len(lines))
	for _, line := range lines {
		var rec ingest.Record
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		names = append(names, rec.Name)
	}
	assert.ElementsMatch(t, []string{"Alpha Hotel", "Beta Hotel", "Gamma Hotel"}, names)

	for _, path := range []string{
		"/browse-business-directory", "/category/Hotels", "/category/Hotels/2",
		"/company/101/Alpha_Hotel", "/company/102/Beta_Hotel", "/company/103/Gamma_Hotel",
	} {
		assert.GreaterOrEqual(t, hits[path], 1, "path %s should have been fetched", path)
	}
	assert.Equal(t, 1, hits["/company/101/Alpha_Hotel"],
		"a company repeated across category pages is fetched once")
}
