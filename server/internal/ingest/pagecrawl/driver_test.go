package pagecrawl

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"hubel/server/internal/database"
	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/fetch"
	"hubel/server/internal/ingest/publish"
	ingeststore "hubel/server/internal/ingest/store"
)

var (
	testPool      *pgxpool.Pool
	testContainer *postgres.PostgresContainer
)

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		os.Exit(m.Run())
	}

	ctx := context.Background()
	container, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("hubel_pagecrawl_test"),
		postgres.WithUsername("test"),
		postgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(200*time.Second),
		),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "start postgres container: %v\n", err)
		os.Exit(1)
	}
	testContainer = container

	connStr, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintf(os.Stderr, "postgres connection string: %v\n", err)
		_ = container.Terminate(ctx)
		os.Exit(1)
	}

	pool, err := database.NewDatabase(connStr, database.Config{
		MaxOpenConns:    10,
		MaxIdleConns:    2,
		ConnMaxLifetime: 5 * time.Minute,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "connect postgres: %v\n", err)
		_ = container.Terminate(ctx)
		os.Exit(1)
	}
	testPool = pool

	if err := database.RunMigrations(pool); err != nil {
		fmt.Fprintf(os.Stderr, "run migrations: %v\n", err)
		pool.Close()
		_ = container.Terminate(ctx)
		os.Exit(1)
	}

	code := m.Run()

	pool.Close()
	if err := container.Terminate(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "terminate postgres container: %v\n", err)
	}
	os.Exit(code)
}

func setupTest(t *testing.T) *ingeststore.Postgres {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping pagecrawl integration test in short mode")
	}
	require.NotNil(t, testPool, "postgres test container was not started")

	ctx := context.Background()
	_, err := testPool.Exec(ctx,
		`TRUNCATE crawl_work, crawl_runs, crawl_usage, businesses RESTART IDENTITY CASCADE`)
	require.NoError(t, err)

	return ingeststore.New(testPool)
}

// --- fake page source and site ---------------------------------------------

type nextItem struct {
	kind     string
	path     string
	key      string
	depth    int
	priority int
}

func next(kind, path, key string, depth int) nextItem {
	return nextItem{kind: kind, path: path, key: key, depth: depth}
}

type sitePage struct {
	status      int
	contentType string
	body        string
	handler     http.HandlerFunc
	next        []nextItem
	record      *ingest.Record
	parseErr    error
}

type testSite struct {
	*httptest.Server
	mu   sync.Mutex
	hits map[string]int
}

func newTestSite(t *testing.T, robots string, pages map[string]*sitePage) *testSite {
	t.Helper()
	site := &testSite{hits: map[string]int{}}
	site.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site.mu.Lock()
		site.hits[r.URL.Path]++
		site.mu.Unlock()

		if r.URL.Path == "/robots.txt" {
			if robots == "" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, robots)
			return
		}

		page, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if page.handler != nil {
			page.handler(w, r)
			return
		}

		status := page.status
		if status == 0 {
			status = http.StatusOK
		}
		contentType := page.contentType
		if contentType == "" {
			contentType = "text/html; charset=utf-8"
		}
		body := page.body
		if body == "" {
			body = "<html>" + r.URL.Path + "</html>"
		}
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(site.Close)
	return site
}

func (s *testSite) count(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

type fakeSource struct {
	base  string
	seeds []ingest.WorkItem
	pages map[string]*sitePage
}

func newFakeSource(baseURL string, pages map[string]*sitePage) *fakeSource {
	return &fakeSource{
		base: baseURL,
		seeds: []ingest.WorkItem{{
			Kind: "index", URL: baseURL + "/", Key: "root", Depth: 0,
		}},
		pages: pages,
	}
}

func (f *fakeSource) Name() string { return "addisbiz" }

func (f *fakeSource) Seeds() []ingest.WorkItem { return f.seeds }

func (f *fakeSource) Parse(item ingest.WorkItem, _ []byte) (ingest.Result, error) {
	path := strings.TrimPrefix(item.URL, f.base)
	page, ok := f.pages[path]
	if !ok {
		return ingest.Result{}, fmt.Errorf("fake source: no page for %s", path)
	}
	if page.parseErr != nil {
		return ingest.Result{}, page.parseErr
	}

	var result ingest.Result
	for _, n := range page.next {
		result.Next = append(result.Next, ingest.WorkItem{
			Kind:     n.kind,
			URL:      f.base + n.path,
			Key:      n.key,
			Depth:    n.depth,
			Priority: n.priority,
		})
	}
	if page.record != nil {
		record := *page.record
		if record.SourceKey == "" {
			record.SourceKey = item.Key
		}
		if record.SourceURL == "" {
			record.SourceURL = item.URL
		}
		if record.Kind == "" {
			record.Kind = "listing"
		}
		result.Record = &record
	}
	return result, nil
}

// --- recording publisher and indexer ---------------------------------------

type fakePublisher struct {
	mu       sync.Mutex
	calls    []*ingest.Record
	statuses map[string]string
	err      error
}

func (p *fakePublisher) Publish(_ context.Context, _ pgx.Tx, rec *ingest.Record) (ingest.PublishResult, error) {
	p.mu.Lock()
	p.calls = append(p.calls, rec)
	p.mu.Unlock()

	if p.err != nil {
		return ingest.PublishResult{}, p.err
	}

	status := "applied"
	if p.statuses != nil {
		if configured, ok := p.statuses[rec.SourceKey]; ok {
			status = configured
		}
	}
	switch status {
	case "applied":
		return ingest.PublishResult{BusinessID: uuid.New(), Created: true, Status: status}, nil
	case "updated", "linked":
		return ingest.PublishResult{BusinessID: uuid.New(), Status: status}, nil
	default:
		return ingest.PublishResult{Status: status}, nil
	}
}

func (p *fakePublisher) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

type recordingIndexer struct {
	mu      sync.Mutex
	ids     []uuid.UUID
	missing []uuid.UUID
	pool    *pgxpool.Pool
}

func (i *recordingIndexer) IndexBusiness(ctx context.Context, businessID uuid.UUID) error {
	i.mu.Lock()
	i.ids = append(i.ids, businessID)
	i.mu.Unlock()

	if i.pool == nil {
		return nil
	}
	var count int
	if err := i.pool.QueryRow(ctx,
		`SELECT count(*) FROM businesses WHERE id = $1`, businessID).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		i.mu.Lock()
		i.missing = append(i.missing, businessID)
		i.mu.Unlock()
	}
	return nil
}

