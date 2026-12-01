package main

import (
	"github.com/rs/zerolog"

	"hubel/server/internal/config"
	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/sources/addisbiz"
	"hubel/server/internal/ingest/sources/ethiojobs"
	"hubel/server/internal/ingest/sources/ethyp"
	"hubel/server/internal/ingest/sources/hulunem"
	"hubel/server/internal/ingest/sources/reporterjobs"
	"hubel/server/internal/ingest/sources/shegergebeta"
	ingeststore "hubel/server/internal/ingest/store"
)

// pageSourceSpec is everything the runtime needs to build one page-crawl
// source. eTrade is not here: it is job/range driven, not a PageSource, and
// keeps its own branch in newRuntime.
type pageSourceSpec struct {
	Name string

	// Adapter constructs the pure PageSource.
	Adapter func() ingest.PageSource

	// Budget reads the source's daily HTTP budget from config.
	Budget func(*config.Config) int64

	// RequiresContactURL marks sources whose robots policy needs a contact.
	RequiresContactURL bool

	// Directory marks employer-submitted display data: quality flags and TIN
	// suppression.
	Directory bool

	// RefreshOwnFields lets a newer profile replace its own values.
	RefreshOwnFields bool
}

// pageSourceSpecs is the single place a page source is registered. Adding one
// means a new adapter package and one row here.
var pageSourceSpecs = []pageSourceSpec{
	{
		Name:               "addisbiz",
		Adapter:            addisbizAdapter,
		Budget:             func(c *config.Config) int64 { return c.CrawlerDailyRequestBudget },
		RequiresContactURL: true,
		Directory:          true,
	},
	{
		Name:               "reporterjobs",
		Adapter:            reporterJobsAdapter,
		Budget:             func(c *config.Config) int64 { return c.ReporterJobsDailyRequestBudget },
		RequiresContactURL: true,
		Directory:          true,
		RefreshOwnFields:   true,
	},
	{
		Name:               "ethiojobs",
		Adapter:            ethioJobsAdapter,
		Budget:             func(c *config.Config) int64 { return c.EthioJobsDailyRequestBudget },
		RequiresContactURL: true,
		Directory:          true,
		RefreshOwnFields:   true,
	},
	{
		Name:               "ethyp",
		Adapter:            ethypAdapter,
		Budget:             func(c *config.Config) int64 { return c.EthypDailyRequestBudget },
		RequiresContactURL: true,
		Directory:          true,
		RefreshOwnFields:   true,
	},
	{
		Name:               "hulunem",
		Adapter:            hulunemAdapter,
		Budget:             func(c *config.Config) int64 { return c.HulunemDailyRequestBudget },
		RequiresContactURL: true,
		Directory:          true,
		RefreshOwnFields:   true,
	},
	{
		Name:               "shegergebeta",
		Adapter:            shegerGebetaAdapter,
		Budget:             func(c *config.Config) int64 { return c.ShegerGebetaDailyRequestBudget },
		RequiresContactURL: true,
		Directory:          true,
		RefreshOwnFields:   true,
	},
}

// pageSpec returns the spec for a registered page source.
func pageSpec(name string) (pageSourceSpec, bool) {
	for _, spec := range pageSourceSpecs {
		if spec.Name == name {
			return spec, true
		}
	}
	return pageSourceSpec{}, false
}

// pageDeps builds the shared deps for one page source. Every page source uses
// the shared crawler policy; only its name and daily budget differ.
func pageDeps(
	cfg *config.Config,
	spec pageSourceSpec,
	fetcher ingest.Fetcher,
	publisher ingest.Publisher,
	indexer ingest.Indexer,
	store *ingeststore.Postgres,
	log zerolog.Logger,
) ingest.Deps {
	return ingest.Deps{
		Fetch:   fetcher,
		Publish: publisher,
		Store:   store,
		Indexer: indexer,
		Log:     log,
		Config: ingest.Config{
			Source:                spec.Name,
			ContactURL:            cfg.CrawlerContactURL,
			MinInterval:           cfg.CrawlerMinInterval,
			MaxConcurrency:        cfg.CrawlerMaxConcurrency,
			HTTPTimeout:           cfg.CrawlerHTTPTimeout,
			MaxAttempts:           cfg.CrawlerMaxAttempts,
			LeaseTimeout:          cfg.CrawlerLeaseTimeout,
			MaxDepth:              cfg.CrawlerMaxDepth,
			DailyRequestBudget:    spec.Budget(cfg),
			Enabled:               cfg.CrawlerEnabled,
			SearchEnabled:         cfg.CrawlerSearchEnabled,
			MatchAutoLink:         cfg.MatchAutoLink,
			MatchReview:           cfg.MatchReview,
			MatchRejectMemoryDays: cfg.MatchRejectMemoryDays,
		},
	}
}

// The adapter constructors are wrapped so the table holds plain functions and
// the source packages stay free of registry knowledge.
func addisbizAdapter() ingest.PageSource     { return addisbiz.New() }
func reporterJobsAdapter() ingest.PageSource { return reporterjobs.New() }
func ethioJobsAdapter() ingest.PageSource    { return ethiojobs.New() }
func ethypAdapter() ingest.PageSource        { return ethyp.New() }
func hulunemAdapter() ingest.PageSource      { return hulunem.New() }
func shegerGebetaAdapter() ingest.PageSource { return shegergebeta.New() }
