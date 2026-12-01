package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/business"
	"hubel/server/internal/config"
	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/pagecrawl"
)

var testNow = time.Date(2027, 1, 15, 10, 0, 0, 0, time.UTC)

// --- deps helpers -----------------------------------------------------------

type runtimeCapture struct {
	calls int
	opts  pagecrawl.Options
	needs runtimeNeeds
}

func testConfig() *config.Config {
	return &config.Config{
		CrawlerContactURL:              "https://example.test/bot",
		CrawlerMinInterval:             time.Second,
		CrawlerMaxConcurrency:          1,
		CrawlerHTTPTimeout:             30 * time.Second,
		CrawlerMaxAttempts:             3,
		CrawlerLeaseTimeout:            15 * time.Minute,
		CrawlerMaxDepth:                6,
		CrawlerDailyRequestBudget:      100000,
		ReporterJobsDailyRequestBudget: 100000,
		EthioJobsDailyRequestBudget:    100000,
		EthypDailyRequestBudget:        100000,
		HulunemDailyRequestBudget:      100000,
		ShegerGebetaDailyRequestBudget: 100000,
		CrawlerEnabled:                 true,
		CrawlerSearchEnabled:           true,
	}
}

func testCLIDeps(t *testing.T, cfg *config.Config, rt *cliRuntime) (cliDeps, *runtimeCapture) {
	t.Helper()
	capture := &runtimeCapture{}
	deps := cliDeps{
		LoadConfig: func() (*config.Config, error) { return cfg, nil },
		OpenDB: func(string) (*pgxpool.Pool, error) {
			t.Fatal("unit tests must not open a database")
			return nil, nil
		},
		Out: &bytes.Buffer{},
		Err: &bytes.Buffer{},
		Now: func() time.Time { return testNow },
		NewRuntime: func(_ context.Context, _ *config.Config, _ *pgxpool.Pool, opts pagecrawl.Options, needs runtimeNeeds) (*cliRuntime, error) {
			capture.calls++
			capture.opts = opts
			capture.needs = needs
			return rt, nil
		},
	}
	return deps, capture
}

func outBuffer(deps cliDeps) *bytes.Buffer {
	return deps.Out.(*bytes.Buffer)
}

// --- fake sources -----------------------------------------------------------

type plainSource struct {
	name string
}

func (s *plainSource) Name() string { return s.name }

func (s *plainSource) Run(context.Context, ingest.Deps) error { return nil }

type fakeSource struct {
	mu sync.Mutex

	name string

	runCalls []ingest.Deps
	runErr   error

	statusCalls  []uuid.UUID
	statusResult any
	statusErr    error

	retryCalls []uuid.UUID
	retryCount int64
	retryErr   error
}

func (s *fakeSource) Name() string { return s.name }

func (s *fakeSource) Run(_ context.Context, deps ingest.Deps) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runCalls = append(s.runCalls, deps)
	return s.runErr
}

func (s *fakeSource) Status(_ context.Context, runID uuid.UUID) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.statusCalls = append(s.statusCalls, runID)
	return s.statusResult, s.statusErr
}

func (s *fakeSource) Retry(_ context.Context, runID uuid.UUID) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retryCalls = append(s.retryCalls, runID)
	return s.retryCount, s.retryErr
}

func (s *fakeSource) runCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.runCalls)
}

// --- run tests --------------------------------------------------------------

func TestRunRequiresSource(t *testing.T) {
	deps, capture := testCLIDeps(t, testConfig(), &cliRuntime{})

	err := run([]string{"run"}, deps)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUsage)
	assert.Equal(t, 0, capture.calls, "usage errors must not build a runtime")
}

func TestUnknownSourceIsUsageError(t *testing.T) {
	src := &fakeSource{name: "addisbiz"}
	rt := &cliRuntime{Sources: map[string]ingest.Source{"addisbiz": src}}
	deps, capture := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"run", "--source", "nope"}, deps)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUsage)
	assert.Equal(t, 1, capture.calls, "the runtime resolves the registry")
	assert.Equal(t, 0, src.runCount())
}

