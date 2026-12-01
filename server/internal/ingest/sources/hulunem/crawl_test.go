package hulunem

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

func crawlDetailHTML(name, slug string) string {
	return fmt.Sprintf(`<html><head>
<script type="application/ld+json">{"@type":"LocalBusiness","name":"%s","description":"%s profile.","url":"https://hulunem.com/place/ethiopia/addis-ababa/addis-ababa/%s/","address":{"streetAddress":"1 Test Street","addressLocality":"Addis Ababa","addressRegion":"Addis Ababa","addressCountry":"ET"}}</script>
</head><body class="lp"><div class="lp-wrap"><div class="lp-main">
<div class="lp-id"><div class="lp-idhead"><h1>%s</h1></div>
<div class="lp-cat"><a href="/place/category/hotels/ethiopia/addis-ababa/addis-ababa/">Hotels</a><span>Addis Ababa</span></div></div>
<div class="lp-addr"><div class="lp-adr"><p>1 Test Street<br>Addis Ababa</p></div></div>
<div class="lp-desc"><p>%s profile.</p></div>
</div></div></body></html>`, name, name, slug, name, name)
}

func TestDryRunCrawlsIndexToCategoryPagesToDetails(t *testing.T) {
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
		case "/all-categories/":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			fmt.Fprint(w, `<html><body>
<a href="/place/category/hotels/">Hotels</a>
<a href="/place/category/banks/">Banks</a>
</body></html>`)
		case "/place/category/hotels/":
			fmt.Fprint(w, `<html><body><ol class="ar-list">
<li class="ar-card"><h2 class="ar-name"><a href="/place/ethiopia/addis-ababa/addis-ababa/alpha-hotel/">Alpha Hotel</a></h2></li>
<li class="ar-card"><h2 class="ar-name"><a href="/place/ethiopia/addis-ababa/addis-ababa/beta-hotel/">Beta Hotel</a></h2></li>
</ol><nav class="ar-pages"><span aria-current="page">1</span><a href="/place/category/hotels/page/2/">2</a></nav></body></html>`)
		case "/place/category/hotels/page/2/":
			fmt.Fprint(w, `<html><body><ol class="ar-list">
<li class="ar-card"><h2 class="ar-name"><a href="/place/ethiopia/addis-ababa/addis-ababa/alpha-hotel/">Alpha Hotel</a></h2></li>
<li class="ar-card"><h2 class="ar-name"><a href="/place/ethiopia/addis-ababa/addis-ababa/gamma-hotel/">Gamma Hotel</a></h2></li>
</ol></body></html>`)
		case "/place/category/banks/":
			fmt.Fprint(w, `<html><body><ol class="ar-list">
<li class="ar-card"><h2 class="ar-name"><a href="/place/ethiopia/addis-ababa/addis-ababa/awash-bank/">Awash Bank</a></h2></li>
</ol></body></html>`)
		case "/place/ethiopia/addis-ababa/addis-ababa/alpha-hotel/":
			fmt.Fprint(w, crawlDetailHTML("Alpha Hotel", "alpha-hotel"))
		case "/place/ethiopia/addis-ababa/addis-ababa/beta-hotel/":
			fmt.Fprint(w, crawlDetailHTML("Beta Hotel", "beta-hotel"))
		case "/place/ethiopia/addis-ababa/addis-ababa/gamma-hotel/":
			fmt.Fprint(w, crawlDetailHTML("Gamma Hotel", "gamma-hotel"))
		case "/place/ethiopia/addis-ababa/addis-ababa/awash-bank/":
			fmt.Fprint(w, crawlDetailHTML("Awash Bank", "awash-bank"))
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
	require.Len(t, lines, 4, "one JSON record per company id")

	names := make([]string, 0, len(lines))
	for _, line := range lines {
		var rec ingest.Record
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		names = append(names, rec.Name)
	}
	assert.ElementsMatch(t, []string{"Alpha Hotel", "Beta Hotel", "Gamma Hotel", "Awash Bank"}, names)

	for _, path := range []string{
		"/all-categories/",
		"/place/category/hotels/",
		"/place/category/hotels/page/2/",
		"/place/category/banks/",
		"/place/ethiopia/addis-ababa/addis-ababa/alpha-hotel/",
		"/place/ethiopia/addis-ababa/addis-ababa/beta-hotel/",
		"/place/ethiopia/addis-ababa/addis-ababa/gamma-hotel/",
		"/place/ethiopia/addis-ababa/addis-ababa/awash-bank/",
	} {
		assert.GreaterOrEqual(t, hits[path], 1, "path %s should have been fetched", path)
	}
	assert.Equal(t, 1, hits["/place/ethiopia/addis-ababa/addis-ababa/alpha-hotel/"],
		"a company repeated across category pages is fetched once")
}
