package addisbiz

import (
	"bytes"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"hubel/server/internal/ingest"
)

// detailSlug matches /business-directory/{numeric-id}-{slug}. The numeric id is
// the stable business key; the slug is display-only.
var detailSlug = regexp.MustCompile(`^([0-9]+)-[a-z0-9-]+$`)

// reservedSegments are one-segment directory paths that are navigation or
// actions, not sectors.
var reservedSegments = map[string]bool{
	"register-your-business": true,
	"bannerclick":            true,
}

type linkClass int

const (
	linkOther linkClass = iota
	linkRoot
	linkSector
	linkSubcategory
	linkDetail
)

type directoryLink struct {
	class linkClass
	url   *url.URL
	key   string
}

// classify reports the work kind and dedupe key for a directory URL.
func classify(u *url.URL) (kind, key string, ok bool) {
	link := classifyURL(u)
	switch link.class {
	case linkRoot, linkSector, linkSubcategory:
		return KindIndex, link.key, true
	case linkDetail:
		return KindDetail, link.key, true
	default:
		return "", "", false
	}
}

// classifyURL is the single source of truth for directory URL shapes. It
// ignores off-host, non-HTTP, and non-directory links.
func classifyURL(u *url.URL) directoryLink {
	if u == nil {
		return directoryLink{class: linkOther}
	}
	if u.Scheme != "" && !isHTTP(u.Scheme) {
		return directoryLink{class: linkOther}
	}
	if u.Host != "" && !isSameHost(u.Hostname()) {
		return directoryLink{class: linkOther}
	}

	segments, ok := directorySegments(u.Path)
	if !ok {
		return directoryLink{class: linkOther}
	}

	switch {
	case len(segments) == 0:
		return directoryLink{class: linkRoot, url: u, key: indexKey(u)}
	case len(segments) == 1:
		if match := detailSlug.FindStringSubmatch(segments[0]); match != nil {
			return directoryLink{class: linkDetail, url: u, key: match[1]}
		}
		if reservedSegments[segments[0]] {
			return directoryLink{class: linkOther}
		}
		return directoryLink{class: linkSector, url: u, key: indexKey(u)}
	case len(segments) == 2:
		return directoryLink{class: linkSubcategory, url: u, key: indexKey(u)}
	default:
		// Banner-click/action paths and anything unexpectedly deep.
		return directoryLink{class: linkOther}
	}
}

// directorySegments returns the path segments below /business-directory.
func directorySegments(path string) ([]string, bool) {
	switch {
	case path == DirectoryPath:
		return nil, true
	case strings.HasPrefix(path, DirectoryPath+"/"):
		rest := strings.TrimPrefix(path, DirectoryPath+"/")
		rest = strings.TrimSuffix(rest, "/")
		if rest == "" {
			return nil, true
		}
		segments := strings.Split(rest, "/")
		for _, segment := range segments {
			if segment == "" {
				return nil, false
			}
		}
		return segments, true
	default:
		return nil, false
	}
}

// indexKey is the path plus query, with a trailing slash removed so the same
// directory page always has one key.
func indexKey(u *url.URL) string {
	path := canonicalPath(u.EscapedPath())
	if u.RawQuery != "" {
		return path + "?" + u.RawQuery
	}
	return path
}

func canonicalPath(path string) string {
	if path == "" {
		return "/"
	}
	if len(path) > 1 {
		path = strings.TrimRight(path, "/")
	}
	return path
}

func isHTTP(scheme string) bool {
	return strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https")
}

func isSameHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == "addisbiz.com" || host == "www.addisbiz.com"
}

func resolveLink(base *url.URL, href string) (*url.URL, bool) {
	href = strings.TrimSpace(href)
	if href == "" || strings.HasPrefix(href, "#") {
		return nil, false
	}

	ref, err := url.Parse(href)
	if err != nil {
		return nil, false
	}
	if ref.Scheme != "" && !isHTTP(ref.Scheme) {
		return nil, false
	}
	if ref.Host != "" && !isSameHost(ref.Hostname()) {
		return nil, false
	}

	resolved := base.ResolveReference(ref)
	if !isHTTP(resolved.Scheme) {
		return nil, false
	}
	resolved.Fragment = ""
	return resolved, true
}

func parseIndex(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	base, err := url.Parse(item.URL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return ingest.Result{}, fmt.Errorf("addisbiz: invalid index url %q: %w", item.URL, ingest.ErrPermanent)
	}

	class := classifyURL(base)
	switch class.class {
	case linkRoot, linkSector, linkSubcategory:
		// Continue to document parsing.
	case linkOther, linkDetail:
		return ingest.Result{}, fmt.Errorf("addisbiz: cannot parse index page %q: %w", item.URL, ingest.ErrPermanent)
	}

	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return ingest.Result{}, fmt.Errorf("addisbiz: parse index %q: %w", item.URL, ingest.ErrPermanent)
	}

	switch class.class {
	case linkRoot:
		return parseRoot(doc, base, item), nil
	case linkSector:
		return parseSector(doc, base, item), nil
	default:
		return parseSubcategory(doc, base, item), nil
	}
}