func TestRunDispatchesSourceRun(t *testing.T) {
	src := &fakeSource{name: "addisbiz"}
	rt := &cliRuntime{
		Sources: map[string]ingest.Source{"addisbiz": src},
		Deps:    ingest.Deps{Log: zerolog.Nop()},
	}
	deps, capture := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"run", "--source", "addisbiz"}, deps)

	require.NoError(t, err)
	require.Equal(t, 1, src.runCount())
	assert.Equal(t, 1, capture.calls)
	assert.Empty(t, capture.opts.Mode, "without --resume/--new the source decides")
	assert.False(t, capture.opts.DryRun)
	assert.Equal(t, 0, capture.opts.MaxDetails)
	assert.Equal(t, 0, capture.opts.MaxRequests)
}

func TestRunPassesSmokeTestFlags(t *testing.T) {
	src := &fakeSource{name: "addisbiz"}
	rt := &cliRuntime{Sources: map[string]ingest.Source{"addisbiz": src}}
	deps, capture := testCLIDeps(t, testConfig(), rt)

	err := run([]string{
		"run", "--source", "addisbiz",
		"--dry-run", "--max-details", "20", "--max-requests", "50",
	}, deps)

	require.NoError(t, err)
	assert.True(t, capture.opts.DryRun)
	assert.Equal(t, 20, capture.opts.MaxDetails)
	assert.Equal(t, 50, capture.opts.MaxRequests)
}

func TestRunRefusesIncompleteRunWithoutResumeOrNew(t *testing.T) {
	runID := uuid.New()
	src := &fakeSource{
		name: "addisbiz",
		runErr: fmt.Errorf(
			"pagecrawl: source %q already has incomplete run %s; resume it with --resume or start a fresh run with --new",
			"addisbiz", runID,
		),
	}
	rt := &cliRuntime{Sources: map[string]ingest.Source{"addisbiz": src}}
	deps, capture := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"run", "--source", "addisbiz"}, deps)

	require.Error(t, err)
	assert.Contains(t, err.Error(), runID.String())
	assert.NotErrorIs(t, err, errUsage, "an existing run is a runtime refusal, not a usage error")
	assert.Empty(t, capture.opts.Mode, "the driver must report the incomplete run")
}

func TestRunResumeUsesExistingRun(t *testing.T) {
	runID := uuid.New()
	src := &fakeSource{name: "addisbiz"}
	rt := &cliRuntime{Sources: map[string]ingest.Source{"addisbiz": src}}
	deps, capture := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"run", "--source", "addisbiz", "--resume", runID.String()}, deps)

	require.NoError(t, err)
	assert.Equal(t, "resume", capture.opts.Mode)
	assert.Equal(t, runID, capture.opts.RunID)
	assert.Equal(t, 1, src.runCount())
}

func TestRunNewStartsFreshRun(t *testing.T) {
	src := &fakeSource{name: "addisbiz"}
	rt := &cliRuntime{Sources: map[string]ingest.Source{"addisbiz": src}}
	deps, capture := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"run", "--source", "addisbiz", "--new"}, deps)

	require.NoError(t, err)
	assert.Equal(t, "new", capture.opts.Mode)
}

func TestRunRejectsResumeAndNewTogether(t *testing.T) {
	deps, capture := testCLIDeps(t, testConfig(), &cliRuntime{})

	err := run([]string{
		"run", "--source", "addisbiz",
		"--resume", uuid.NewString(), "--new",
	}, deps)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUsage)
	assert.Equal(t, 0, capture.calls)
}

