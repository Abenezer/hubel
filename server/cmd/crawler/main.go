// Command crawler runs and operates the shared ingestion sources. It is a
// separate binary from the API: the API never calls a source.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
	"github.com/typesense/typesense-go/typesense"

	"hubel/server/internal/business"
	"hubel/server/internal/config"
	"hubel/server/internal/database"
	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/control"
	"hubel/server/internal/ingest/fetch"
	"hubel/server/internal/ingest/pagecrawl"
	"hubel/server/internal/ingest/publish"
	"hubel/server/internal/ingest/sources/etrade"
	ingeststore "hubel/server/internal/ingest/store"
)

// errUsage marks command-line mistakes: main exits with status 2 for these and
// status 1 for runtime failures.
var errUsage = errors.New("usage error")

// cliDeps is the process boundary: tests replace the config loader, database
// opener, and runtime builder so no live Postgres or network is required.
type cliDeps struct {
	LoadConfig func() (*config.Config, error)
	OpenDB     func(dsn string) (*pgxpool.Pool, error)
	Out        io.Writer
	Err        io.Writer
	Now        func() time.Time

	// NewRuntime is an optional test seam. When nil, run opens the database,
	// applies migrations when the command needs them, and builds the real
	// Postgres/Typesense/AddisBiz runtime selected by needs.
	NewRuntime func(
		ctx context.Context,
		cfg *config.Config,
		pool *pgxpool.Pool,
		opts pagecrawl.Options,
		needs runtimeNeeds,
	) (*cliRuntime, error)
}

// runtimeNeeds selects the parts of the write-path runtime a command needs.
// Operational commands must not build the publisher, fetcher, or indexer.
type runtimeNeeds uint16

const (
	needStore runtimeNeeds = 1 << iota
	needSources
	needRepository
	needSearcher
	needPublisher
	needFetcher
	needIndexer
	needReindexer
	needMigrations
)

func (n runtimeNeeds) has(need runtimeNeeds) bool { return n&need != 0 }

const (
	statusNeeds  = needStore | needSources
	retryNeeds   = needStore | needSources
	reindexNeeds = needStore | needSources | needRepository | needSearcher | needReindexer | needMigrations
	runNeeds     = needStore | needSources | needRepository | needSearcher | needPublisher | needFetcher | needIndexer | needMigrations
	// serveNeeds is the full run path plus the reindexer, so a queued reindex
	// command can execute without restarting the worker.
	serveNeeds = runNeeds | needReindexer
	// dryRunNeeds is deliberately just fetch and the source adapter: a dry
	// run never opens a transaction, applies migrations, or builds the write
	// path. Only config, the fetcher, and the AddisBiz adapter are needed.
	dryRunNeeds = needSources | needFetcher
)

// cliRuntime is everything a command needs after configuration and the pool
// are available.
type cliRuntime struct {
	Sources      map[string]ingest.Source
	Deps         ingest.Deps
	DepsBySource map[string]ingest.Deps
	LatestRun    func(ctx context.Context, source string) (*ingest.Run, error)
	Reindex      func(ctx context.Context, source string, limit int) (int, error)

	// Control-plane access used by the serve command. Nil in tests that only
	// exercise the one-shot commands.
	Control       control.Store
	Budgets       map[string]int64
	IncompleteRun func(ctx context.Context, source string) (*ingest.Run, error)
	RunStatus     func(ctx context.Context, runID uuid.UUID) (ingeststore.RunStatus, error)
	MarkRun       func(ctx context.Context, runID uuid.UUID, status string) error
	CancelRun     func(ctx context.Context, runID uuid.UUID) error
	Usage         func(ctx context.Context, source string, day time.Time) (int64, error)
	// Survey runs an etrade survey command. Nil for sources without one.
	Survey func(ctx context.Context, args json.RawMessage) (string, error)
	// BackfillCategories rebuilds categories from stored licence activity
	// groups. Nil for sources without one.
	BackfillCategories func(ctx context.Context, args json.RawMessage) (string, error)
}

