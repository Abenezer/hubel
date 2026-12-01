package hulunem

import (
	"bytes"
	"fmt"
	"net/url"

	"github.com/PuerkitoBio/goquery"

	"hubel/server/internal/ingest"
)

// parseCategory turns one category listing page into business-detail work plus
// the next listing pages. "Browse by category" chips are ignored: every
// category is already seeded from the index.
func (a *Adapter) parseCategory(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return ingest.Result{}, fmt.Errorf("hulunem: parse category %q: %w: %w", item.URL, err, ingest.ErrPermanent)
	}

	slug, currentPage := categoryURL(item.URL)
	if slug == "" {
		return ingest.Result{}, fmt.Errorf("hulunem: category url has no slug %q: %w", item.URL, ingest.ErrPermanent)
	}

	builder := newWorkBuilder()
	doc.Find(".ar-card").Each(func(_ int, card *goquery.Selection) {
		card.Find("a[href]").EachWithBreak(func(_ int, anchor *goquery.Selection) bool {
			href, _ := anchor.Attr("href")
			path, ok := detailPath(href)
			if !ok {
				return true
			}
			u, ok := a.resolveLink(href)
			if !ok {
				return false
			}
			builder.add(ingest.WorkItem{
				Kind:  KindDetail,
				URL:   u.String(),
				Key:   path,
				Depth: 3,
			})
			return false
		})
	})

	doc.Find("nav.ar-pages a[href]").Each(func(_ int, anchor *goquery.Selection) {
		href, _ := anchor.Attr("href")
		u, ok := a.resolveLink(href)
		if !ok || u.RawQuery != "" {
			return
		}
		nextSlug, page := categoryURL(u.String())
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

// categoryURL returns the category slug and page number from an absolute or
// relative listing URL.
func categoryURL(raw string) (string, int) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", 0
	}
	return categoryPage(u.Path)
}