func TestLoadConfigRequiresContactURLForRun(t *testing.T) {
	cfg := testConfig()
	cfg.CrawlerContactURL = ""
	deps, capture := testCLIDeps(t, cfg, &cliRuntime{})

	err := run([]string{"run", "--source", "addisbiz"}, deps)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "CRAWLER_CONTACT_URL")
	assert.ErrorIs(t, err, errUsage)
	assert.Equal(t, 0, capture.calls, "the runtime must not be built without a contact URL")
}

func TestSurveyRevalidateAndBackfillAreUsageErrors(t *testing.T) {
	for _, command := range []string{"survey", "revalidate", "backfill-categories"} {
		t.Run(command, func(t *testing.T) {
			deps, _ := testCLIDeps(t, testConfig(), &cliRuntime{})
			err := run([]string{command, "--source", "addisbiz"}, deps)
			require.Error(t, err)
			assert.ErrorIs(t, err, errUsage)
		})
	}
}

func TestBackfillCategoriesRunsOneShot(t *testing.T) {
	rt := &cliRuntime{}
	var gotArgs string
	rt.BackfillCategories = func(_ context.Context, args json.RawMessage) (string, error) {
		gotArgs = string(args)
		return "updated 4 categories across 2 businesses (0 without activities)", nil
	}
	deps, capture := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"backfill-categories", "--source", "etrade", "--chunk-size", "25"}, deps)
	require.NoError(t, err)
	assert.Equal(t, 1, capture.calls)
	assert.Equal(t, needStore|needMigrations, capture.needs)
	assert.JSONEq(t, `{"chunk_size":25}`, gotArgs)
	assert.Contains(t, outBuffer(deps).String(), "updated 4 categories")
}

func TestRunRejectsPageCrawlFlagsForEtrade(t *testing.T) {
	cases := map[string][]string{
		"--dry-run":      {"run", "--source", "etrade", "--dry-run"},
		"--new":          {"run", "--source", "etrade", "--new"},
		"--max-details":  {"run", "--source", "etrade", "--max-details", "5"},
		"--max-requests": {"run", "--source", "etrade", "--max-requests", "5"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			deps, capture := testCLIDeps(t, testConfig(), &cliRuntime{})
			err := run(args, deps)
			require.Error(t, err)
			assert.ErrorIs(t, err, errUsage)
			assert.Contains(t, err.Error(), "not supported for source etrade")
			assert.Zero(t, capture.calls, "the runtime must not be built for a rejected invocation")
		})
	}
}

func TestExitCode(t *testing.T) {
	assert.Equal(t, 0, exitCode(nil))
	assert.Equal(t, 2, exitCode(errUsage))
	assert.Equal(t, 2, exitCode(usagef("bad flag")))
	assert.Equal(t, 1, exitCode(fmt.Errorf("database down")))
}

// --- reindex test -----------------------------------------------------------

type fakeSourceRecord struct {
	businessID uuid.UUID
	indexedAt  *time.Time
	appliedAt  time.Time
}

type fakeReindexStore struct {
	records  []fakeSourceRecord
	marked   map[uuid.UUID]bool
	lockHeld bool
}

func (s *fakeReindexStore) TryLock(context.Context, string) (func(), bool, error) {
	if s.lockHeld {
		return nil, false, nil
	}
	return func() {}, true, nil
}

func (s *fakeReindexStore) StaleSourceRecords(_ context.Context, _ string, limit int) ([]uuid.UUID, error) {
	ids := make([]uuid.UUID, 0, limit)
	for _, record := range s.records {
		if s.marked[record.businessID] {
			continue
		}
		stale := record.indexedAt == nil || record.indexedAt.Before(record.appliedAt)
		if !stale {
			continue
		}
		ids = append(ids, record.businessID)
		if limit > 0 && len(ids) >= limit {
			break
		}
	}
	return ids, nil
}

func (s *fakeReindexStore) MarkIndexed(_ context.Context, _ string, businessIDs []uuid.UUID) error {
	for _, id := range businessIDs {
		s.marked[id] = true
	}
	return nil
}

