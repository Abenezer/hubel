// Package ethyp is the PageSource adapter for the Ethiopia YP business
// directory. Discovery walks the category browse tree (browse page → category
// pages → pagination) and detail pages become company records. The pagecrawl
// driver owns fetching, retries, persistence, and publishing.
package ethyp

import (
	"fmt"
	"mime"
	"net/url"
	"strings"

	"hubel/server/internal/ingest"
)

const (
	// BaseURL is the canonical origin used for seeds and absolute links.
	BaseURL = "https://www.ethyp.com"
	// browsePath is the category tree root.
	browsePath = "/browse-business-directory"

	// KindBrowse is the category browse page.
	KindBrowse = "browse"
	// KindCategory is one page of a category listing.
	KindCategory = "category"
	// KindDetail is one company profile.
	KindDetail = "detail"

	recordKind = "company"
)

// Adapter implements ingest.PageSource for ethyp.com.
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
func (a *Adapter) Name() string { return "ethyp" }

// Seeds returns the category browse page. Categories, pagination, and company
// profiles are discovered from it.
func (a *Adapter) Seeds() []ingest.WorkItem {
	return []ingest.WorkItem{{
		Kind:  KindBrowse,
		URL:   a.baseURL + browsePath,
		Key:   "browse",
		Depth: 0,
	}}
}

// Accepts declares the content types each work kind may return. Every ethyp
// page is HTML.
func (a *Adapter) Accepts(kind, contentType string) bool {
	switch kind {
	case KindBrowse, KindCategory, KindDetail:
		return containsMediaType(contentType, "text/html")
	default:
		return false
	}
}

// Parse dispatches one fetched page to its extractor.
func (a *Adapter) Parse(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	switch item.Kind {
	case KindBrowse:
		return a.parseBrowse(item, body)
	case KindCategory:
		return a.parseCategory(item, body)
	case KindDetail:
		return a.parseDetail(item, body)
	default:
		return ingest.Result{}, fmt.Errorf("ethyp: unknown work kind %q: %w", item.Kind, ingest.ErrPermanent)
	}
}

// resolveLink resolves a published href against the adapter base and accepts
// only same-host http(s) links.
func (a *Adapter) resolveLink(raw string) (*url.URL, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "#") {
		return nil, false
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return nil, false
	}
	if ref.Scheme != "" && !isHTTP(ref.Scheme) {
		return nil, false
	}
	if !ref.IsAbs() {
		base, err := url.Parse(a.baseURL)
		if err != nil {
			return nil, false
		}
		ref = base.ResolveReference(ref)
	}
	if ref.Host == "" || !a.sameHost(ref.Hostname()) {
		return nil, false
	}
	ref.Fragment = ""
	return ref, true
}

// sameHost accepts the adapter's host with or without a leading www.
func (a *Adapter) sameHost(host string) bool {
	base, err := url.Parse(a.baseURL)
	if err != nil {
		return false
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	want := strings.ToLower(strings.TrimSuffix(base.Hostname(), "."))
	return host == want || host == "www."+want || "www."+host == want
}

func isHTTP(scheme string) bool {
	return strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https")
}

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
