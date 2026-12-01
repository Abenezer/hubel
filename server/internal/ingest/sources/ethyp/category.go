package ethyp

import (
	"bytes"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"hubel/server/internal/ingest"
)

// parseCategory turns one category listing page into company-detail work plus
// the next listing pages. City-filter links are ignored; the filtered page
// belongs to the same category and would only repeat companies.
func (a *Adapter) parseCategory(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return ingest.Result{}, fmt.Errorf("ethyp: parse category %q: %w: %w", item.URL, err, ingest.ErrPermanent)
	}

	slug, currentPage := categoryPage(item.URL)
	if slug == "" {
		return ingest.Result{}, fmt.Errorf("ethyp: category url has no slug %q: %w", item.URL, ingest.ErrPermanent)
	}

	builder := newWorkBuilder()
	doc.Find("#listings .company[data-cmpid]").Each(func(_ int, block *goquery.Selection) {
		id, _ := block.Attr("data-cmpid")
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		href, ok := block.Find(`a[href*="/company/"]`).First().Attr("href")
		if !ok {
			return
		}
		u, ok := a.resolveLink(href)
		if !ok || companyID(u.Path) != id {
			return
		}
		builder.add(ingest.WorkItem{
			Kind:  KindDetail,
			URL:   u.String(),
			Key:   id,
			Depth: 3,
		})
	})

	doc.Find(".pages_container a[href]").Each(func(_ int, anchor *goquery.Selection) {
		href, _ := anchor.Attr("href")
		u, ok := a.resolveLink(href)
		if !ok || u.RawQuery != "" {
			return
		}
		nextSlug, page := categoryPage(u.String())
		if nextSlug != slug || page <= 1 || page == currentPage {
			return
		}
		builder.add(ingest.WorkItem{
			Kind:  KindCategory,
			URL:   u.String(),
			Key:   fmt.Sprintf("cat:%s:%d", slug, page),
			Depth: 2,
		})
	})

	return ingest.Result{Next: builder.result()}, nil
}

// categoryPage returns the category slug and page number from
// /category/{slug} or /category/{slug}/{page}. Page 1 is the unnumbered URL.
func categoryPage(raw string) (string, int) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", 0
	}
	path := strings.TrimSuffix(u.Path, "/")
	if !strings.HasPrefix(path, "/category/") {
		return "", 0
	}
	rest := strings.TrimPrefix(path, "/category/")
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || parts[0] == "" || strings.Contains(parts[0], ":") {
		return "", 0
	}
	if len(parts) == 1 {
		return parts[0], 1
	}
	if len(parts) != 2 {
		return "", 0
	}
	page, err := strconv.Atoi(parts[1])
	if err != nil || page < 1 {
		return "", 0
	}
	return parts[0], page
}

// companyID returns the numeric id from /company/{id}/{slug}.
func companyID(path string) string {
	path = strings.TrimSuffix(path, "/")
	if !strings.HasPrefix(path, "/company/") {
		return ""
	}
	rest := strings.TrimPrefix(path, "/company/")
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[0] == "" {
		return ""
	}
	if _, err := strconv.Atoi(parts[0]); err != nil {
		return ""
	}
	return parts[0]
}
