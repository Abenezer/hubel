// Command crawler runs and operates the shared ingestion sources. It is a
// separate binary from the API: the API never calls a source.
package main

import (
	"context"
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
	"hubel/server/internal/ingest/fetch"
	"hubel/server/internal/ingest/pagecrawl"
	"hubel/server/internal/ingest/publish"
	"hubel/server/internal/ingest/sources/addisbiz"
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
	// runs migrations, and builds the real Postgres/Typesense/AddisBiz runtime.
	NewRuntime func(
		ctx context.Context,
		cfg *config.Config,
		pool *pgxpool.Pool,
		opts pagecrawl.Options,
	) (*cliRuntime, error)
}

// cliRuntime is everything a command needs after configuration and the pool
// are available.
type cliRuntime struct {
	Sources   map[string]ingest.Source
	Deps      ingest.Deps
	LatestRun func(ctx context.Context, source string) (*ingest.Run, error)
	Reindex   func(ctx context.Context, source string, limit int) (int, error)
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
		return usagef("expected a command: run, status, retry, or reindex")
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
	case "survey", "revalidate":
		return usagef("%s is reserved for the etrade source", command)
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
) (*cliRuntime, func(), error) {
	if deps.NewRuntime != nil {
		rt, err := deps.NewRuntime(ctx, cfg, nil, opts)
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

	if err := database.RunMigrations(pool); err != nil {
		closePool()
		return nil, func() {}, fmt.Errorf("run migrations: %w", err)
	}
	rt, err := newRuntime(ctx, cfg, pool, opts)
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
) (*cliRuntime, error) {
	store := ingeststore.New(pool)

	publisher, err := publish.New(ctx, pool, publish.Config{
		Source:           "addisbiz",
		AutoLink:         cfg.MatchAutoLink,
		Review:           cfg.MatchReview,
		RejectMemoryDays: cfg.MatchRejectMemoryDays,
	})
	if err != nil {
		return nil, fmt.Errorf("build publisher: %w", err)
	}

	repo := business.NewPostgresRepository(pool)
	searcher := business.NewTypesenseSearcher(
		typesense.NewClient(
			typesense.WithServer(cfg.TypesenseURL),
			typesense.WithAPIKey(cfg.TypesenseAPIKey),
		),
		"businesses",
	)

	logger := zerolog.New(os.Stderr).With().Timestamp().Logger()
	fetcher := fetch.New(fetch.Config{
		UserAgent:   userAgent(cfg.CrawlerContactURL),
		MinInterval: cfg.CrawlerMinInterval,
		Timeout:     cfg.CrawlerHTTPTimeout,
		MaxAttempts: cfg.CrawlerMaxAttempts,
		Now:         opts.Now,
	})

	indexer := &Indexer{
		Source:   "addisbiz",
		Repo:     repo,
		Searcher: searcher,
		Store:    store,
	}
	reindexer := &Reindexer{
		Store:    store,
		Repo:     repo,
		Searcher: searcher,
		Log:      logger,
	}

	deps := ingest.Deps{
		Fetch:   fetcher,
		Publish: publisher,
		Store:   store,
		Indexer: indexer,
		Log:     logger,
		Config: ingest.Config{
			Source:                "addisbiz",
			ContactURL:            cfg.CrawlerContactURL,
			MinInterval:           cfg.CrawlerMinInterval,
			MaxConcurrency:        cfg.CrawlerMaxConcurrency,
			HTTPTimeout:           cfg.CrawlerHTTPTimeout,
			MaxAttempts:           cfg.CrawlerMaxAttempts,
			LeaseTimeout:          cfg.CrawlerLeaseTimeout,
			MaxDepth:              cfg.CrawlerMaxDepth,
			DailyRequestBudget:    cfg.CrawlerDailyRequestBudget,
			Enabled:               cfg.CrawlerEnabled,
			SearchEnabled:         cfg.CrawlerSearchEnabled,
			MatchAutoLink:         cfg.MatchAutoLink,
			MatchReview:           cfg.MatchReview,
			MatchRejectMemoryDays: cfg.MatchRejectMemoryDays,
		},
	}

	return &cliRuntime{
		Sources: map[string]ingest.Source{
			"addisbiz": pagecrawl.New(addisbiz.New(), store, opts),
		},
		Deps:      deps,
		LatestRun: store.LatestRun,
		Reindex:   reindexer.Run,
	}, nil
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

	cfg, err := loadConfig(deps)
	if err != nil {
		return err
	}
	if strings.TrimSpace(cfg.CrawlerContactURL) == "" {
		return usagef("run: CRAWLER_CONTACT_URL is required")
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

	rt, closeRuntime, err := openRuntime(ctx, deps, cfg, opts)
	if err != nil {
		return err
	}
	defer closeRuntime()

	src, err := resolveSource(rt, *source)
	if err != nil {
		return err
	}
	return src.Run(ctx, rt.Deps)
}