func (i *recordingIndexer) indexedIDs() []uuid.UUID {
	i.mu.Lock()
	defer i.mu.Unlock()
	return append([]uuid.UUID(nil), i.ids...)
}

func (i *recordingIndexer) missingIDs() []uuid.UUID {
	i.mu.Lock()
	defer i.mu.Unlock()
	return append([]uuid.UUID(nil), i.missing...)
}

// --- shared helpers ---------------------------------------------------------

func testNow() time.Time {
	return time.Date(2027, 1, 15, 10, 0, 0, 0, time.UTC)
}

func testConfig() ingest.Config {
	return ingest.Config{
		Source:             "addisbiz",
		ContactURL:         "https://example.test/bot",
		MaxConcurrency:     1,
		MaxAttempts:        2,
		LeaseTimeout:       15 * time.Minute,
		MaxDepth:           6,
		DailyRequestBudget: 100000,
		Enabled:            true,
		SearchEnabled:      true,
	}
}

func testDeps(st *ingeststore.Postgres, pub ingest.Publisher, idx ingest.Indexer, cfg ingest.Config) ingest.Deps {
	return ingest.Deps{
		Fetch: fetch.New(fetch.Config{
			UserAgent:   "HubelBot/1.0 (+test)",
			MaxAttempts: 1,
			MinInterval: 0,
			Timeout:     5 * time.Second,
			Sleep:       func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
		}),
		Publish: pub,
		Store:   st,
		Indexer: idx,
		Log:     zerolog.Nop(),
		Config:  cfg,
	}
}

func drive(ctx context.Context, t *testing.T, src *fakeSource, st *ingeststore.Postgres, deps ingest.Deps, opts Options, out io.Writer) error {
	t.Helper()
	if opts.Now == nil {
		now := testNow()
		opts.Now = func() time.Time { return now }
	}
	if out == nil {
		out = io.Discard
	}
	return newDriver(src, st, opts, out).Run(ctx, deps)
}

func latestRun(t *testing.T) (uuid.UUID, string) {
	t.Helper()
	var id uuid.UUID
	var status string
	require.NoError(t, testPool.QueryRow(context.Background(),
		`SELECT id, status FROM crawl_runs ORDER BY started_at DESC, id DESC LIMIT 1`).
		Scan(&id, &status))
	return id, status
}

func setRunStatus(t *testing.T, runID uuid.UUID, status string) {
	t.Helper()
	require.NoError(t, ingeststore.New(testPool).MarkRun(context.Background(), runID, status))
}

type sleepRecorder struct {
	mu      sync.Mutex
	calls   []time.Duration
	onSleep func(context.Context, time.Duration)
}

func (s *sleepRecorder) sleep(ctx context.Context, duration time.Duration) error {
	s.mu.Lock()
	s.calls = append(s.calls, duration)
	s.mu.Unlock()
	if s.onSleep != nil {
		s.onSleep(ctx, duration)
	}
	return ctx.Err()
}

func (s *sleepRecorder) durations() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Duration(nil), s.calls...)
}

type workState struct {
	Status        string
	Attempts      int
	NextAttemptAt time.Time
	LastError     *string
}

func workByKey(t *testing.T, runID uuid.UUID, kind, key string) workState {
	t.Helper()
	var state workState
	var lastError *string
	require.NoError(t, testPool.QueryRow(context.Background(), `
		SELECT status, attempts, next_attempt_at, last_error
		FROM crawl_work
		WHERE run_id = $1 AND kind = $2 AND external_key = $3
	`, runID, kind, key).Scan(&state.Status, &state.Attempts, &state.NextAttemptAt, &lastError))
	state.LastError = lastError
	return state
}

func countRows(t *testing.T, query string, args ...any) int64 {
	t.Helper()
	var count int64
	require.NoError(t, testPool.QueryRow(context.Background(), query, args...).Scan(&count))
	return count
}

// --- tests ------------------------------------------------------------------

func TestRunCrawlsSeedsToDetailsAndPublishes(t *testing.T) {
	st := setupTest(t)
	pages := map[string]*sitePage{
		"/":       {next: []nextItem{next("index", "/sector", "sector", 1)}},
		"/sector": {next: []nextItem{next("index", "/sub", "sub", 2)}},
		"/sub":    {next: []nextItem{next("detail", "/detail", "100", 3)}},
		"/detail": {record: &ingest.Record{
			SourceKey:    "100",
			Kind:         "listing",
			Name:         "AARAN HOTEL",
			Phones:       []ingest.Phone{{Kind: "office", Number: "+251111234567"}},
			Address:      ingest.Address{Street: "Bole", City: "Addis Ababa"},
			Sector:       "Hospitality",
			Category:     "Hotels",
			SectorSlug:   "hospitality",
			CategorySlug: "hotels",
		}},
	}
	server := newTestSite(t, "", pages)
	src := newFakeSource(server.URL, pages)

	pub, err := publish.New(context.Background(), testPool, publish.Config{Source: "addisbiz"})
	require.NoError(t, err)
	indexer := &recordingIndexer{pool: testPool}
	deps := testDeps(st, pub, indexer, testConfig())

	require.NoError(t, drive(context.Background(), t, src, st, deps, Options{Mode: "new"}, nil))

	runID, status := latestRun(t)
	assert.Equal(t, "completed", status)

	counters, err := st.Counters(context.Background(), runID)
	require.NoError(t, err)
	assert.Equal(t, ingest.RunCounters{
		IndexDone:  3,
		DetailDone: 1,
		New:        1,
		Requests:   4,
	}, counters)

	assert.Equal(t, int64(1), countRows(t, `SELECT count(*) FROM businesses`), "one business published")
	assert.Equal(t, int64(1), countRows(t, `SELECT count(*) FROM business_source_records`))
	assert.Len(t, indexer.indexedIDs(), 1, "the applied record is indexed after commit")
	assert.Empty(t, indexer.missingIDs(), "indexing must observe the committed business")
}

