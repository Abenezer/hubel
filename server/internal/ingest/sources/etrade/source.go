package etrade

import (
	"context"
	"errors"

	"github.com/rs/zerolog"

	"hubel/server/internal/ingest"
)

// SourceConfig is everything the shared crawler CLI injects into the etrade
// source. The portal, store, and publisher are built by cmd/crawler so this
// package never opens its own pool or configures process-wide policy.
type SourceConfig struct {
	Portal    Portal
	Store     *PostgresStore
	Publisher ingest.Publisher
	Indexer   ingest.Indexer
	Worker    WorkerConfig
	Log       zerolog.Logger
}

// Source is etrade's ingest.Source implementation.
type Source struct {
	cfg SourceConfig
}

func NewSource(cfg SourceConfig) *Source {
	return &Source{cfg: cfg}
}

func (s *Source) Name() string { return "etrade" }

// Run starts the budgeted worker. The shared CLI resolves this source from the
// registry, so `crawler run --source etrade` needs no separate command path.
func (s *Source) Run(ctx context.Context, _ ingest.Deps) error {
	if s.cfg.Store == nil {
		return errors.New("etrade: store is not configured")
	}
	if s.cfg.Portal == nil {
		return errors.New("etrade: portal is not configured")
	}
	worker := NewWorker(s.cfg.Portal, s.cfg.Store, s.cfg.Publisher, s.cfg.Indexer, s.cfg.Worker)
	worker.log = s.cfg.Log
	return worker.Run(ctx)
}
