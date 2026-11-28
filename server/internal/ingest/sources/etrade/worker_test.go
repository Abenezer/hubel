package etrade

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/business"
	"hubel/server/internal/ingest"
)

type fakeWorkerPortal struct {
	reg      func(tin string) (*Registration, error)
	lic      func(licenseNo, tin string) (*LicenseDetail, error)
	regCalls int
	licCalls int
	attempts int
}

func (f *fakeWorkerPortal) LastAttempts() int { return f.attempts }

func (f *fakeWorkerPortal) Registration(_ context.Context, tin string) (*Registration, error) {
	f.regCalls++
	return f.reg(tin)
}

func (f *fakeWorkerPortal) License(_ context.Context, licenseNo, tin string) (*LicenseDetail, error) {
	f.licCalls++
	return f.lic(licenseNo, tin)
}

type fakeWorkerStore struct {
	commits       []Outcome
	onCommit      func(Outcome)
	jobs          []*Job
	ranges        []*Range
	usage         int64
	claimed       bool
	legal         map[string]business.BusinessType
	heartbeats    []string
	enqueued      int64
	rangeClaims   int
	completed     int
	probes        map[string]*Probe
	skips         int
	onSkip        func()
	released      []string
	reclaimCalls  int
	enqueueCalls  int
	failCancelled bool
}

func (f *fakeWorkerStore) TryLock(context.Context) (func(), bool, error) {
	return func() {}, true, nil
}

func (f *fakeWorkerStore) Heartbeat(_ context.Context, _, _, note string) error {
	if note != "" {
		f.heartbeats = append(f.heartbeats, note)
	}
	return nil
}

func (f *fakeWorkerStore) Usage(context.Context, time.Time) (int64, error) { return f.usage, nil }

func (f *fakeWorkerStore) ClaimJob(context.Context) (*Job, error) {
	if len(f.jobs) == 0 {
		return nil, nil
	}
	job := f.jobs[0]
	f.jobs = f.jobs[1:]
	return job, nil
}

func (f *fakeWorkerStore) FinishJob(context.Context, string, string, string) error { return nil }

func (f *fakeWorkerStore) NextRange(context.Context) (*Range, error) {
	f.rangeClaims++
	if len(f.ranges) == 0 {
		return nil, nil
	}
	// Real NextRange returns the same active row until it is done.
	rng := *f.ranges[0]
	return &rng, nil
}

func (f *fakeWorkerStore) CompleteRange(context.Context, *Range) error {
	f.completed++
	return nil
}

func (f *fakeWorkerStore) CommitOutcome(ctx context.Context, out Outcome, _ ingest.Publisher) (uuid.UUID, error) {
	if f.failCancelled && ctx.Err() != nil {
		return uuid.Nil, ctx.Err()
	}
	f.commits = append(f.commits, out)
	if out.RangeID != uuid.Nil && len(f.ranges) > 0 && f.ranges[0].ID == out.RangeID {
		f.ranges[0].LastTIN = out.NextTIN
		f.ranges[0].ConsecutiveAbsent = out.ConsecutiveAbsent
		if out.CompleteRange {
			f.ranges = f.ranges[1:]
		}
	}
	if f.onCommit != nil {
		f.onCommit(out)
	}
	return uuid.New(), nil
}

func (f *fakeWorkerStore) IsClaimed(context.Context, string) (bool, error) { return f.claimed, nil }

func (f *fakeWorkerStore) LegalConditions(context.Context) (map[string]business.BusinessType, error) {
	if f.legal == nil {
		return map[string]business.BusinessType{"1": business.SoleProprietorship}, nil
	}
	return f.legal, nil
}

func (f *fakeWorkerStore) EnqueueDueTINs(context.Context) (int64, error) {
	f.enqueueCalls++
	return f.enqueued, nil
}

func (f *fakeWorkerStore) GetProbe(_ context.Context, tin string) (*Probe, error) {
	if probe, ok := f.probes[tin]; ok && probe != nil {
		return probe, nil
	}
	return nil, ErrNotFound
}