func TestDuplicateLinksAreFetchedOnce(t *testing.T) {
	st := setupTest(t)
	pages := map[string]*sitePage{
		"/": {
			next: []nextItem{
				next("index", "/dup", "dup", 1),
				next("index", "/dup", "dup", 1),
			},
		},
		"/dup": {},
	}
	server := newTestSite(t, "", pages)
	src := newFakeSource(server.URL, pages)
	pub := &fakePublisher{}
	deps := testDeps(st, pub, nil, testConfig())

	require.NoError(t, drive(context.Background(), t, src, st, deps, Options{Mode: "new"}, nil))

	runID, status := latestRun(t)
	assert.Equal(t, "completed", status)
	assert.Equal(t, int64(1), countRows(t, `
		SELECT count(*) FROM crawl_work WHERE run_id = $1 AND external_key = 'dup'
	`, runID))
	assert.Equal(t, 1, requestCount(t, server, "/dup"))

	counters, err := st.Counters(context.Background(), runID)
	require.NoError(t, err)
	assert.Equal(t, int64(2), counters.IndexDone, "root and one deduped page")
	assert.Equal(t, int64(2), counters.Requests)
}

func TestPermanent404SkipsAndContinues(t *testing.T) {
	st := setupTest(t)
	pages := map[string]*sitePage{
		"/": {
			next: []nextItem{
				next("index", "/missing", "missing", 1),
				next("detail", "/ok", "ok", 1),
			},
		},
		"/missing": {status: http.StatusNotFound},
		"/ok":      {record: &ingest.Record{SourceKey: "ok", Name: "OK BUSINESS"}},
	}
	server := newTestSite(t, "", pages)
	src := newFakeSource(server.URL, pages)
	pub := &fakePublisher{}
	deps := testDeps(st, pub, nil, testConfig())

	require.NoError(t, drive(context.Background(), t, src, st, deps, Options{Mode: "new"}, nil))

	runID, status := latestRun(t)
	assert.Equal(t, "completed", status)

	missing := workByKey(t, runID, "index", "missing")
	assert.Equal(t, "skipped", missing.Status)
	assert.Equal(t, http.StatusNotFound, httpStatusOf(t, runID, "index", "missing"))

	ok := workByKey(t, runID, "detail", "ok")
	assert.Equal(t, "done", ok.Status)
	assert.Equal(t, 1, pub.callCount())
}

func TestRetryableErrorRequeuesThenFailsAtExactlyMaxAttempts(t *testing.T) {
	st := setupTest(t)
	pages := map[string]*sitePage{
		"/": {status: http.StatusInternalServerError},
	}
	server := newTestSite(t, "", pages)
	src := newFakeSource(server.URL, pages)
	pub := &fakePublisher{}
	cfg := testConfig()
	cfg.MaxAttempts = 3
	deps := testDeps(st, pub, nil, cfg)

	var backoffs []time.Duration
	sleeper := &sleepRecorder{onSleep: func(ctx context.Context, _ time.Duration) {
		var next time.Time
		require.NoError(t, testPool.QueryRow(ctx,
			`SELECT MIN(next_attempt_at) FROM crawl_work WHERE status = 'queued'`).Scan(&next))
		backoffs = append(backoffs, next.Sub(testNow()))
		_, err := testPool.Exec(ctx,
			`UPDATE crawl_work SET next_attempt_at = now() WHERE status = 'queued'`)
		require.NoError(t, err)
	}}

	require.NoError(t, drive(context.Background(), t, src, st, deps,
		Options{Mode: "new", Sleep: sleeper.sleep}, nil))

	runID, status := latestRun(t)
	assert.Equal(t, "completed", status)
	assert.Equal(t, []time.Duration{time.Minute, 10 * time.Minute}, backoffs)
	assert.Equal(t, []time.Duration{time.Minute, retryWakeCap}, sleeper.durations())

	state := workByKey(t, runID, "index", "root")
	assert.Equal(t, "failed", state.Status)
	assert.Equal(t, 3, state.Attempts, "MaxAttempts is the total number of work attempts")
	require.NotNil(t, state.LastError)
	assert.Contains(t, *state.LastError, "500")
	assert.Equal(t, 3, requestCount(t, server, "/"))
	assert.Equal(t, int64(3), countRows(t,
		`SELECT http_requests FROM crawl_usage WHERE source = 'addisbiz'`))
}

func TestPermanentFetchErrorStopsAfterOneAttempt(t *testing.T) {
	st := setupTest(t)
	pages := map[string]*sitePage{
		"/": {status: http.StatusBadRequest},
	}
	server := newTestSite(t, "", pages)
	src := newFakeSource(server.URL, pages)
	pub := &fakePublisher{}
	cfg := testConfig()
	cfg.MaxAttempts = 3
	deps := testDeps(st, pub, nil, cfg)

	require.NoError(t, drive(context.Background(), t, src, st, deps, Options{Mode: "new"}, nil))

	runID, status := latestRun(t)
	assert.Equal(t, "completed", status)

	state := workByKey(t, runID, "index", "root")
	assert.Equal(t, "failed", state.Status, "a permanent 4xx is terminal")
	assert.Equal(t, 1, state.Attempts, "a permanent error must not be requeued")
	assert.Equal(t, 1, requestCount(t, server, "/"))
	require.NotNil(t, state.LastError)
	assert.Contains(t, *state.LastError, "400")
}

