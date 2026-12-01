package hulunem

import "hubel/server/internal/ingest"

// workBuilder deduplicates discovered work by kind and key while preserving
// discovery order.
type workBuilder struct {
	seen  map[string]bool
	items []ingest.WorkItem
}

func newWorkBuilder() *workBuilder {
	return &workBuilder{seen: make(map[string]bool)}
}

func (b *workBuilder) add(item ingest.WorkItem) {
	key := item.Kind + "\x00" + item.Key
	if b.seen[key] {
		return
	}
	b.seen[key] = true
	b.items = append(b.items, item)
}

func (b *workBuilder) result() []ingest.WorkItem {
	if len(b.items) == 0 {
		return nil
	}
	return b.items
}
