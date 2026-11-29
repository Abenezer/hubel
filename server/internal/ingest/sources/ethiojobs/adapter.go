// Package ethiojobs is the PageSource adapter for Ethiojobs employer
// profiles. Discovery walks the flat company sitemap; detail pages are parsed
// from the page's structured payload, falling back to the rendered HTML. The
// pagecrawl driver owns fetching, retries, persistence, and publishing.
package ethiojobs

import (
	"fmt"
	"mime"
	"strings"

	"hubel/server/internal/ingest"
)

const (
	// BaseURL is the canonical origin used for seeds and absolute links.
	BaseURL = "https://ethiojobs.net"

	// sitemapCompaniesPath is the published company sitemap (one flat urlset).
	sitemapCompaniesPath = "/sitemap-companies.xml"

	// KindSitemap is the company sitemap or, if the site splits it later, one
	// of its child sitemaps.
	KindSitemap = "sitemap"
	// KindDetail is one company profile.
	KindDetail = "detail"

	recordKind = "company"
)

// Adapter implements ingest.PageSource for ethiojobs.net.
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
func (a *Adapter) Name() string { return "ethiojobs" }

// Seeds returns the company sitemap. Every profile is discovered from it.
func (a *Adapter) Seeds() []ingest.WorkItem {
	return []ingest.WorkItem{{
		Kind:  KindSitemap,
		URL:   a.baseURL + sitemapCompaniesPath,
		Key:   "index",
		Depth: 0,
	}}
}

// Accepts declares the content types each work kind may return. Sitemaps are
// XML; company profiles are HTML.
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
		return ingest.Result{}, fmt.Errorf("ethiojobs: unknown work kind %q: %w", item.Kind, ingest.ErrPermanent)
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
