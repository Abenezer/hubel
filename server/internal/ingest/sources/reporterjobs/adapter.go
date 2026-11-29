// Package reporterjobs is the PageSource adapter for Ethiopian Reporter Jobs
// employer profiles. Discovery walks the site's sitemap index and employer
// sitemaps; detail pages become company records. The pagecrawl driver owns
// fetching, retries, persistence, and publishing.
package reporterjobs

import (
	"fmt"
	"mime"
	"strings"

	"hubel/server/internal/ingest"
)

const (
	// BaseURL is the canonical origin used for seeds and absolute links.
	BaseURL = "https://www.ethiopianreporterjobs.com"

	sitemapIndexPath = "/sitemap_index.xml"
	// SitemapIndexURL is the published sitemap index.
	SitemapIndexURL = BaseURL + sitemapIndexPath

	// KindSitemap is the sitemap index or one employer sitemap.
	KindSitemap = "sitemap"
	// KindDetail is one company profile.
	KindDetail = "detail"

	recordKind = "company"
)

// Adapter implements ingest.PageSource for ethiopianreporterjobs.com.
type Adapter struct {
	baseURL string
}

var _ ingest.PageSource = (*Adapter)(nil)
var _ ingest.ContentTypeAcceptor = (*Adapter)(nil)

// New returns an adapter configured for the live site.
func New() *Adapter { return &Adapter{baseURL: BaseURL} }

// NewWithBase lets tests point the adapter at an httptest server. Production
// always uses New.
func NewWithBase(baseURL string) *Adapter {
	return &Adapter{baseURL: strings.TrimRight(baseURL, "/")}
}

// Name is the source registry name.
func (a *Adapter) Name() string { return "reporterjobs" }

// Seeds returns the sitemap index. Employer sitemaps and company profiles are
// discovered from it.
func (a *Adapter) Seeds() []ingest.WorkItem {
	return []ingest.WorkItem{{
		Kind:  KindSitemap,
		URL:   a.baseURL + sitemapIndexPath,
		Key:   "index",
		Depth: 0,
	}}
}

// Accepts declares the content types each work kind may return. Sitemaps are
// XML; company profiles are HTML. Every other kind is rejected.
func (a *Adapter) Accepts(kind, contentType string) bool {
	switch kind {
	case KindSitemap:
		return containsMediaType(contentType, "text/xml") ||
			containsMediaType(contentType, "application/xml") ||
			containsMediaType(contentType, "application/xhtml+xml")
	case KindDetail:
		return containsMediaType(contentType, "text/html")
	default:
		return false
	}
}

// Parse dispatches one fetched page to the sitemap or detail extractor.
func (a *Adapter) Parse(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	switch item.Kind {
	case KindSitemap:
		return a.parseSitemap(item, body)
	case KindDetail:
		return a.parseDetail(item, body)
	default:
		return ingest.Result{}, fmt.Errorf("reporterjobs: unknown work kind %q: %w", item.Kind, ingest.ErrPermanent)
	}
}

// containsMediaType compares only the media type, tolerating parameters and a
// bare type.
func containsMediaType(contentType, want string) bool {
	contentType = strings.TrimSpace(contentType)
	if contentType == "" {
		return false
	}
	if mediaType, _, err := mime.ParseMediaType(contentType); err == nil {
		return strings.EqualFold(mediaType, want)
	}
	return strings.EqualFold(contentType, want)
}
