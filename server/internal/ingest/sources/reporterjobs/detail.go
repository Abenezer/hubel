package reporterjobs

import (
	"fmt"

	"hubel/server/internal/ingest"
)

// parseDetail is implemented in Task 8. Until then it reports a permanent
// parse error so a dry run skips detail pages instead of retrying them.
func (a *Adapter) parseDetail(item ingest.WorkItem, _ []byte) (ingest.Result, error) {
	return ingest.Result{}, fmt.Errorf("reporterjobs: detail parsing not implemented: %w", ingest.ErrPermanent)
}