func TestResumeForeignRunIsRejectedWithoutMutation(t *testing.T) {
	st := setupTest(t)
	ctx := context.Background()

	foreign, err := st.CreateRun(ctx, "etrade", nil)
	require.NoError(t, err)
	require.NoError(t, st.MarkRun(ctx, foreign.ID, "paused"))

	var beforeStatus string
	var beforeFinished *time.Time
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT status, finished_at FROM crawl_runs WHERE id = $1`, foreign.ID).
		Scan(&beforeStatus, &beforeFinished))
	require.Equal(t, "paused", beforeStatus)

	src := newFakeSource("", nil)
	d := newDriver(src, st, Options{Mode: modeResume, RunID: foreign.ID}, io.Discard)
	_, err = d.prepareRun(ctx, ingest.Deps{}, "addisbiz")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "etrade")

	var afterStatus string
	var afterFinished *time.Time
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT status, finished_at FROM crawl_runs WHERE id = $1`, foreign.ID).
		Scan(&afterStatus, &afterFinished))
	assert.Equal(t, "paused", afterStatus, "a foreign run must not be flipped to running")
	assert.Equal(t, beforeFinished, afterFinished, "a foreign run's finished_at must be untouched")
}

func TestRetryCompletedRunIsRefused(t *testing.T) {
	st := setupTest(t)
	ctx := context.Background()

	run, err := st.CreateRun(ctx, "addisbiz", nil)
	require.NoError(t, err)
	require.NoError(t, st.SeedWork(ctx, run.ID, []ingest.WorkItem{{
		Kind: "detail", URL: "https://example.test/failed", Key: "failed", Depth: 1, Priority: 10,
	}}))
	_, err = testPool.Exec(ctx, `
		UPDATE crawl_work SET status = 'failed', attempts = 3, last_error = 'http 500'
		WHERE run_id = $1`, run.ID)
	require.NoError(t, err)
	require.NoError(t, st.MarkRun(ctx, run.ID, "completed"))

	src := New(newFakeSource("", nil), st, Options{})
	retryer, ok := src.(ingest.Retryer)
	require.True(t, ok)

	_, err = retryer.Retry(ctx, run.ID)
	require.Error(t, err)
	assert.ErrorIs(t, err, ingest.ErrRunNotRetryable)
	assert.Equal(t, "failed", workByKey(t, run.ID, "detail", "failed").Status,
		"a completed run's failed work must not be reopened")
}

func TestRestartReclaimsStaleRunningItem(t *testing.T) {
	st := setupTest(t)
	ctx := context.Background()

	run, err := st.CreateRun(ctx, "addisbiz", nil)
	require.NoError(t, err)
	require.NoError(t, st.SeedWork(ctx, run.ID, []ingest.WorkItem{{
		Kind: "detail", URL: "", Key: "stale", Depth: 1, Priority: 10,
	}}))

	pages := map[string]*sitePage{
		"/stale": {record: &ingest.Record{SourceKey: "stale", Name: "STALE BUSINESS"}},
	}
	server := newTestSite(t, "", pages)
	src := newFakeSource(server.URL, pages)
	src.seeds = nil

	// Point the seeded row at the test server and leave it running with an
	// expired lease, as a crashed process would.
	_, err = testPool.Exec(ctx, `
		UPDATE crawl_work SET url = $1 WHERE run_id = $2 AND external_key = 'stale'
	`, server.URL+"/stale", run.ID)
	require.NoError(t, err)

	claimed, err := st.ClaimWork(ctx, run.ID)
	require.NoError(t, err)
	require.NotNil(t, claimed)
	_, err = testPool.Exec(ctx,
		`UPDATE crawl_work SET started_at = now() - interval '1 hour' WHERE id = $1`, claimed.ID)
	require.NoError(t, err)

	pub := &fakePublisher{}
	deps := testDeps(st, pub, nil, testConfig())

	require.NoError(t, drive(ctx, t, src, st, deps,
		Options{Mode: "resume", RunID: run.ID}, nil))

	_, status := latestRun(t)
	assert.Equal(t, "completed", status)
	assert.Equal(t, "done", workByKey(t, run.ID, "detail", "stale").Status)
	assert.Equal(t, 1, pub.callCount())
}

func TestUnexpiredLeaseIsReclaimedWhileWaiting(t *testing.T) {
	st := setupTest(t)
	ctx := context.Background()

	run, err := st.CreateRun(ctx, "addisbiz", nil)
	require.NoError(t, err)
	require.NoError(t, st.SeedWork(ctx, run.ID, []ingest.WorkItem{{
		Kind: "detail", URL: "", Key: "slow", Depth: 1, Priority: 10,
	}}))

	pages := map[string]*sitePage{
		"/slow": {record: &ingest.Record{SourceKey: "slow", Name: "SLOW BUSINESS"}},
	}
	server := newTestSite(t, "", pages)
	src := newFakeSource(server.URL, pages)
	src.seeds = nil

	_, err = testPool.Exec(ctx, `
		UPDATE crawl_work SET url = $1 WHERE run_id = $2 AND external_key = 'slow'
	`, server.URL+"/slow", run.ID)
	require.NoError(t, err)

	claimed, err := st.ClaimWork(ctx, run.ID)
	require.NoError(t, err)
	require.NotNil(t, claimed)

	// The row is still inside its lease, so the resume's initial reclaim does
	// nothing. The idle branch must reclaim it once it expires; the injected
	// sleep simulates that passage of time without waiting 15 minutes.
	sleeper := &sleepRecorder{onSleep: func(ctx context.Context, _ time.Duration) {
		_, err := testPool.Exec(ctx, `
			UPDATE crawl_work SET started_at = now() - interval '1 hour' WHERE id = $1
		`, claimed.ID)
		require.NoError(t, err)
	}}

	pub := &fakePublisher{}
	deps := testDeps(st, pub, nil, testConfig())

	require.NoError(t, drive(ctx, t, src, st, deps,
		Options{Mode: "resume", RunID: run.ID, Sleep: sleeper.sleep}, nil))

	_, status := latestRun(t)
	assert.Equal(t, "completed", status)
	assert.Equal(t, "done", workByKey(t, run.ID, "detail", "slow").Status)
	assert.Equal(t, 1, pub.callCount())
	assert.Equal(t, []time.Duration{idlePoll}, sleeper.durations())
}