func parseRoot(doc *goquery.Document, base *url.URL, item ingest.WorkItem) ingest.Result {
	next := newNextBuilder()
	eachLink(doc, base, func(_ *goquery.Selection, link directoryLink) {
		switch link.class {
		case linkSector:
			// A sector filter (?city=...) is not the plain sector page.
			if link.url.RawQuery != "" {
				return
			}
			next.add(childItem(item, KindIndex, link.key, link.url.String()))
		case linkDetail:
			// Featured businesses on the root are valid details. Work dedupe
			// makes the later category-page encounter harmless.
			next.add(childItem(item, KindDetail, link.key, link.url.String()))
		}
	})
	return next.result()
}

func parseSector(doc *goquery.Document, base *url.URL, item ingest.WorkItem) ingest.Result {
	next := newNextBuilder()
	eachLink(doc, base, func(_ *goquery.Selection, link directoryLink) {
		if link.class != linkSubcategory {
			return
		}
		// City filters and other query variants are not subcategory pages.
		if link.url.RawQuery != "" {
			return
		}
		next.add(childItem(item, KindIndex, link.key, link.url.String()))
	})
	return next.result()
}

func parseSubcategory(doc *goquery.Document, base *url.URL, item ingest.WorkItem) ingest.Result {
	next := newNextBuilder()
	maxDisplayedPage := displayedMaxPage(doc)

	type pageLink struct {
		number int
		link   directoryLink
	}
	var pages []pageLink

	eachLink(doc, base, func(anchor *goquery.Selection, link directoryLink) {
		switch link.class {
		case linkDetail:
			next.add(childItem(item, KindDetail, link.key, link.url.String()))
		case linkSubcategory:
			if canonicalPath(link.url.EscapedPath()) != canonicalPath(base.EscapedPath()) {
				return
			}
			number, ok := pageNumber(link.url)
			if !ok {
				return
			}
			if n, ok := numericText(anchor.Text()); ok && n > maxDisplayedPage {
				maxDisplayedPage = n
			}
			pages = append(pages, pageLink{number: number, link: link})
		}
	})

	if maxDisplayedPage == 0 {
		for _, page := range pages {
			if page.number > maxDisplayedPage {
				maxDisplayedPage = page.number
			}
		}
	}

	for _, page := range pages {
		// Page 1 is the subcategory URL itself; a next arrow may point one page
		// past the last real listing page.
		if page.number < 2 || page.number > maxDisplayedPage {
			continue
		}
		next.add(childItem(item, KindIndex, page.link.key, page.link.url.String()))
	}

	return next.result()
}

// displayedMaxPage reads the numbered page labels in the pager. A next arrow
// can link past the final numbered page; that URL would be a 404.
func displayedMaxPage(doc *goquery.Document) int {
	max := 0
	doc.Find(".pagination, .page-numbers, .pagination-wrapper").Find("a, span").Each(func(_ int, s *goquery.Selection) {
		if n, ok := numericText(s.Text()); ok && n > max {
			max = n
		}
	})
	return max
}

// pageNumber returns the page query value when the URL is a plain ?page=N
// pagination link.
func pageNumber(u *url.URL) (int, bool) {
	query := u.Query()
	if len(query) != 1 {
		return 0, false
	}
	values, ok := query["page"]
	if !ok || len(values) != 1 {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(values[0]))
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

func numericText(text string) (int, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, false
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

func eachLink(doc *goquery.Document, base *url.URL, fn func(*goquery.Selection, directoryLink)) {
	doc.Find("a[href]").Each(func(_ int, anchor *goquery.Selection) {
		href, ok := anchor.Attr("href")
		if !ok {
			return
		}
		resolved, ok := resolveLink(base, href)
		if !ok {
			return
		}
		link := classifyURL(resolved)
		if link.class == linkOther {
			return
		}
		fn(anchor, link)
	})
}

func childItem(parent ingest.WorkItem, kind, key, rawURL string) ingest.WorkItem {
	return ingest.WorkItem{
		Kind:     kind,
		URL:      rawURL,
		Key:      key,
		Depth:    parent.Depth + 1,
		Priority: parent.Priority,
	}
}

type nextBuilder struct {
	items []ingest.WorkItem
	seen  map[string]struct{}
}

func newNextBuilder() *nextBuilder {
	return &nextBuilder{seen: make(map[string]struct{})}
}

func (b *nextBuilder) add(item ingest.WorkItem) {
	key := item.Kind + "\x00" + item.Key
	if _, ok := b.seen[key]; ok {
		return
	}
	b.seen[key] = struct{}{}
	b.items = append(b.items, item)
}

func (b *nextBuilder) result() ingest.Result {
	return ingest.Result{Next: b.items}
}