func main() {
	deps := cliDeps{
		LoadConfig: config.Load,
		OpenDB: func(dsn string) (*pgxpool.Pool, error) {
			return database.NewDatabase(dsn, database.Config{
				MaxOpenConns:    10,
				MaxIdleConns:    2,
				ConnMaxLifetime: 5 * time.Minute,
			})
		},
		Out: os.Stdout,
		Err: os.Stderr,
		Now: time.Now,
	}

	if err := run(os.Args[1:], deps); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(exitCode(err))
	}
}

// exitCode maps errors to the documented process status: 2 for usage and 1 for
// runtime failures.
func exitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		return 2
	default:
		return 1
	}
}

// run parses one command and executes it. A cancelled context is the clean
// pause path owned by the page driver.
func run(args []string, deps cliDeps) error {
	deps = withDefaults(deps)

	if len(args) == 0 {
		return usagef("expected a command: run, serve, status, retry, reindex, survey, backfill-categories, or revalidate")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	command, rest := args[0], args[1:]
	switch command {
	case "run":
		return cmdRun(ctx, rest, deps)
	case "status":
		return cmdStatus(ctx, rest, deps)
	case "retry":
		return cmdRetry(ctx, rest, deps)
	case "reindex":
		return cmdReindex(ctx, rest, deps)
	case "serve":
		return cmdServe(ctx, rest, deps)
	case "survey":
		return cmdSurvey(ctx, rest, deps)
	case "backfill-categories":
		return cmdBackfillCategories(ctx, rest, deps)
	case "revalidate":
		return cmdRevalidate(ctx, rest, deps)
	default:
		return usagef("unknown command %q", command)
	}
}

func withDefaults(deps cliDeps) cliDeps {
	if deps.Out == nil {
		deps.Out = os.Stdout
	}
	if deps.Err == nil {
		deps.Err = os.Stderr
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	return deps
}

func usagef(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errUsage, fmt.Sprintf(format, args...))
}

func newFlagSet(name string, deps cliDeps) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(deps.Err)
	return fs
}

func parseFlags(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return usagef("%s: %v", fs.Name(), err)
	}
	if fs.NArg() > 0 {
		return usagef("%s: unexpected argument %q", fs.Name(), fs.Arg(0))
	}
	return nil
}

func loadConfig(deps cliDeps) (*config.Config, error) {
	if deps.LoadConfig == nil {
		return nil, errors.New("crawler: LoadConfig is not configured")
	}
	cfg, err := deps.LoadConfig()
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	return cfg, nil
}

// openRuntime builds (or, in tests, fakes) the runtime and returns a cleanup
// function that closes the pool.
func openRuntime(
	ctx context.Context,
	deps cliDeps,
	cfg *config.Config,
	opts pagecrawl.Options,
	needs runtimeNeeds,
) (*cliRuntime, func(), error) {
	if deps.NewRuntime != nil {
		rt, err := deps.NewRuntime(ctx, cfg, nil, opts, needs)
		if err != nil {
			return nil, func() {}, err
		}
		return rt, func() {}, nil
	}

	if deps.OpenDB == nil {
		return nil, func() {}, errors.New("crawler: OpenDB is not configured")
	}
	pool, err := deps.OpenDB(cfg.DatabaseURL)
	if err != nil {
		return nil, func() {}, fmt.Errorf("open database: %w", err)
	}
	closePool := func() { pool.Close() }

	if needs.has(needMigrations) {
		if err := database.RunMigrations(pool); err != nil {
			closePool()
			return nil, func() {}, fmt.Errorf("run migrations: %w", err)
		}
	}
	rt, err := newRuntime(ctx, cfg, pool, opts, needs)
	if err != nil {
		closePool()
		return nil, func() {}, err
	}
	return rt, closePool, nil
}