func TestFutureRetryIsNotCompletedAcrossInvocations(t *testing.T) {
	st := setupTest(t)
	ctx := context.Background()

	run, err := st.CreateRun(ctx, "addisbiz", nil)
	require.NoError(t, err)
	require.NoError(t, st.SeedWork(ctx, run.ID, []ingest.WorkItem{{
		Kind: "detail", URL: "", Key: "retry", Depth: 1, Priority: 10,
	}}))

	pages := map[string]*sitePage{
		"/retry": {record: &ingest.Record{SourceKey: "retry", Name: "RETRY BUSINESS"}},
	}
	server := newTestSite(t, "", pages)
	src := newFakeSource(server.URL, pages)
	src.seeds = nil

	// A queued retry from an earlier invocation: no in-memory state knows
	// about it, and it is not due yet.
	future := testNow().Add(time.Hour)
	_, err = testPool.Exec(ctx, `
		UPDATE crawl_work
		SET url = $1, attempts = 1, next_attempt_at = $2
		WHERE run_id = $3 AND external_key = 'retry'
	`, server.URL+"/retry", future, run.ID)
	require.NoError(t, err)

	var (
		observedStatus string
		observedDelay  time.Duration
	)
	sleeper := &sleepRecorder{onSleep: func(ctx context.Context, delay time.Duration) {
		observedDelay = delay
		require.NoError(t, testPool.QueryRow(ctx,
			`SELECT status FROM crawl_runs WHERE id = $1`, run.ID).Scan(&observedStatus))
		// Advance the queue past the backoff without waiting an hour.
		_, err := testPool.Exec(ctx,
			`UPDATE crawl_work SET next_attempt_at = now() WHERE run_id = $1`, run.ID)
		require.NoError(t, err)
	}}

	pub := &fakePublisher{}
	deps := testDeps(st, pub, nil, testConfig())

	require.NoError(t, drive(ctx, t, src, st, deps,
		Options{Mode: "resume", RunID: run.ID, Sleep: sleeper.sleep}, nil))

	assert.Equal(t, "running", observedStatus, "the run must not complete while a retry is queued")
	assert.Equal(t, retryWakeCap, observedDelay, "a long retry wait is capped")
	assert.Equal(t, []time.Duration{retryWakeCap}, sleeper.durations())

	_, status := latestRun(t)
	assert.Equal(t, "completed", status)
	assert.Equal(t, "done", workByKey(t, run.ID, "detail", "retry").Status)
	assert.Equal(t, 1, pub.callCount())
}

func TestBudgetPauseAndNextDayResume(t *testing.T) {
	st := setupTest(t)
	pages := map[string]*sitePage{
		"/": {
			next: []nextItem{
				next("detail", "/d1", "d1", 1),
				next("detail", "/d2", "d2", 1),
			},
		},
		"/d1": {record: &ingest.Record{SourceKey: "d1", Name: "ONE"}},
		"/d2": {record: &ingest.Record{SourceKey: "d2", Name: "TWO"}},
	}
	server := newTestSite(t, "", pages)
	src := newFakeSource(server.URL, pages)
	pub := &fakePublisher{}
	cfg := testConfig()
	cfg.DailyRequestBudget = 1
	deps := testDeps(st, pub, nil, cfg)

	day1 := time.Date(2027, 1, 15, 10, 0, 0, 0, time.UTC)
	require.NoError(t, drive(context.Background(), t, src, st, deps,
		Options{Mode: "new", Now: func() time.Time { return day1 }}, nil))

	runID, status := latestRun(t)
	assert.Equal(t, "paused", status)
	assert.Equal(t, int64(1), countRows(t, `
		SELECT http_requests FROM crawl_usage WHERE source = 'addisbiz' AND day = '2027-01-15'
	`))
	assert.Equal(t, 1, requestCount(t, server, "/"))
	assert.Equal(t, 0, requestCount(t, server, "/d1"))

	// The next UTC day starts with a fresh budget and the paused run resumes.
	cfg.DailyRequestBudget = 5
	deps = testDeps(st, pub, nil, cfg)
	day2 := time.Date(2027, 1, 16, 10, 0, 0, 0, time.UTC)
	require.NoError(t, drive(context.Background(), t, src, st, deps,
		Options{Mode: "resume", RunID: runID, Now: func() time.Time { return day2 }}, nil))

	_, status = latestRun(t)
	assert.Equal(t, "completed", status)
	assert.Equal(t, int64(2), countRows(t, `
		SELECT http_requests FROM crawl_usage WHERE source = 'addisbiz' AND day = '2027-01-16'
	`))
	assert.Equal(t, 1, requestCount(t, server, "/d1"))
	assert.Equal(t, 1, requestCount(t, server, "/d2"))
}

func TestContextCancelMarksRunPaused(t *testing.T) {
	st := setupTest(t)
	started := make(chan struct{})
	pages := map[string]*sitePage{
		"/": {handler: func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-r.Context().Done()
		}},
	}
	server := newTestSite(t, "", pages)
	src := newFakeSource(server.URL, pages)
	pub := &fakePublisher{}
	deps := testDeps(st, pub, nil, testConfig())

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- drive(ctx, t, src, st, deps, Options{Mode: "new"}, nil)
	}()

	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("crawler never requested the seed page")
	}
	cancel()

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("crawler did not stop after cancellation")
	}

	_, status := latestRun(t)
	assert.Equal(t, "paused", status)
	assert.Equal(t, 0, pub.callCount())
}

