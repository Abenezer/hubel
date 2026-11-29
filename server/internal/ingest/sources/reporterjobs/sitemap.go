package reporterjobs

import (
	"encoding/xml"
	"fmt"
	"net/url"
	"path"
	"strings"

	"hubel/server/internal/ingest"
)

// sitemapDoc accepts both a sitemap index and a URL set. encoding/xml matches
// elements by local name, so the sitemap namespace is irrelevant.
type sitemapDoc struct {
	XMLName  xml.Name
	URLs     []sitemapLoc `xml:"url"`
	Sitemaps []sitemapLoc `xml:"sitemap"`
}

type sitemapLoc struct {
	Loc string `xml:"loc"`
}

// parseSitemap turns the index into employer-sitemap work and each employer
// sitemap into company-detail work. Only same-host URLs with the expected path
// shape become work; everything else is ignored.
func (a *Adapter) parseSitemap(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	var doc sitemapDoc
	if err := xml.Unmarshal(body, &doc); err != nil {
		return ingest.Result{}, fmt.Errorf("reporterjobs: parse sitemap %q: %w: %w", item.URL, err, ingest.ErrPermanent)
	}

	builder := newWorkBuilder()
	if item.Depth == 0 || doc.XMLName.Local == "sitemapindex" {
		for _, entry := range doc.Sitemaps {
			u, err := url.Parse(strings.TrimSpace(entry.Loc))
			if err != nil || !a.sameHost(u) || !strings.Contains(u.Path, "employer-sitemap") {
				continue
			}
			key := path.Base(u.Path)
			if key == "" || key == "." || key == "/" {
				continue
			}
			builder.add(ingest.WorkItem{
				Kind:  KindSitemap,
				URL:   u.String(),
				Key:   key,
				Depth: 1,
			})
		}
	} else {
		for _, entry := range doc.URLs {
			slug, ok := a.companySlug(entry.Loc)
			if !ok {
				continue
			}
			builder.add(ingest.WorkItem{
				Kind:  KindDetail,
				URL:   strings.TrimSpace(entry.Loc),
				Key:   slug,
				Depth: 2,
			})
		}
	}
	return ingest.Result{Next: builder.result()}, nil
}

// companySlug returns the stable company key from a published /company/{slug}/
// URL. It rejects off-host, query-bearing, fragment-bearing, and deeper paths.
func (a *Adapter) companySlug(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", false
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	if !a.sameHost(u) {
		return "", false
	}
	if !strings.HasPrefix(u.Path, "/company/") {
		return "", false
	}

	rest := strings.TrimPrefix(u.Path, "/company/")
	rest = strings.TrimSuffix(rest, "/")
	if rest == "" || strings.Contains(rest, "/") {
		return "", false
	}
	return rest, true
}

// sameHost accepts the adapter's host with or without a leading www.
func (a *Adapter) sameHost(u *url.URL) bool {
	if u == nil {
		return false
	}
	base, err := url.Parse(a.baseURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	want := strings.ToLower(base.Hostname())
	return host == want || host == "www."+want || "www."+host == want
}

// workBuilder deduplicates discovered work by kind and key while preserving
// discovery order.
type workBuilder struct {
	seen  map[string]bool
	items []ingest.WorkItem
}

func newWorkBuilder() *workBuilder {
	return &workBuilder{seen: make(map[string]bool)}
}

func (b *workBuilder) add(item ingest.WorkItem) {
	key := item.Kind + "\x00" + item.Key
	if b.seen[key] {
		return
	}
	b.seen[key] = true
	b.items = append(b.items, item)
}

func (b *workBuilder) result() []ingest.WorkItem {
	if len(b.items) == 0 {
		return nil
	}
	return b.items
}
