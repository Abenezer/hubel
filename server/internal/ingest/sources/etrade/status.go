package etrade

import (
	"context"
	"errors"

	"hubel/server/internal/ingest"
)

// SourceStatus is the etrade Reporter capability: probe counts, today's
// budget, ranges, heartbeat, and recent failures. It needs no crawl run id.
func (s *Source) SourceStatus(ctx context.Context) (any, error) {
	if s.cfg.Store == nil {
		return nil, errors.New("etrade: store is not configured")
	}
	return s.cfg.Store.Status(ctx)
}

// SourceRetry requeues every probe whose next_attempt_at is due. It is the
// etrade equivalent of resetting failed crawl_work rows.
func (s *Source) SourceRetry(ctx context.Context) (int64, error) {
	if s.cfg.Store == nil {
		return 0, errors.New("etrade: store is not configured")
	}
	return s.cfg.Store.EnqueueDueTINs(ctx)
}

// Revalidate is the nightly gap-filler behind `crawler revalidate`.
func (s *Source) Revalidate(ctx context.Context) (int64, error) {
	return s.SourceRetry(ctx)
}

var (
	_ ingest.SourceReporter = (*Source)(nil)
	_ ingest.SourceRetrier  = (*Source)(nil)
)