func (f *fakeWorkerStore) SkipRangeTIN(_ context.Context, r *Range, nextTIN int64) error {
	f.skips++
	if len(f.ranges) > 0 && f.ranges[0].ID == r.ID {
		f.ranges[0].LastTIN = nextTIN
	}
	if f.onSkip != nil {
		f.onSkip()
	}
	return nil
}

func (f *fakeWorkerStore) ReleaseJob(_ context.Context, tin string) error {
	f.released = append(f.released, tin)
	return nil
}

func (f *fakeWorkerStore) ReclaimStaleJobs(_ context.Context, _ time.Time) (int64, error) {
	f.reclaimCalls++
	return 0, nil
}

var workerNow = time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

func testWorkerConfig() WorkerConfig {
	return WorkerConfig{
		Enabled:         true,
		Budget:          1000,
		PriorityReserve: 10,
		StopAfterAbsent: 3,
		RecheckFetched:  90 * 24 * time.Hour,
		RecheckAbsent:   180 * 24 * time.Hour,
		ClaimedRecheck:  30 * 24 * time.Hour,
	}
}

func testWorker(portal Portal, store *fakeWorkerStore, cfg WorkerConfig) (*Worker, context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	worker := NewWorker(portal, store, nil, nil, cfg)
	worker.now = func() time.Time { return workerNow }
	worker.sleep = func(ctx context.Context, _ time.Duration) error {
		<-ctx.Done()
		return ctx.Err()
	}
	return worker, ctx, cancel
}

func testRange(last int64) *Range {
	return &Range{
		ID:       uuid.New(),
		Name:     "test-range",
		Status:   "active",
		StartTIN: 0,
		EndTIN:   100,
		LastTIN:  last,
	}
}

func workerRegistration(tin, name string, licences ...string) *Registration {
	reg := &Registration{
		Tin:           tin,
		LegalCondtion: "1",
		RegNo:         "REG-" + tin,
		RegDate:       "4/15/2020",
		BusinessName:  name,
		Businesses:    make([]LicenseSummary, 0, len(licences)),
	}
	for _, number := range licences {
		reg.Businesses = append(reg.Businesses, LicenseSummary{LicenceNumber: number})
	}
	return reg
}

func workerDetail(number string) *LicenseDetail {
	return &LicenseDetail{
		LicenceNumber: number,
		Status:        1,
		RenewedTo:     "2026-07-07T00:00:00",
		AddressInfo:   &AddressInfo{Region: strPtr("Addis Ababa"), Zone: strPtr("Addis Ababa"), Woreda: strPtr("Bole"), Kebele: strPtr("01"), HouseNo: strPtr("1440"), MobilePhone: strPtr("0913566550")},
	}
}

func TestWorkerFetchesAndCommitsFetched(t *testing.T) {
	portal := &fakeWorkerPortal{
		reg: func(tin string) (*Registration, error) {
			return workerRegistration(tin, "ASSEFA DEMISSE", "L-1", "L-2"), nil
		},
		lic: func(licenseNo, _ string) (*LicenseDetail, error) { return workerDetail(licenseNo), nil },
	}
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())
	store.onCommit = func(Outcome) { cancel() }

	require.NoError(t, worker.Run(runCtx))

	require.Len(t, store.commits, 1)
	out := store.commits[0]
	assert.Equal(t, ProbeFetched, out.Status)
	assert.Equal(t, 3, out.HTTPRequests)
	assert.Equal(t, 1, out.TinLookups)
	assert.Equal(t, 2, out.LicenseLookups)
	assert.Equal(t, int64(1), out.NextTIN)
	require.NotNil(t, out.Record)
	assert.NotNil(t, out.RangeID)
	assert.Equal(t, workerNow.Add(90*24*time.Hour), out.NextAttemptAt)
}

func TestWorkerAbsentAdvancesCursor(t *testing.T) {
	portal := &fakeWorkerPortal{reg: func(string) (*Registration, error) { return nil, ErrNotFound }}
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())
	store.onCommit = func(Outcome) { cancel() }

	require.NoError(t, worker.Run(runCtx))

	require.Len(t, store.commits, 1)
	out := store.commits[0]
	assert.Equal(t, ProbeAbsent, out.Status)
	assert.Equal(t, 204, out.HTTPStatus)
	assert.Equal(t, int64(1), out.NextTIN)
	assert.Equal(t, 1, out.ConsecutiveAbsent)
	assert.Equal(t, workerNow.Add(180*24*time.Hour), out.NextAttemptAt)
}