func TestDisabledCrawlerStartsPaused(t *testing.T) {
	st := setupTest(t)
	pages := map[string]*sitePage{"/": {}}
	server := newTestSite(t, "", pages)
	src := newFakeSource(server.URL, pages)
	pub := &fakePublisher{}
	cfg := testConfig()
	cfg.Enabled = false
	deps := testDeps(st, pub, nil, cfg)

	require.NoError(t, drive(context.Background(), t, src, st, deps, Options{Mode: "new"}, nil))

	_, status := latestRun(t)
	assert.Equal(t, "paused", status)
	assert.Equal(t, int64(0), countRows(t, `SELECT count(*) FROM crawl_work`))
	assert.Equal(t, int64(0), countRows(t, `SELECT count(*) FROM crawl_usage`))
	assert.Equal(t, 0, requestCount(t, server, "/"))

	release, ok, err := st.TryLock(context.Background(), "addisbiz")
	require.NoError(t, err)
	assert.True(t, ok, "the source lock must be released when the run pauses")
	release()
}

func TestDryRunPrintsRecordsAndWritesNothing(t *testing.T) {
	st := setupTest(t)
	pages := map[string]*sitePage{
		"/": {next: []nextItem{next("detail", "/detail", "100", 1)}},
		"/detail": {record: &ingest.Record{
			SourceKey: "100",
			Kind:      "listing",
			Name:      "DRY RUN HOTEL",
			Address:   ingest.Address{City: "Addis Ababa"},
		}},
	}
	server := newTestSite(t, "", pages)
	src := newFakeSource(server.URL, pages)
	pub := &fakePublisher{}
	indexer := &recordingIndexer{}
	deps := testDeps(st, pub, indexer, testConfig())

	var out bytes.Buffer
	require.NoError(t, drive(context.Background(), t, src, st, deps, Options{
		DryRun:      true,
		MaxDetails:  10,
		MaxRequests: 10,
	}, &out))

	scanner := bufio.NewScanner(bytes.NewReader(out.Bytes()))
	require.True(t, scanner.Scan(), "dry run must print at least one record")
	var record ingest.Record
	require.NoError(t, json.Unmarshal(scanner.Bytes(), &record))
	assert.Equal(t, "DRY RUN HOTEL", record.Name)
	assert.False(t, scanner.Scan(), "one record should produce one line")

	assert.Equal(t, int64(0), countRows(t, `SELECT count(*) FROM crawl_runs`))
	assert.Equal(t, int64(0), countRows(t, `SELECT count(*) FROM crawl_work`))
	assert.Equal(t, int64(0), countRows(t, `SELECT count(*) FROM crawl_usage`))
	assert.Equal(t, 0, pub.callCount())
	assert.Empty(t, indexer.indexedIDs())
	assert.Equal(t, 1, requestCount(t, server, "/"))
	assert.Equal(t, 1, requestCount(t, server, "/detail"))
}

func TestIndexOnlyForChangedRecords(t *testing.T) {
	st := setupTest(t)
	pages := map[string]*sitePage{
		"/": {
			next: []nextItem{
				next("detail", "/a", "a", 1),
				next("detail", "/b", "b", 1),
				next("detail", "/c", "c", 1),
			},
		},
		"/a": {record: &ingest.Record{SourceKey: "a", Name: "APPLIED"}},
		"/b": {record: &ingest.Record{SourceKey: "b", Name: "UNCHANGED"}},
		"/c": {record: &ingest.Record{SourceKey: "c", Name: "SKIPPED"}},
	}
	server := newTestSite(t, "", pages)
	src := newFakeSource(server.URL, pages)
	pub := &fakePublisher{statuses: map[string]string{
		"a": "applied",
		"b": "unchanged",
		"c": "skipped_claimed",
	}}
	indexer := &recordingIndexer{}
	deps := testDeps(st, pub, indexer, testConfig())

	require.NoError(t, drive(context.Background(), t, src, st, deps, Options{Mode: "new"}, nil))

	runID, status := latestRun(t)
	assert.Equal(t, "completed", status)
	assert.Equal(t, 3, pub.callCount())
	assert.Len(t, indexer.indexedIDs(), 1, "only applied/updated/linked records are reindexed")

	counters, err := st.Counters(context.Background(), runID)
	require.NoError(t, err)
	assert.Equal(t, int64(1), counters.New)
	assert.Equal(t, int64(2), counters.Skipped, "unchanged and skipped_* are counted as skipped")
}

func TestRobotsDisallowedSkipsPage(t *testing.T) {
	st := setupTest(t)
	pages := map[string]*sitePage{
		"/": {
			next: []nextItem{
				next("index", "/blocked", "blocked", 1),
				next("detail", "/ok", "ok", 1),
			},
		},
		"/blocked": {},
		"/ok":      {record: &ingest.Record{SourceKey: "ok", Name: "ALLOWED"}},
	}
	server := newTestSite(t, "User-agent: *\nDisallow: /blocked\n", pages)
	src := newFakeSource(server.URL, pages)
	pub := &fakePublisher{}
	deps := testDeps(st, pub, nil, testConfig())

	require.NoError(t, drive(context.Background(), t, src, st, deps, Options{Mode: "new"}, nil))

	runID, status := latestRun(t)
	assert.Equal(t, "completed", status)

	blocked := workByKey(t, runID, "index", "blocked")
	assert.Equal(t, "skipped", blocked.Status)
	require.NotNil(t, blocked.LastError)
	assert.Contains(t, *blocked.LastError, "robots")
	assert.Equal(t, 0, requestCount(t, server, "/blocked"))
	assert.Equal(t, "done", workByKey(t, runID, "detail", "ok").Status)
}

func TestRootRobotsDisallowedFailsRun(t *testing.T) {
	st := setupTest(t)
	pages := map[string]*sitePage{"/": {}}
	server := newTestSite(t, "User-agent: *\nDisallow: /\n", pages)
	src := newFakeSource(server.URL, pages)
	pub := &fakePublisher{}
	deps := testDeps(st, pub, nil, testConfig())

	err := drive(context.Background(), t, src, st, deps, Options{Mode: "new"}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "robots")

	runID, status := latestRun(t)
	assert.Equal(t, "failed", status)
	assert.Equal(t, "failed", workByKey(t, runID, "index", "root").Status)
	assert.Equal(t, 0, requestCount(t, server, "/"))
}

