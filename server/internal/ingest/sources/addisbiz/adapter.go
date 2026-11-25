// Package addisbiz is the pure PageSource half of the AddisBiz directory
// crawler. It classifies directory URLs and extracts work items from index
// pages; detail extraction is added by Task 9.
package addisbiz

import (
	"fmt"

	"hubel/server/internal/ingest"
)

const (
	// BaseURL is the canonical origin used for seeds and absolute links.
	BaseURL = "https://addisbiz.com"
	// DirectoryPath is the path prefix of the business directory.
	DirectoryPath = "/business-directory"

	// KindIndex is a directory index page (root, sector, subcategory, or page).
	KindIndex = "index"
	// KindDetail is a business detail page.
	KindDetail = "detail"
)

// Adapter implements ingest.PageSource for addisbiz.com. It never fetches or
// writes: the page-crawl driver owns HTTP and persistence.
type Adapter struct{}

var _ ingest.PageSource = (*Adapter)(nil)

// New returns an AddisBiz page source adapter.
func New() *Adapter { return &Adapter{} }

// Name is the source registry name.
func (a *Adapter) Name() string { return "addisbiz" }

// Seeds returns the directory root. Sectors, subcategories, pagination, and
// featured details are discovered from its HTML.
func (a *Adapter) Seeds() []ingest.WorkItem {
	return []ingest.WorkItem{{
		Kind:     KindIndex,
		URL:      BaseURL + DirectoryPath + "/",
		Key:      "root",
		Depth:    0,
		Priority: 0,
	}}
}

// Parse dispatches one fetched page to the index or detail extractor.
func (a *Adapter) Parse(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	switch item.Kind {
	case KindIndex:
		return parseIndex(item, body)
	case KindDetail:
		return parseDetail(item, body)
	default:
		return ingest.Result{}, fmt.Errorf("addisbiz: unknown work kind %q: %w", item.Kind, ingest.ErrPermanent)
	}
}

// parseDetail is a placeholder until Task 9 adds detail extraction. Treating it
// as a permanent parse failure avoids silently publishing empty records.
func parseDetail(_ ingest.WorkItem, _ []byte) (ingest.Result, error) {
	return ingest.Result{}, fmt.Errorf("addisbiz: detail extraction not implemented: %w", ingest.ErrPermanent)
}