func newRuntime(
	ctx context.Context,
	cfg *config.Config,
	pool *pgxpool.Pool,
	opts pagecrawl.Options,
	needs runtimeNeeds,
) (*cliRuntime, error) {
	rt := &cliRuntime{
		Budgets:      make(map[string]int64, len(pageSourceSpecs)+1),
		DepsBySource: make(map[string]ingest.Deps, len(pageSourceSpecs)+1),
	}
	logger := zerolog.New(os.Stderr).With().Timestamp().Logger()

	var store *ingeststore.Postgres
	if needs.has(needStore) {
		store = ingeststore.New(pool)
		rt.LatestRun = store.LatestRun
		rt.Control = control.NewPostgres(pool)
		rt.IncompleteRun = store.IncompleteRun
		rt.RunStatus = store.RunStatus
		rt.MarkRun = store.MarkRun
		rt.CancelRun = store.CancelRun
		rt.Usage = store.Usage
	}

	var repo businessGetter
	if needs.has(needRepository) {
		repo = business.NewPostgresRepository(pool)
	}
	var searcher businessIndexer
	if needs.has(needSearcher) {
		searcher = business.NewTypesenseSearcher(
			typesense.NewClient(
				typesense.WithServer(cfg.TypesenseURL),
				typesense.WithAPIKey(cfg.TypesenseAPIKey),
			),
			"businesses",
		)
	}

	var fetcher ingest.Fetcher
	if needs.has(needFetcher) {
		fetcher = fetch.New(fetch.Config{
			UserAgent:   userAgent(cfg.CrawlerContactURL),
			MinInterval: cfg.CrawlerMinInterval,
			Timeout:     cfg.CrawlerHTTPTimeout,
			MaxAttempts: cfg.CrawlerMaxAttempts,
			Now:         opts.Now,
		})
	}

	if needs.has(needReindexer) {
		reindexer := &Reindexer{
			Store:    store,
			Repo:     repo,
			Searcher: searcher,
			Log:      logger,
		}
		rt.Reindex = reindexer.Run
	}

	if needs.has(needSources) {
		rt.Sources = make(map[string]ingest.Source, len(pageSourceSpecs)+1)
	}

	// One table drives every page-crawl source: budget, publisher, indexer,
	// deps, and the dry-run path. A new page source is a package plus one row.
	for _, spec := range pageSourceSpecs {
		rt.Budgets[spec.Name] = spec.Budget(cfg)

		var publisher ingest.Publisher
		if needs.has(needPublisher) {
			p, err := publish.New(ctx, pool, publish.Config{
				Source:           spec.Name,
				Directory:        spec.Directory,
				RefreshOwnFields: spec.RefreshOwnFields,
				AutoLink:         cfg.MatchAutoLink,
				Review:           cfg.MatchReview,
				RejectMemoryDays: cfg.MatchRejectMemoryDays,
			})
			if err != nil {
				return nil, fmt.Errorf("build %s publisher: %w", spec.Name, err)
			}
			publisher = p
		}

		var indexer ingest.Indexer
		if needs.has(needIndexer) {
			indexer = &Indexer{
				Source:   spec.Name,
				Repo:     repo,
				Searcher: searcher,
				Store:    store,
			}
		}

		rt.DepsBySource[spec.Name] = pageDeps(cfg, spec, fetcher, publisher, indexer, store, logger)
		if needs.has(needSources) {
			rt.Sources[spec.Name] = pagecrawl.New(spec.Adapter(), store, opts)
		}
	}

	// rt.Deps stays the AddisBiz default that serve and status fall back to.
	if addisbizDeps, ok := rt.DepsBySource["addisbiz"]; ok {
		rt.Deps = addisbizDeps
	}

	// eTrade is job/range driven, not a PageSource, so it keeps its own branch
	// and inserts into the maps the registry already populated.
	if store != nil {
		portalCfg := etradePortalConfig(cfg)

		var etradeFetcher ingest.Fetcher
		var etradePortal etrade.Portal
		if needs.has(needFetcher) {
			fetcher := etrade.NewFetcher(portalCfg)
			etradeFetcher = fetcher
			etradePortal = etrade.NewPortal(fetcher, portalCfg)
		}

		var etradePublisher ingest.Publisher
		if needs.has(needPublisher) {
			p, err := publish.New(ctx, pool, publish.Config{
				Source:           "etrade",
				AutoLink:         cfg.MatchAutoLink,
				Review:           cfg.MatchReview,
				RejectMemoryDays: cfg.MatchRejectMemoryDays,
				RefreshOwnFields: true,
				MergeHook:        etrade.MergeBusiness,
			})
			if err != nil {
				return nil, fmt.Errorf("build etrade publisher: %w", err)
			}
			etradePublisher = p
		}

		var etradeIndexer ingest.Indexer
		if needs.has(needIndexer) {
			etradeIndexer = &Indexer{
				Source:   "etrade",
				Repo:     repo,
				Searcher: searcher,
				Store:    store,
			}
		}

		etradeStore := etrade.NewPostgresStore(pool, store)
		etradeStore.SetBaseURL(cfg.EtradeBaseURL)
		etradeStore.SetDailyBudget(cfg.EtradeDailyRequestBudget)
		rt.Budgets["etrade"] = cfg.EtradeDailyRequestBudget
		rt.DepsBySource["etrade"] = ingest.Deps{
			Fetch:   etradeFetcher,
			Publish: etradePublisher,
			Store:   store,
			Indexer: etradeIndexer,
			Log:     logger,
			Config: ingest.Config{
				Source:                "etrade",
				ContactURL:            cfg.CrawlerContactURL,
				MinInterval:           cfg.EtradeMinInterval,
				MaxConcurrency:        cfg.EtradeMaxConcurrency,
				HTTPTimeout:           cfg.EtradeTimeout,
				MaxAttempts:           cfg.CrawlerMaxAttempts,
				DailyRequestBudget:    cfg.EtradeDailyRequestBudget,
				Enabled:               cfg.CrawlerEnabled,
				SearchEnabled:         cfg.CrawlerSearchEnabled,
				MatchAutoLink:         cfg.MatchAutoLink,
				MatchReview:           cfg.MatchReview,
				MatchRejectMemoryDays: cfg.MatchRejectMemoryDays,
			},
		}

		if needs.has(needSources) {
			rt.Sources["etrade"] = etrade.NewSource(etrade.SourceConfig{
				Portal:    etradePortal,
				Store:     etradeStore,
				Publisher: etradePublisher,
				Indexer:   etradeIndexer,
				Worker:    etradeWorkerConfig(cfg),
				Log:       logger,
			})
		}

		if etradePortal != nil {
			rt.Survey = func(ctx context.Context, args json.RawMessage) (string, error) {
				return runSurveyCommand(ctx, cfg, etradePortal, etradeStore, args)
			}
		}

		rt.BackfillCategories = func(ctx context.Context, args json.RawMessage) (string, error) {
			return runBackfillCategoriesCommand(ctx, pool, args)
		}
	}
	return rt, nil
}