type fakeBusinessGetter struct {
	businesses map[uuid.UUID]*business.Business
}

func (g *fakeBusinessGetter) GetByID(_ context.Context, id uuid.UUID) (*business.Business, error) {
	biz, ok := g.businesses[id]
	if !ok {
		return nil, business.ErrNotFound
	}
	return biz, nil
}

type fakeBusinessIndexer struct {
	indexed []uuid.UUID
}

func (i *fakeBusinessIndexer) Index(_ context.Context, biz *business.Business) error {
	i.indexed = append(i.indexed, biz.ID)
	return nil
}

func TestReindexPicksStaleSourceRecords(t *testing.T) {
	staleNeverIndexed := uuid.New()
	staleAfterUpdate := uuid.New()
	fresh := uuid.New()

	applied := testNow.Add(-time.Hour)
	older := applied.Add(-time.Minute)
	newer := applied.Add(time.Minute)

	store := &fakeReindexStore{
		records: []fakeSourceRecord{
			{businessID: staleNeverIndexed, appliedAt: applied},
			{businessID: staleAfterUpdate, indexedAt: &older, appliedAt: applied},
			{businessID: fresh, indexedAt: &newer, appliedAt: applied},
		},
		marked: map[uuid.UUID]bool{},
	}
	repo := &fakeBusinessGetter{businesses: map[uuid.UUID]*business.Business{
		staleNeverIndexed: {ID: staleNeverIndexed, RegisteredName: "NEVER INDEXED"},
		staleAfterUpdate:  {ID: staleAfterUpdate, RegisteredName: "STALE"},
		fresh:             {ID: fresh, RegisteredName: "FRESH"},
	}}
	searcher := &fakeBusinessIndexer{}
	reindexer := &Reindexer{Store: store, Repo: repo, Searcher: searcher, Log: zerolog.Nop()}

	src := &fakeSource{name: "addisbiz"}
	rt := &cliRuntime{
		Sources: map[string]ingest.Source{"addisbiz": src},
		Reindex: reindexer.Run,
	}
	deps, _ := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"reindex", "--source", "addisbiz"}, deps)

	require.NoError(t, err)
	assert.ElementsMatch(t, []uuid.UUID{staleNeverIndexed, staleAfterUpdate}, searcher.indexed)
	assert.NotContains(t, searcher.indexed, fresh, "records indexed after the applied payload are left alone")
	assert.True(t, store.marked[staleNeverIndexed])
	assert.True(t, store.marked[staleAfterUpdate])
	assert.False(t, store.marked[fresh])
	assert.Contains(t, outBuffer(deps).String(), "2")
}

func TestReindexRefusesWhileSourceLockHeld(t *testing.T) {
	store := &fakeReindexStore{lockHeld: true, marked: map[uuid.UUID]bool{}}
	repo := &fakeBusinessGetter{}
	searcher := &fakeBusinessIndexer{}
	reindexer := &Reindexer{Store: store, Repo: repo, Searcher: searcher, Log: zerolog.Nop()}

	rt := &cliRuntime{
		Sources: map[string]ingest.Source{"addisbiz": &fakeSource{name: "addisbiz"}},
		Reindex: reindexer.Run,
	}
	deps, _ := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"reindex", "--source", "addisbiz"}, deps)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "crawl is running")
	assert.Empty(t, searcher.indexed, "no record is indexed while a crawl owns the source")
}

func TestDryRunBuildsNoWritePath(t *testing.T) {
	src := &fakeSource{name: "addisbiz"}
	rt := &cliRuntime{
		Sources: map[string]ingest.Source{"addisbiz": src},
		Deps:    ingest.Deps{Log: zerolog.Nop()},
	}
	deps, capture := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"run", "--source", "addisbiz", "--dry-run"}, deps)

	require.NoError(t, err)
	require.Equal(t, 1, capture.calls)
	assert.Equal(t, dryRunNeeds, capture.needs)
	assert.True(t, capture.needs.has(needFetcher))
	assert.True(t, capture.needs.has(needSources))
	for _, need := range []runtimeNeeds{
		needMigrations, needPublisher, needRepository, needSearcher, needIndexer, needReindexer, needStore,
	} {
		assert.False(t, capture.needs.has(need), "dry run must not request %d", need)
	}
	assert.Equal(t, 1, src.runCount())
}

