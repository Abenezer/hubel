// Package hulunem is the PageSource adapter for the Hulunem business
// directory (hulunem.com). Discovery walks the /all-categories/ index into
// category listing pages and their pagination; detail pages become company
// records. The pagecrawl driver owns fetching, retries, persistence, and
// publishing.
//
// Contact details (phone numbers and emails) are deliberately not extracted:
// https://hulunem.com/llms.txt asks automated tools not to collect them, and
// the site serves them obfuscated behind a human-check endpoint. The outbound
// /api/listings/{id}/go/web redirect is not fetched either, because robots.txt
// disallows /api/.
package hulunem

import (
	"fmt"
	"mime"
	"net/url"
	"strings"

	"hubel/server/internal/ingest"
)

const (
	// BaseURL is the canonical origin used for seeds and absolute links.
	BaseURL = "https://hulunem.com"
	// categoriesPath is the complete category index.
	categoriesPath = "/all-categories/"

	// KindIndex is the complete category index page.
	KindIndex = "index"
	// KindCategory is one page of a category listing.
	KindCategory = "category"
	// KindDetail is one business profile.
	KindDetail = "detail"

	recordKind = "listing"
)

// Adapter implements ingest.PageSource for hulunem.com.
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
func (a *Adapter) Name() string { return "hulunem" }

// Seeds returns the complete category index. Categories, pagination, and
// business profiles are discovered from it.
func (a *Adapter) Seeds() []ingest.WorkItem {
	return []ingest.WorkItem{{
		Kind:  KindIndex,
		URL:   a.baseURL + categoriesPath,
		Key:   "categories",
		Depth: 0,
	}}
}

// Accepts declares the content types each work kind may return. Every Hulunem
// page is HTML.
func (a *Adapter) Accepts(kind, contentType string) bool {
	switch kind {
	case KindIndex, KindCategory, KindDetail:
		return containsMediaType(contentType, "text/html")
	default:
		return false
	}
}

// Parse dispatches one fetched page to its extractor.
func (a *Adapter) Parse(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	switch item.Kind {
	case KindIndex:
		return a.parseIndex(item, body)
	case KindCategory:
		return a.parseCategory(item, body)
	case KindDetail:
		return a.parseDetail(item, body)
	default:
		return ingest.Result{}, fmt.Errorf("hulunem: unknown work kind %q: %w", item.Kind, ingest.ErrPermanent)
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

// categorySlug returns the category slug from a root category path such as
// /place/category/hotels/. City-filtered paths and pagination are excluded.
func categorySlug(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	slug, page := categoryPage(u.Path)
	if slug == "" || page != 1 {
		return "", false
	}
	rest := strings.TrimPrefix(strings.TrimSuffix(u.Path, "/"), "/place/category/")
	if strings.Contains(rest, "/") {
		return "", false
	}
	return slug, true
}

// categorySlugFromAny returns the first category segment from any category
// path, including city-filtered profiles such as
// /place/category/hotels/ethiopia/addis-ababa/addis-ababa/.
func categorySlugFromAny(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	path := strings.TrimSuffix(u.Path, "/")
	if !strings.HasPrefix(path, "/place/category/") {
		return "", false
	}
	rest := strings.TrimPrefix(path, "/place/category/")
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || parts[0] == "" {
		return "", false
	}
	return parts[0], true
}

// categoryPage returns the category slug and page number from
// /place/category/{slug}/ or /place/category/{slug}/page/{n}/.
func categoryPage(path string) (string, int) {
	path = strings.TrimSuffix(path, "/")
	if !strings.HasPrefix(path, "/place/category/") {
		return "", 0
	}
	rest := strings.TrimPrefix(path, "/place/category/")
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || parts[0] == "" {
		return "", 0
	}
	if len(parts) == 1 {
		return parts[0], 1
	}
	if len(parts) != 3 || parts[1] != "page" {
		return "", 0
	}
	page := atoi(parts[2])
	if page < 1 {
		return "", 0
	}
	return parts[0], page
}

// detailPath returns the slug path that identifies a business profile, e.g.
// ethiopia/addis-ababa/addis-ababa/akkoo-coffee. Category and index paths are
// rejected.
func detailPath(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	path := strings.TrimSuffix(u.Path, "/")
	if !strings.HasPrefix(path, "/place/") || strings.HasPrefix(path, "/place/category/") {
		return "", false
	}
	rest := strings.TrimPrefix(path, "/place/")
	parts := strings.Split(rest, "/")
	if len(parts) < 4 {
		return "", false
	}
	for _, part := range parts {
		if part == "" {
			return "", false
		}
	}
	return strings.Join(parts, "/"), true
}

// detailURL returns the canonical absolute URL for a slug path.
func (a *Adapter) detailURL(slugPath string) string {
	return a.baseURL + "/place/" + strings.Trim(slugPath, "/") + "/"
}

func atoi(s string) int {
	n := 0
	if s == "" {
		return 0
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}