// etradeWorkerConfig maps the etrade source overrides into the worker policy.
func etradeWorkerConfig(cfg *config.Config) etrade.WorkerConfig {
	return etrade.WorkerConfig{
		Enabled:                cfg.CrawlerEnabled,
		Budget:                 cfg.EtradeDailyRequestBudget,
		PriorityReserve:        int64(cfg.EtradePriorityReserve),
		StopAfterAbsent:        cfg.EtradeStopAfterAbsent,
		MaxConsecutiveFailures: cfg.EtradeMaxConsecutiveFailures,
		FailureBackoff:         cfg.EtradeFailureBackoff,
		RecheckFetched:         time.Duration(cfg.RecheckFetchedDays) * 24 * time.Hour,
		RecheckAbsent:          time.Duration(cfg.RecheckAbsentDays) * 24 * time.Hour,
		ClaimedRecheck:         time.Duration(cfg.ClaimedRecheckDays) * 24 * time.Hour,
		BaseURL:                cfg.EtradeBaseURL,
	}
}

func userAgent(contactURL string) string {
	const base = "HubelBot/1.0"
	contact := strings.TrimSpace(contactURL)
	if contact == "" {
		return base
	}
	return base + " (+" + contact + ")"
}

func resolveSource(rt *cliRuntime, name string) (ingest.Source, error) {
	if rt == nil || rt.Sources == nil {
		return nil, usagef("unknown source %q", name)
	}
	src, ok := rt.Sources[name]
	if !ok || src == nil {
		return nil, usagef("unknown source %q", name)
	}
	return src, nil
}

