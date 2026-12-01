package ethyp

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"hubel/server/internal/ingest"
)

// parseBrowse turns the category tree into one category work item per
// populated category. Zero-count categories are placeholders and are skipped.
func (a *Adapter) parseBrowse(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return ingest.Result{}, fmt.Errorf("ethyp: parse browse %q: %w: %w", item.URL, err, ingest.ErrPermanent)
	}

	builder := newWorkBuilder()
	doc.Find("h2.cath2").Each(func(_ int, group *goquery.Selection) {
		list := group.Next().Filter("ul.icats")
		list.Find("li a[href]").Each(func(_ int, anchor *goquery.Selection) {
			href, _ := anchor.Attr("href")
			u, ok := a.resolveLink(href)
			if !ok || u.RawQuery != "" {
				return
			}
			slug, ok := categorySlug(u.Path)
			if !ok {
				return
			}
			if categoryCount(anchor) <= 0 {
				return
			}
			builder.add(ingest.WorkItem{
				Kind:  KindCategory,
				URL:   u.String(),
				Key:   "cat:" + slug,
				Depth: 1,
			})
		})
	})
	return ingest.Result{Next: builder.result()}, nil
}

// categoryCount reads the company count shown next to a category link.
func categoryCount(anchor *goquery.Selection) int {
	text := strings.TrimSpace(anchor.Find("span").First().Text())
	if text == "" {
		return 0
	}
	text = strings.ReplaceAll(text, ",", "")
	count, err := strconv.Atoi(text)
	if err != nil {
		return 0
	}
	return count
}

// categorySlug returns the category slug from /category/{slug}. Deeper paths
// such as city filters are not category roots.
func categorySlug(path string) (string, bool) {
	path = strings.TrimSuffix(path, "/")
	if !strings.HasPrefix(path, "/category/") {
		return "", false
	}
	slug := strings.TrimPrefix(path, "/category/")
	if slug == "" || strings.Contains(slug, "/") {
		return "", false
	}
	return slug, true
}