func TestWorkerRateLimitMarksFailedNotAbsent(t *testing.T) {
	portal := &fakeWorkerPortal{reg: func(string) (*Registration, error) { return nil, ErrRateLimited }}
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())
	store.onCommit = func(Outcome) { cancel() }

	require.NoError(t, worker.Run(runCtx))

	require.Len(t, store.commits, 1)
	out := store.commits[0]
	assert.Equal(t, ProbeFailed, out.Status)
	assert.NotEqual(t, ProbeAbsent, out.Status)
	assert.False(t, out.NextAttemptAt.IsZero())
}

func TestWorkerLicenceFailureIsPartial(t *testing.T) {
	portal := &fakeWorkerPortal{
		reg: func(tin string) (*Registration, error) { return workerRegistration(tin, "ASSEFA DEMISSE", "L-1"), nil },
		lic: func(string, string) (*LicenseDetail, error) { return nil, errors.New("boom") },
	}
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())
	store.onCommit = func(Outcome) { cancel() }

	require.NoError(t, worker.Run(runCtx))

	require.Len(t, store.commits, 1)
	assert.Equal(t, ProbePartial, store.commits[0].Status)
	assert.Equal(t, 2, store.commits[0].HTTPRequests)
	assert.Equal(t, workerNow.Add(6*time.Hour), store.commits[0].NextAttemptAt)
}

func TestWorkerLicenceNotFoundIsPartial(t *testing.T) {
	portal := &fakeWorkerPortal{
		reg: func(tin string) (*Registration, error) { return workerRegistration(tin, "ASSEFA DEMISSE", "L-1"), nil },
		lic: func(string, string) (*LicenseDetail, error) { return nil, ErrNotFound },
	}
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())
	store.onCommit = func(Outcome) { cancel() }

	require.NoError(t, worker.Run(runCtx))

	require.Len(t, store.commits, 1)
	assert.Equal(t, ProbePartial, store.commits[0].Status)
	require.NotNil(t, store.commits[0].Record)
}

func TestWorkerUsesClaimedRecheck(t *testing.T) {
	portal := &fakeWorkerPortal{
		reg: func(tin string) (*Registration, error) { return workerRegistration(tin, "ASSEFA DEMISSE"), nil },
		lic: func(string, string) (*LicenseDetail, error) { return nil, ErrNotFound },
	}
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}, claimed: true}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())
	store.onCommit = func(Outcome) { cancel() }

	require.NoError(t, worker.Run(runCtx))

	require.Len(t, store.commits, 1)
	assert.Equal(t, ProbeFetched, store.commits[0].Status)
	assert.Equal(t, workerNow.Add(30*24*time.Hour), store.commits[0].NextAttemptAt)
}

func TestWorkerSkipsEmptyLegalName(t *testing.T) {
	portal := &fakeWorkerPortal{
		reg: func(tin string) (*Registration, error) { return workerRegistration(tin, ""), nil },
	}
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())
	store.onCommit = func(Outcome) { cancel() }

	require.NoError(t, worker.Run(runCtx))

	require.Len(t, store.commits, 1)
	assert.Equal(t, ProbeSkipped, store.commits[0].Status)
	assert.Equal(t, int64(1), store.commits[0].NextTIN)
	assert.Equal(t, workerNow.Add(30*24*time.Hour), store.commits[0].NextAttemptAt)
}

func TestWorkerStopsRangeAfterConsecutiveAbsent(t *testing.T) {
	portal := &fakeWorkerPortal{reg: func(string) (*Registration, error) { return nil, ErrNotFound }}
	rng := testRange(0)
	rng.ConsecutiveAbsent = 2
	store := &fakeWorkerStore{ranges: []*Range{rng}}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())
	store.onCommit = func(Outcome) { cancel() }

	require.NoError(t, worker.Run(runCtx))

	require.Len(t, store.commits, 1)
	assert.True(t, store.commits[0].CompleteRange)
	assert.Equal(t, 3, store.commits[0].ConsecutiveAbsent)
}