// cmdSurvey is a one-off operational command: it probes the portal, writes
// evidence, prints a report, and seeds ranges only with --seed.
func cmdSurvey(ctx context.Context, args []string, deps cliDeps) error {
	fs := newFlagSet("survey", deps)
	source := fs.String("source", "", "source registry name")
	seed := fs.Bool("seed", false, "insert the recommended ranges")
	samples := fs.Int("samples", 0, "samples per anchor (0 = config default)")
	refine := fs.Bool("refine", true, "bisect the dense/sparse boundary")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *source != "etrade" {
		return usagef("survey: --source must be etrade")
	}
	if *samples < 0 {
		return usagef("survey: --samples must not be negative")
	}

	cfg, err := loadConfig(deps)
	if err != nil {
		return err
	}
	if deps.OpenDB == nil {
		return errors.New("crawler: OpenDB is not configured")
	}

	pool, err := deps.OpenDB(cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer pool.Close()

	if err := database.RunMigrations(pool); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}

	samplesPerAnchor := *samples
	if samplesPerAnchor == 0 {
		samplesPerAnchor = cfg.SurveySamplesPerAnchor
	}

	portalCfg := etradePortalConfig(cfg)
	store := etrade.NewPostgresStore(pool, ingeststore.New(pool))
	report, err := etrade.RunSurvey(ctx,
		etrade.NewPortal(etrade.NewFetcher(portalCfg), portalCfg),
		store,
		etrade.SurveyConfig{
			SamplesPerAnchor:   samplesPerAnchor,
			MinHitRate:         cfg.SurveyMinHitRate,
			MaxRangeWidth:      cfg.EtradeMaxRangeWidth,
			DailyRequestBudget: int(cfg.EtradeDailyRequestBudget),
			RefineBoundary:     *refine,
			Seed:               *seed,
		},
	)
	if err != nil {
		return err
	}

	encoder := json.NewEncoder(deps.Out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}

// surveyArgs is a survey command after config defaults are applied.
type surveyArgs struct {
	Anchors    []int64
	Samples    int
	MinHitRate float64
	Refine     bool
	Seed       bool
}

type surveyArgsPayload struct {
	Anchors    []int64 `json:"anchors"`
	Samples    int     `json:"samples"`
	MinHitRate float64 `json:"min_hit_rate"`
	Refine     *bool   `json:"refine"`
	Seed       *bool   `json:"seed"`
}

// parseSurveyArgs resolves a command payload against the survey defaults.
func parseSurveyArgs(raw json.RawMessage, cfg *config.Config) (surveyArgs, error) {
	var payload surveyArgsPayload
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &payload); err != nil {
			return surveyArgs{}, fmt.Errorf("survey: invalid args: %w", err)
		}
	}
	if len(payload.Anchors) > etrade.MaxSurveyAnchors {
		return surveyArgs{}, fmt.Errorf("survey: at most %d anchors", etrade.MaxSurveyAnchors)
	}
	for _, anchor := range payload.Anchors {
		if anchor < 0 || anchor > etrade.MaxTINValue {
			return surveyArgs{}, fmt.Errorf("survey: anchor %d is outside the TIN space", anchor)
		}
	}

	samples := payload.Samples
	if samples == 0 {
		samples = cfg.SurveySamplesPerAnchor
	}
	if samples <= 0 || samples > etrade.MaxSurveySamples {
		return surveyArgs{}, fmt.Errorf("survey: samples must be between 1 and %d", etrade.MaxSurveySamples)
	}

	rate := payload.MinHitRate
	if rate == 0 {
		rate = cfg.SurveyMinHitRate
	}
	if rate <= 0 || rate > 1 {
		return surveyArgs{}, fmt.Errorf("survey: min_hit_rate must be between 0 and 1")
	}

	args := surveyArgs{
		Anchors:    payload.Anchors,
		Samples:    samples,
		MinHitRate: rate,
		Refine:     true,
		Seed:       true,
	}
	if payload.Refine != nil {
		args.Refine = *payload.Refine
	}
	if payload.Seed != nil {
		args.Seed = *payload.Seed
	}
	return args, nil
}

type surveyReportSummary struct {
	Requests int                   `json:"requests"`
	Anchors  []surveyAnchorSummary `json:"anchors"`
	Ranges   []surveyRangeSummary  `json:"ranges"`
}