func TestDefaultModeRefusesIncompleteRun(t *testing.T) {
	st := setupTest(t)
	ctx := context.Background()
	run, err := st.CreateRun(ctx, "addisbiz", nil)
	require.NoError(t, err)

	pages := map[string]*sitePage{"/": {}}
	server := newTestSite(t, "", pages)
	src := newFakeSource(server.URL, pages)
	deps := testDeps(st, &fakePublisher{}, nil, testConfig())

	err = drive(ctx, t, src, st, deps, Options{}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), run.ID.String())
	assert.Equal(t, int64(0), countRows(t, `SELECT count(*) FROM crawl_work`))

	var status string
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT status FROM crawl_runs WHERE id = $1`, run.ID).Scan(&status))
	assert.Equal(t, "running", status, "default mode must not cancel the incomplete run")
}

func TestNewModeCancelsIncompleteRun(t *testing.T) {
	for _, priorStatus := range []string{"running", "paused"} {
		t.Run(priorStatus, func(t *testing.T) {
			st := setupTest(t)
			ctx := context.Background()

			old, err := st.CreateRun(ctx, "addisbiz", nil)
			require.NoError(t, err)
			if priorStatus != "running" {
				require.NoError(t, st.MarkRun(ctx, old.ID, priorStatus))
			}

			d := newDriver(newFakeSource("", nil), st, Options{Mode: modeNew}, io.Discard)
			fresh, err := d.prepareRun(ctx, ingest.Deps{}, "addisbiz")
			require.NoError(t, err)
			assert.NotEqual(t, old.ID, fresh.ID)
			assert.Equal(t, "addisbiz", fresh.Source)
			assert.Equal(t, "running", fresh.Status, "--new creates a fresh running run")

			var oldStatus string
			var finishedAt *time.Time
			require.NoError(t, testPool.QueryRow(ctx,
				`SELECT status, finished_at FROM crawl_runs WHERE id = $1`, old.ID,
			).Scan(&oldStatus, &finishedAt))
			assert.Equal(t, "cancelled", oldStatus)
			require.NotNil(t, finishedAt, "cancelling stamps finished_at")

			incomplete, err := st.IncompleteRun(ctx, "addisbiz")
			require.NoError(t, err)
			require.NotNil(t, incomplete)
			assert.Equal(t, fresh.ID, incomplete.ID, "the fresh run is the only incomplete run")
		})
	}
}

func TestResumeCancelledRunRejected(t *testing.T) {
	st := setupTest(t)
	ctx := context.Background()

	run, err := st.CreateRun(ctx, "addisbiz", nil)
	require.NoError(t, err)
	require.NoError(t, st.CancelRun(ctx, run.ID))

	d := newDriver(newFakeSource("", nil), st, Options{Mode: modeResume, RunID: run.ID}, io.Discard)
	_, err = d.prepareRun(ctx, ingest.Deps{}, "addisbiz")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not resumable")

	// Cancelling an already terminal run is a no-op.
	require.NoError(t, st.CancelRun(ctx, run.ID))
	var status string
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT status FROM crawl_runs WHERE id = $1`, run.ID).Scan(&status))
	assert.Equal(t, "cancelled", status)
}

func TestLockedSourceRefusesRun(t *testing.T) {
	st := setupTest(t)
	ctx := context.Background()
	release, ok, err := st.TryLock(ctx, "addisbiz")
	require.NoError(t, err)
	require.True(t, ok)
	defer release()

	pages := map[string]*sitePage{"/": {}}
	server := newTestSite(t, "", pages)
	src := newFakeSource(server.URL, pages)
	deps := testDeps(st, &fakePublisher{}, nil, testConfig())

	err = drive(ctx, t, src, st, deps, Options{Mode: "new"}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "addisbiz")
	assert.Equal(t, int64(0), countRows(t, `SELECT count(*) FROM crawl_runs`))
}

func TestSourceReportsStatusAndRetriesFailedWork(t *testing.T) {
	st := setupTest(t)
	ctx := context.Background()

	run, err := st.CreateRun(ctx, "addisbiz", nil)
	require.NoError(t, err)
	require.NoError(t, st.SeedWork(ctx, run.ID, []ingest.WorkItem{
		{Kind: "detail", URL: "https://example.test/failed", Key: "failed", Depth: 1, Priority: 10},
		{Kind: "detail", URL: "https://example.test/done", Key: "done", Depth: 1, Priority: 10},
		{Kind: "detail", URL: "https://example.test/skipped", Key: "skipped", Depth: 1, Priority: 10},
	}))
	_, err = testPool.Exec(ctx, `
		UPDATE crawl_work
		SET status = CASE external_key
			WHEN 'failed' THEN 'failed'
			WHEN 'done' THEN 'done'
			WHEN 'skipped' THEN 'skipped'
		END,
		last_error = CASE WHEN external_key = 'failed' THEN 'http 500' ELSE NULL END,
		attempts = CASE WHEN external_key = 'failed' THEN 3 ELSE 1 END
		WHERE run_id = $1
	`, run.ID)
	require.NoError(t, err)

	src := New(newFakeSource("", nil), st, Options{})
	reporter, ok := src.(ingest.Reporter)
	require.True(t, ok, "pagecrawl sources must expose status")

	reported, err := reporter.Status(ctx, run.ID)
	require.NoError(t, err)
	status, ok := reported.(ingeststore.RunStatus)
	require.True(t, ok)
	assert.Equal(t, run.ID, status.Run.ID)
	assert.Equal(t, int64(1), status.Failed)
	assert.Equal(t, int64(1), status.Skipped)
	assert.Equal(t, map[string]int64{"http 500": 1}, status.Errors)

	retryer, ok := src.(ingest.Retryer)
	require.True(t, ok, "pagecrawl sources must expose retry")

	reset, err := retryer.Retry(ctx, run.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(1), reset, "only the failed item is requeued")
	assert.Equal(t, "queued", workByKey(t, run.ID, "detail", "failed").Status)
	assert.Equal(t, "done", workByKey(t, run.ID, "detail", "done").Status)
	assert.Equal(t, "skipped", workByKey(t, run.ID, "detail", "skipped").Status)
}