func TestWorkerPriorityJobBeatsRange(t *testing.T) {
	portal := &fakeWorkerPortal{
		reg: func(tin string) (*Registration, error) { return workerRegistration(tin, "ASSEFA DEMISSE"), nil },
	}
	store := &fakeWorkerStore{
		jobs:   []*Job{{TIN: "0036747459", Priority: 100}},
		ranges: []*Range{testRange(0)},
	}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())
	store.onCommit = func(Outcome) { cancel() }

	require.NoError(t, worker.Run(runCtx))

	require.Len(t, store.commits, 1)
	assert.Equal(t, "0036747459", store.commits[0].TIN)
	assert.Equal(t, "0036747459", store.commits[0].JobTIN)
	assert.Zero(t, store.rangeClaims, "a priority job is claimed before any range")
}

func TestWorkerHonorsBackgroundBudget(t *testing.T) {
	portal := &fakeWorkerPortal{
		reg: func(tin string) (*Registration, error) { return workerRegistration(tin, "ASSEFA DEMISSE"), nil },
	}
	cfg := testWorkerConfig()
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}, usage: cfg.Budget}
	worker, runCtx, cancel := testWorker(portal, store, cfg)
	worker.sleep = func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	}

	require.NoError(t, worker.Run(runCtx))
	assert.Zero(t, portal.regCalls)
	assert.Empty(t, store.commits)
}

func TestWorkerPausesAfterFiveRateLimits(t *testing.T) {
	portal := &fakeWorkerPortal{reg: func(string) (*Registration, error) { return nil, ErrRateLimited }}
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())
	store.onCommit = func(Outcome) {
		if len(store.commits) == 5 {
			cancel()
		}
	}

	require.NoError(t, worker.Run(runCtx))

	assert.Len(t, store.commits, 5)
	assert.Contains(t, store.heartbeats, "paused_waf")
}

func TestWorkerEnqueuesDueProbes(t *testing.T) {
	portal := &fakeWorkerPortal{reg: func(tin string) (*Registration, error) {
		return workerRegistration(tin, "ASSEFA DEMISSE"), nil
	}}
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())
	store.onCommit = func(Outcome) { cancel() }

	require.NoError(t, worker.Run(runCtx))
	assert.GreaterOrEqual(t, store.enqueueCalls, 1, "run must turn due probes into jobs")
	assert.GreaterOrEqual(t, store.reclaimCalls, 1, "run must reclaim stale running jobs")
}

func TestWorkerSkipsFreshProbe(t *testing.T) {
	next := workerNow.Add(time.Hour)
	portal := &fakeWorkerPortal{reg: func(string) (*Registration, error) {
		t.Fatal("fresh probe must not be fetched again")
		return nil, nil
	}}
	store := &fakeWorkerStore{
		ranges: []*Range{testRange(0)},
		probes: map[string]*Probe{"0000000000": {Status: string(ProbeFetched), NextAttemptAt: &next}},
	}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())
	store.onSkip = cancel

	require.NoError(t, worker.Run(runCtx))
	assert.Equal(t, 1, store.skips)
	assert.Zero(t, portal.regCalls)
	assert.Empty(t, store.commits)
}

func TestWorkerReleasesJobWhenBudgetExhausted(t *testing.T) {
	cfg := testWorkerConfig()
	cfg.Budget = 10
	cfg.PriorityReserve = 0
	store := &fakeWorkerStore{
		usage: cfg.Budget,
		jobs:  []*Job{{TIN: "0036747459", Priority: 100}},
	}
	portal := &fakeWorkerPortal{}
	worker, runCtx, cancel := testWorker(portal, store, cfg)
	worker.sleep = func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	}

	require.NoError(t, worker.Run(runCtx))
	assert.Equal(t, []string{"0036747459"}, store.released)
	assert.Empty(t, store.commits)
}

func TestWorkerCountsRetryAttempts(t *testing.T) {
	portal := &fakeWorkerPortal{
		attempts: 2, // the shared fetcher retried once
		reg: func(tin string) (*Registration, error) {
			return workerRegistration(tin, "ASSEFA DEMISSE"), nil
		},
	}
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())
	store.onCommit = func(Outcome) { cancel() }

	require.NoError(t, worker.Run(runCtx))
	require.Len(t, store.commits, 1)
	assert.Equal(t, 2, store.commits[0].HTTPRequests)
}