type surveyAnchorSummary struct {
	Anchor  int64   `json:"anchor"`
	HitRate float64 `json:"hit_rate"`
}

type surveyRangeSummary struct {
	Name     string `json:"name"`
	StartTIN int64  `json:"start_tin"`
	EndTIN   int64  `json:"end_tin"`
}

// runSurveyCommand executes one queued survey and returns a compact report for
// the command journal.
func runSurveyCommand(ctx context.Context, cfg *config.Config, portal etrade.Portal, store *etrade.PostgresStore, raw json.RawMessage) (string, error) {
	args, err := parseSurveyArgs(raw, cfg)
	if err != nil {
		return "", err
	}

	report, err := etrade.RunSurvey(ctx, portal, store, etrade.SurveyConfig{
		Anchors:            args.Anchors,
		SamplesPerAnchor:   args.Samples,
		MinHitRate:         args.MinHitRate,
		MaxRangeWidth:      cfg.EtradeMaxRangeWidth,
		DailyRequestBudget: int(cfg.EtradeDailyRequestBudget),
		RefineBoundary:     args.Refine,
		Seed:               args.Seed,
	})
	if err != nil {
		return "", err
	}

	summary := surveyReportSummary{
		Requests: report.Requests,
		Anchors:  make([]surveyAnchorSummary, 0, len(report.Anchors)),
		Ranges:   make([]surveyRangeSummary, 0, len(report.Ranges)),
	}
	for _, anchor := range report.Anchors {
		summary.Anchors = append(summary.Anchors, surveyAnchorSummary{
			Anchor: anchor.Anchor, HitRate: anchor.HitRate,
		})
	}
	for _, rng := range report.Ranges {
		summary.Ranges = append(summary.Ranges, surveyRangeSummary{
			Name: rng.Name, StartTIN: rng.StartTIN, EndTIN: rng.EndTIN,
		})
	}

	payload, err := json.Marshal(summary)
	if err != nil {
		return "", fmt.Errorf("survey: encode report: %w", err)
	}
	return string(payload), nil
}

// etradePortalConfig maps the shared config into the etrade source overrides.
func etradePortalConfig(cfg *config.Config) etrade.PortalConfig {
	return etrade.PortalConfig{
		BaseURL:            cfg.EtradeBaseURL,
		UserAgent:          cfg.EtradeUserAgent,
		CAFile:             cfg.EtradeCAFile,
		InsecureSkipVerify: cfg.EtradeInsecureSkipVerify,
		MinInterval:        cfg.EtradeMinInterval,
		Timeout:            cfg.EtradeTimeout,
		MaxAttempts:        cfg.CrawlerMaxAttempts,
	}
}