func TestStatusAndRetryRefuseRunFromAnotherSource(t *testing.T) {
	st := setupTest(t)
	ctx := context.Background()

	run, err := st.CreateRun(ctx, "etrade", nil)
	require.NoError(t, err)
	require.NoError(t, st.SeedWork(ctx, run.ID, []ingest.WorkItem{{
		Kind: "detail", URL: "https://example.test/foreign", Key: "foreign", Depth: 1, Priority: 10,
	}}))
	_, err = testPool.Exec(ctx, `
		UPDATE crawl_work SET status = 'failed', attempts = 3, last_error = 'http 500'
		WHERE run_id = $1
	`, run.ID)
	require.NoError(t, err)

	src := New(newFakeSource("", nil), st, Options{})
	reporter, ok := src.(ingest.Reporter)
	require.True(t, ok)

	_, err = reporter.Status(ctx, run.ID)
	require.Error(t, err)
	assert.ErrorIs(t, err, ingest.ErrRunSourceMismatch)
	assert.Contains(t, err.Error(), "etrade")

	retryer, ok := src.(ingest.Retryer)
	require.True(t, ok)

	_, err = retryer.Retry(ctx, run.ID)
	require.Error(t, err)
	assert.ErrorIs(t, err, ingest.ErrRunSourceMismatch)

	reset, err := st.ResetFailed(ctx, "addisbiz", run.ID)
	require.NoError(t, err)
	assert.Zero(t, reset, "the source predicate must protect the foreign run")
	assert.Equal(t, "failed", workByKey(t, run.ID, "detail", "foreign").Status)

	reset, err = st.ResetFailed(ctx, "etrade", run.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(1), reset, "the owning source can still reset its own work")
	assert.Equal(t, "queued", workByKey(t, run.ID, "detail", "foreign").Status)
}

// --- small assertions -------------------------------------------------------

func requestCount(t *testing.T, server *testSite, path string) int {
	t.Helper()
	return server.count(path)
}

func httpStatusOf(t *testing.T, runID uuid.UUID, kind, key string) int {
	t.Helper()
	var status *int
	require.NoError(t, testPool.QueryRow(context.Background(), `
		SELECT last_http_status FROM crawl_work
		WHERE run_id = $1 AND kind = $2 AND external_key = $3
	`, runID, kind, key).Scan(&status))
	if status == nil {
		return 0
	}
	return *status
}

func forceDue(t *testing.T, runID uuid.UUID) {
	t.Helper()
	_, err := testPool.Exec(context.Background(),
		`UPDATE crawl_work SET next_attempt_at = now() WHERE run_id = $1`, runID)
	require.NoError(t, err)
}

func TestAutoModeResumesIncompleteRun(t *testing.T) {
	st := setupTest(t)
	ctx := context.Background()

	run, err := st.CreateRun(ctx, "addisbiz", nil)
	require.NoError(t, err)

	d := newDriver(&fakeSource{}, st, Options{Mode: ModeAuto}, io.Discard)
	got, err := d.prepareRun(ctx, ingest.Deps{Config: ingest.Config{}}, "addisbiz")
	require.NoError(t, err)
	assert.Equal(t, run.ID, got.ID, "auto mode must resume the incomplete run")
	assert.Equal(t, "running", got.Status)

	var count int
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT count(*) FROM crawl_runs WHERE source = 'addisbiz'`).Scan(&count))
	assert.Equal(t, 1, count, "auto mode must not create a second run")
}

func TestAutoModeCreatesWhenNoIncompleteRun(t *testing.T) {
	st := setupTest(t)
	ctx := context.Background()

	d := newDriver(&fakeSource{}, st, Options{Mode: ModeAuto}, io.Discard)
	got, err := d.prepareRun(ctx, ingest.Deps{Config: ingest.Config{}}, "addisbiz")
	require.NoError(t, err)
	assert.NotEqual(t, uuid.Nil, got.ID)
	assert.Equal(t, "running", got.Status)

	var count int
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT count(*) FROM crawl_runs WHERE source = 'addisbiz'`).Scan(&count))
	assert.Equal(t, 1, count)
}

func TestAutoModeDoesNotCancelIncompleteRun(t *testing.T) {
	st := setupTest(t)
	ctx := context.Background()

	run, err := st.CreateRun(ctx, "addisbiz", nil)
	require.NoError(t, err)

	d := newDriver(&fakeSource{}, st, Options{Mode: ModeAuto}, io.Discard)
	_, err = d.prepareRun(ctx, ingest.Deps{Config: ingest.Config{}}, "addisbiz")
	require.NoError(t, err)

	var cancelled int
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT count(*) FROM crawl_runs WHERE source = 'addisbiz' AND status = 'cancelled'`).Scan(&cancelled))
	assert.Equal(t, 0, cancelled)
	assert.Equal(t, "running", run.Status)
}

type acceptingSource struct {
	fakeSource
	kinds map[string]bool
}

func (s *acceptingSource) Accepts(kind, contentType string) bool {
	return s.kinds[kind] && strings.Contains(strings.ToLower(contentType), "xml")
}

func TestAcceptsContentUsesSourceCapability(t *testing.T) {
	xmlSource := &acceptingSource{kinds: map[string]bool{"sitemap": true}}
	assert.True(t, acceptsContent(xmlSource, "sitemap", "text/xml; charset=UTF-8"))
	assert.False(t, acceptsContent(xmlSource, "detail", "text/xml"))

	htmlOnly := &fakeSource{}
	assert.True(t, acceptsContent(htmlOnly, "detail", "text/html; charset=UTF-8"))
	assert.False(t, acceptsContent(htmlOnly, "sitemap", "text/xml"))
}