func TestDryRunRuntimeHasNoWritePath(t *testing.T) {
	rt, err := newRuntime(context.Background(), testConfig(), nil, pagecrawl.Options{DryRun: true}, dryRunNeeds)
	require.NoError(t, err)
	require.NotNil(t, rt.Sources["addisbiz"])
	assert.Nil(t, rt.Deps.Store)
	assert.Nil(t, rt.Deps.Publish)
	assert.Nil(t, rt.Deps.Indexer)
	assert.Nil(t, rt.Reindex)
	assert.NotNil(t, rt.Deps.Fetch)
}

func TestReindexRejectsRunFlag(t *testing.T) {
	deps, capture := testCLIDeps(t, testConfig(), &cliRuntime{})

	err := run([]string{"reindex", "--source", "addisbiz", "--run", uuid.NewString()}, deps)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUsage)
	assert.Equal(t, 0, capture.calls, "a rejected flag must not build a runtime")
}

func TestReindexHonoursLimit(t *testing.T) {
	var ids []uuid.UUID
	businesses := map[uuid.UUID]*business.Business{}
	for i := 0; i < 3; i++ {
		id := uuid.New()
		ids = append(ids, id)
		businesses[id] = &business.Business{ID: id, RegisteredName: fmt.Sprintf("BIZ %d", i)}
	}
	store := &fakeReindexStore{marked: map[uuid.UUID]bool{}}
	for _, id := range ids {
		store.records = append(store.records, fakeSourceRecord{businessID: id, appliedAt: testNow})
	}
	searcher := &fakeBusinessIndexer{}
	reindexer := &Reindexer{
		Store:    store,
		Repo:     &fakeBusinessGetter{businesses: businesses},
		Searcher: searcher,
		Log:      zerolog.Nop(),
	}
	rt := &cliRuntime{
		Sources: map[string]ingest.Source{"addisbiz": &fakeSource{name: "addisbiz"}},
		Reindex: reindexer.Run,
	}
	deps, _ := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"reindex", "--source", "addisbiz", "--limit", "2"}, deps)

	require.NoError(t, err)
	assert.Len(t, searcher.indexed, 2)
}

func TestLoadConfigRequiresContactURLForReporterjobs(t *testing.T) {
	cfg := testConfig()
	cfg.CrawlerContactURL = ""
	deps, capture := testCLIDeps(t, cfg, &cliRuntime{})

	err := run([]string{"run", "--source", "reporterjobs"}, deps)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "CRAWLER_CONTACT_URL")
	assert.ErrorIs(t, err, errUsage)
	assert.Equal(t, 0, capture.calls)
}

func TestDryRunRuntimeIncludesReporterjobs(t *testing.T) {
	cfg := testConfig()
	cfg.ReporterJobsDailyRequestBudget = 1234
	rt, err := newRuntime(context.Background(), cfg, nil,
		pagecrawl.Options{DryRun: true}, dryRunNeeds)
	require.NoError(t, err)
	require.NotNil(t, rt.Sources["reporterjobs"])
	assert.Equal(t, int64(1234), rt.Budgets["reporterjobs"])
	assert.Equal(t, "reporterjobs", rt.DepsBySource["reporterjobs"].Config.Source)
	assert.Equal(t, int64(1234), rt.DepsBySource["reporterjobs"].Config.DailyRequestBudget)
}

func TestPageSourceSpecsAreComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, spec := range pageSourceSpecs {
		assert.NotEmpty(t, spec.Name)
		assert.NotNil(t, spec.Adapter, spec.Name)
		assert.NotNil(t, spec.Budget, spec.Name)
		assert.Equal(t, spec.Name, spec.Adapter().Name(), "adapter and registry names must match")
		assert.False(t, seen[spec.Name], "duplicate spec %s", spec.Name)
		seen[spec.Name] = true
		assert.Greater(t, spec.Budget(testConfig()), int64(0), spec.Name)
	}
	assert.True(t, seen["addisbiz"])
	assert.True(t, seen["reporterjobs"])
	assert.True(t, seen["ethiojobs"])
	assert.True(t, seen["ethyp"])
	assert.True(t, seen["hulunem"])
	assert.True(t, seen["shegergebeta"])
}

func TestLoadConfigRequiresContactURLForHulunem(t *testing.T) {
	cfg := testConfig()
	cfg.CrawlerContactURL = ""
	deps, capture := testCLIDeps(t, cfg, &cliRuntime{})

	err := run([]string{"run", "--source", "hulunem"}, deps)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "CRAWLER_CONTACT_URL")
	assert.ErrorIs(t, err, errUsage)
	assert.Equal(t, 0, capture.calls)
}

func TestLoadConfigRequiresContactURLForShegerGebeta(t *testing.T) {
	cfg := testConfig()
	cfg.CrawlerContactURL = ""
	deps, capture := testCLIDeps(t, cfg, &cliRuntime{})

	err := run([]string{"run", "--source", "shegergebeta"}, deps)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "CRAWLER_CONTACT_URL")
	assert.ErrorIs(t, err, errUsage)
	assert.Equal(t, 0, capture.calls)
}

func TestLoadConfigRequiresContactURLForEthyp(t *testing.T) {
	cfg := testConfig()
	cfg.CrawlerContactURL = ""
	deps, capture := testCLIDeps(t, cfg, &cliRuntime{})

	err := run([]string{"run", "--source", "ethyp"}, deps)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "CRAWLER_CONTACT_URL")
	assert.ErrorIs(t, err, errUsage)
	assert.Equal(t, 0, capture.calls)
}

func TestPageSpecUnknown(t *testing.T) {
	_, ok := pageSpec("etrade")
	assert.False(t, ok, "etrade is not a page source")
	_, ok = pageSpec("nope")
	assert.False(t, ok)
}

func TestLoadConfigRequiresContactURLForEthiojobs(t *testing.T) {
	cfg := testConfig()
	cfg.CrawlerContactURL = ""
	deps, capture := testCLIDeps(t, cfg, &cliRuntime{})

	err := run([]string{"run", "--source", "ethiojobs"}, deps)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "CRAWLER_CONTACT_URL")
	assert.ErrorIs(t, err, errUsage)
	assert.Equal(t, 0, capture.calls)
}

func TestDryRunRuntimeGivesEveryPageSourceItsOwnDeps(t *testing.T) {
	cfg := testConfig()
	cfg.CrawlerDailyRequestBudget = 111
	cfg.ReporterJobsDailyRequestBudget = 222
	cfg.EthioJobsDailyRequestBudget = 333

	rt, err := newRuntime(context.Background(), cfg, nil, pagecrawl.Options{DryRun: true}, dryRunNeeds)
	require.NoError(t, err)

	for _, spec := range pageSourceSpecs {
		require.NotNil(t, rt.Sources[spec.Name], spec.Name)
		assert.Equal(t, spec.Name, rt.DepsBySource[spec.Name].Config.Source, spec.Name)
		assert.Equal(t, spec.Budget(cfg), rt.DepsBySource[spec.Name].Config.DailyRequestBudget, spec.Name)
		assert.Equal(t, spec.Budget(cfg), rt.Budgets[spec.Name], spec.Name)
	}
	assert.Equal(t, "addisbiz", rt.Deps.Config.Source, "rt.Deps stays the AddisBiz default")
}
