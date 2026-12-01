package hulunem

import (
	"bytes"
	"fmt"

	"github.com/PuerkitoBio/goquery"

	"hubel/server/internal/ingest"
)

// parseIndex turns the complete category index into one category work item per
// root category path.
func (a *Adapter) parseIndex(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return ingest.Result{}, fmt.Errorf("hulunem: parse index %q: %w: %w", item.URL, err, ingest.ErrPermanent)
	}

	builder := newWorkBuilder()
	doc.Find(`a[href*="/place/category/"]`).Each(func(_ int, anchor *goquery.Selection) {
		href, _ := anchor.Attr("href")
		slug, ok := categorySlug(href)
		if !ok {
			return
		}
		u, ok := a.resolveLink(href)
		if !ok {
			return
		}
		builder.add(ingest.WorkItem{
			Kind:  KindCategory,
			URL:   u.String(),
			Key:   "cat:" + slug,
			Depth: 1,
		})
	})
	return ingest.Result{Next: builder.result()}, nil
}
