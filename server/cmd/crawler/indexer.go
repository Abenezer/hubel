package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"hubel/server/internal/business"
	"hubel/server/internal/ingest"
)

// defaultReindexBatch is the page size used by the stale-record scan.
const defaultReindexBatch = 500

// businessGetter is the narrow repository view the indexer needs.
type businessGetter interface {
	GetByID(ctx context.Context, id uuid.UUID) (*business.Business, error)
}

// businessIndexer is the narrow search view the indexer needs.
type businessIndexer interface {
	Index(ctx context.Context, business *business.Business) error
}

// indexerStore is the narrow store view the indexer needs.
type indexerStore interface {
	MarkIndexed(ctx context.Context, source string, businessIDs []uuid.UUID) error
}

// reindexStore is the stale-record source for a reindex pass. It also owns the
// per-source advisory lock so reindex cannot race a live crawl.
type reindexStore interface {
	indexerStore
	StaleSourceRecords(ctx context.Context, source string, limit int) ([]uuid.UUID, error)
	TryLock(ctx context.Context, source string) (release func(), ok bool, err error)
}

// Indexer loads one canonical business, upserts its search document, and stamps
// the source record only after the index write succeeds. It implements
// ingest.Indexer for a single source.
type Indexer struct {
	Source   string
	Repo     businessGetter
	Searcher businessIndexer
	Store    indexerStore
}

var _ ingest.Indexer = (*Indexer)(nil)

// IndexBusiness indexes one business and records that its source record is no
// longer stale.
func (i *Indexer) IndexBusiness(ctx context.Context, businessID uuid.UUID) error {
	biz, err := i.Repo.GetByID(ctx, businessID)
	if err != nil {
		return fmt.Errorf("load business %s: %w", businessID, err)
	}
	if err := i.Searcher.Index(ctx, biz); err != nil {
		return fmt.Errorf("index business %s: %w", businessID, err)
	}
	if err := i.Store.MarkIndexed(ctx, i.Source, []uuid.UUID{businessID}); err != nil {
		return fmt.Errorf("mark business %s indexed: %w", businessID, err)
	}
	return nil
}

// Reindexer repairs the search index from business_source_records. It is
// source-generic: the caller supplies the source name and the stale-record
// query does the rest.
type Reindexer struct {
	Store    reindexStore
	Repo     businessGetter
	Searcher businessIndexer
	Log      zerolog.Logger
	Batch    int
}

// Run indexes stale records in batches until none remain or limit is reached.
// A record whose business disappeared between the scan and the read is stamped
// so it cannot block the scan forever.
func (r *Reindexer) Run(ctx context.Context, source string, limit int) (int, error) {
	release, ok, err := r.Store.TryLock(ctx, source)
	if err != nil {
		return 0, fmt.Errorf("reindex source %q: acquire lock: %w", source, err)
	}
	if !ok {
		return 0, fmt.Errorf("reindex: a crawl is running for source %q; run reindex after it finishes", source)
	}
	defer release()

	batch := r.Batch
	if batch <= 0 {
		batch = defaultReindexBatch
	}

	indexed := 0
	for {
		if err := ctx.Err(); err != nil {
			return indexed, err
		}

		size := batch
		if limit > 0 {
			remaining := limit - indexed
			if remaining <= 0 {
				return indexed, nil
			}
			if remaining < size {
				size = remaining
			}
		}

		ids, err := r.Store.StaleSourceRecords(ctx, source, size)
		if err != nil {
			return indexed, err
		}
		if len(ids) == 0 {
			return indexed, nil
		}

		indexer := &Indexer{
			Source:   source,
			Repo:     r.Repo,
			Searcher: r.Searcher,
			Store:    r.Store,
		}
		for _, id := range ids {
			err := indexer.IndexBusiness(ctx, id)
			if errors.Is(err, business.ErrNotFound) {
				// The business was deleted after the stale scan. Mark the
				// source record indexed so the same row is not returned again.
				r.Log.Warn().
					Str("source", source).
					Str("business_id", id.String()).
					Msg("business vanished before reindex; marking it indexed")
				if markErr := r.Store.MarkIndexed(ctx, source, []uuid.UUID{id}); markErr != nil {
					return indexed, markErr
				}
				continue
			}
			if err != nil {
				return indexed, err
			}
			indexed++
		}

		if len(ids) < size {
			return indexed, nil
		}
	}
}