// runBackfillCategoriesCommand rebuilds etrade categories from the activity
// groups already stored in business_licenses. It never calls the portal.
func runBackfillCategoriesCommand(ctx context.Context, pool *pgxpool.Pool, raw json.RawMessage) (string, error) {
	var args struct {
		ChunkSize int `json:"chunk_size"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("backfill_categories: invalid args: %w", err)
		}
	}
	report, err := etrade.BackfillCategories(ctx, pool, args.ChunkSize)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("updated %d categories across %d businesses (%d without activities)",
		report.Categories, report.Businesses, report.Skipped), nil
}

// cmdRevalidate enqueues every probe whose next_attempt_at is due. It is the
// nightly gap-filler; `run` also picks these jobs up.
func cmdRevalidate(ctx context.Context, args []string, deps cliDeps) error {
	fs := newFlagSet("revalidate", deps)
	source := fs.String("source", "", "source registry name")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *source != "etrade" {
		return usagef("revalidate: --source must be etrade")
	}

	cfg, err := loadConfig(deps)
	if err != nil {
		return err
	}
	if deps.OpenDB == nil {
		return errors.New("crawler: OpenDB is not configured")
	}
	pool, err := deps.OpenDB(cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer pool.Close()

	if err := database.RunMigrations(pool); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}

	store := etrade.NewPostgresStore(pool, ingeststore.New(pool))
	enqueued, err := store.EnqueueDueTINs(ctx)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(deps.Out, "enqueued %d due TIN(s) for source etrade\n", enqueued)
	return err
}

// cmdBackfillCategories is the one-shot equivalent of the crawler page's
// Update data button. It reads existing licences, so it makes no portal calls.
func cmdBackfillCategories(ctx context.Context, args []string, deps cliDeps) error {
	fs := newFlagSet("backfill-categories", deps)
	source := fs.String("source", "", "source registry name")
	chunkSize := fs.Int("chunk-size", 500, "businesses per transaction")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *source != "etrade" {
		return usagef("backfill-categories: --source must be etrade")
	}
	if *chunkSize <= 0 {
		return usagef("backfill-categories: --chunk-size must be positive")
	}

	cfg, err := loadConfig(deps)
	if err != nil {
		return err
	}
	rt, closeRuntime, err := openRuntime(ctx, deps, cfg, pagecrawl.Options{}, needStore|needMigrations)
	if err != nil {
		return err
	}
	defer closeRuntime()
	if rt.BackfillCategories == nil {
		return errors.New("backfill-categories: not configured for etrade")
	}

	payload, err := json.Marshal(map[string]int{"chunk_size": *chunkSize})
	if err != nil {
		return fmt.Errorf("backfill-categories: encode args: %w", err)
	}
	out, err := rt.BackfillCategories(ctx, payload)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(deps.Out, out)
	return err
}

func cmdRun(ctx context.Context, args []string, deps cliDeps) error {
	fs := newFlagSet("run", deps)
	source := fs.String("source", "", "source registry name")
	resume := fs.String("resume", "", "run id to resume")
	fresh := fs.Bool("new", false, "start a new run")
	dryRun := fs.Bool("dry-run", false, "fetch and print records without writing")
	maxDetails := fs.Int("max-details", 0, "maximum detail pages (0 = no limit)")
	maxRequests := fs.Int("max-requests", 0, "maximum HTTP requests (0 = no limit)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *source == "" {
		return usagef("run requires --source")
	}
	if *resume != "" && *fresh {
		return usagef("run: --resume and --new are mutually exclusive")
	}
	if *maxDetails < 0 || *maxRequests < 0 {
		return usagef("run: --max-details and --max-requests must not be negative")
	}
	if *source == "etrade" {
		// The etrade worker is job/range driven; the page crawler flags do
		// not apply. Reject them instead of silently ignoring them.
		if *dryRun {
			return usagef("run: --dry-run is not supported for source etrade")
		}
		if *resume != "" || *fresh {
			return usagef("run: --resume and --new are not supported for source etrade")
		}
		if *maxDetails != 0 || *maxRequests != 0 {
			return usagef("run: --max-details and --max-requests are not supported for source etrade; use ETRADE_DAILY_REQUEST_BUDGET")
		}
	}

	cfg, err := loadConfig(deps)
	if err != nil {
		return err
	}
	if spec, ok := pageSpec(*source); ok && spec.RequiresContactURL &&
		strings.TrimSpace(cfg.CrawlerContactURL) == "" {
		return usagef("run: CRAWLER_CONTACT_URL is required for %s", *source)
	}

	opts := pagecrawl.Options{
		DryRun:      *dryRun,
		MaxDetails:  *maxDetails,
		MaxRequests: *maxRequests,
		Now:         deps.Now,
	}
	switch {
	case *resume != "":
		runID, err := uuid.Parse(*resume)
		if err != nil {
			return usagef("run: invalid --resume run id %q", *resume)
		}
		opts.Mode = "resume"
		opts.RunID = runID
	case *fresh:
		opts.Mode = "new"
	}

	needs := runNeeds
	if *dryRun {
		needs = dryRunNeeds
	}
	rt, closeRuntime, err := openRuntime(ctx, deps, cfg, opts, needs)
	if err != nil {
		return err
	}
	defer closeRuntime()

	src, err := resolveSource(rt, *source)
	if err != nil {
		return err
	}

	runDeps := rt.Deps
	if perSource, ok := rt.DepsBySource[*source]; ok {
		runDeps = perSource
	}
	return src.Run(ctx, runDeps)
}