func TestWorkerPermanentErrorIsSkipped(t *testing.T) {
	portal := &fakeWorkerPortal{reg: func(string) (*Registration, error) {
		return nil, errors.Join(ErrPermanent, errors.New("bad request"))
	}}
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())
	store.onCommit = func(Outcome) { cancel() }

	require.NoError(t, worker.Run(runCtx))
	require.Len(t, store.commits, 1)
	assert.Equal(t, ProbeSkipped, store.commits[0].Status)
	assert.Equal(t, workerNow.Add(30*24*time.Hour), store.commits[0].NextAttemptAt)
}

func TestWorkerPriorityReserveRunsAboveBackgroundCap(t *testing.T) {
	cfg := testWorkerConfig()
	cfg.Budget = 10
	cfg.PriorityReserve = 5
	portal := &fakeWorkerPortal{reg: func(tin string) (*Registration, error) {
		return workerRegistration(tin, "ASSEFA DEMISSE"), nil
	}}
	store := &fakeWorkerStore{
		usage: 10, // background cap reached, reserve still available
		jobs:  []*Job{{TIN: "0036747459", Priority: 100}},
	}
	worker, runCtx, cancel := testWorker(portal, store, cfg)
	store.onCommit = func(Outcome) { cancel() }

	require.NoError(t, worker.Run(runCtx))
	require.Len(t, store.commits, 1, "a priority job may use the reserve")
	assert.Equal(t, "0036747459", store.commits[0].TIN)
}

func TestWorkerPausesAnHourAfterFiveRateLimits(t *testing.T) {
	portal := &fakeWorkerPortal{reg: func(string) (*Registration, error) { return nil, ErrRateLimited }}
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())

	var paused []time.Duration
	worker.sleep = func(ctx context.Context, d time.Duration) error {
		paused = append(paused, d)
		if d == time.Hour {
			cancel()
			return ctx.Err()
		}
		return nil
	}

	require.NoError(t, worker.Run(runCtx))
	assert.Len(t, store.commits, 5)
	assert.Contains(t, paused, time.Hour, "five consecutive 417s must pause the worker")
	assert.Contains(t, store.heartbeats, "paused_waf")
	assert.Equal(t, 5, portal.regCalls, "no fetch happens during the pause")
}

func TestWorkerCancelledContextIsClean(t *testing.T) {
	portal := &fakeWorkerPortal{reg: func(string) (*Registration, error) {
		t.Fatal("a cancelled worker must not fetch")
		return nil, nil
	}}
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}}
	worker, runCtx, cancel := testWorker(portal, store, testWorkerConfig())
	cancel()

	require.NoError(t, worker.Run(runCtx))
	assert.Zero(t, portal.regCalls)
}

func TestWorkerReleasesJobWhenShutdownInterrupts(t *testing.T) {
	store := &fakeWorkerStore{
		jobs:          []*Job{{TIN: "0036747459", Priority: 100}},
		failCancelled: true,
	}
	var cancel context.CancelFunc
	portal := &fakeWorkerPortal{reg: func(string) (*Registration, error) {
		cancel()
		return nil, context.Canceled
	}}
	worker, runCtx, cancelFn := testWorker(portal, store, testWorkerConfig())
	cancel = cancelFn

	require.NoError(t, worker.Run(runCtx))
	assert.Equal(t, []string{"0036747459"}, store.released, "an interrupted job returns to the queue")
}

func TestWorkerBacksOffAfterConsecutiveFailures(t *testing.T) {
	portal := &fakeWorkerPortal{reg: func(string) (*Registration, error) {
		return nil, ingest.ErrTransient
	}}
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}}
	cfg := testWorkerConfig()
	cfg.MaxConsecutiveFailures = 3
	cfg.FailureBackoff = time.Minute
	worker, runCtx, cancel := testWorker(portal, store, cfg)
	store.onCommit = func(Outcome) {
		if len(store.commits) == 3 {
			cancel()
		}
	}

	require.NoError(t, worker.Run(runCtx))

	assert.Len(t, store.commits, 3)
	assert.Contains(t, store.heartbeats, "portal errors; backing off")
}
