package ethiojobs

import (
	"fmt"

	"hubel/server/internal/ingest"
)

// parseDetail is implemented in task 2. Until then it reports a permanent
// parse error so a dry run skips profiles instead of retrying them.
func (a *Adapter) parseDetail(item ingest.WorkItem, _ []byte) (ingest.Result, error) {
	return ingest.Result{}, fmt.Errorf("ethiojobs: detail parsing not implemented: %w", ingest.ErrPermanent)
}
