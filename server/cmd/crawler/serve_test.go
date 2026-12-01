package main

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/config"
	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/control"
	ingeststore "hubel/server/internal/ingest/store"
)

// --- fake control plane -----------------------------------------------------

type completionCall struct {
	version int64
	note    string
}

type fakeControl struct {
	mu         sync.Mutex
	state      control.State
	commands   []control.Command
	worker     *control.WorkerState
	heartbeats int
	completes  []completionCall
	nextID     int64
}

func newFakeControl(desired string) *fakeControl {
	return &fakeControl{state: control.State{
		Source: "addisbiz", DesiredState: desired, Version: 3,
		UpdatedBy: "admin", UpdatedAt: time.Now(),
	}}
}

func (f *fakeControl) Get(context.Context, string) (control.State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.state.Source == "" {
		return control.State{}, control.ErrNoControlRow
	}
	return f.state, nil
}

func (f *fakeControl) CompleteRunGuarded(_ context.Context, _ string, version int64, note, updatedBy string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.completes = append(f.completes, completionCall{version: version, note: note})
	if f.state.Version != version || f.state.DesiredState != control.DesiredRunning {
		return false, nil
	}
	f.state.DesiredState = control.DesiredStopped
	f.state.Version++
	f.state.Note = note
	f.state.UpdatedBy = updatedBy
	return true, nil
}

func (f *fakeControl) PendingCommands(_ context.Context, source string, commands []string, limit int) ([]control.Command, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	allowed := map[string]bool{}
	for _, c := range commands {
		allowed[c] = true
	}
	out := make([]control.Command, 0, limit)
	for _, c := range f.commands {
		if c.Source != source || c.ConsumedAt != nil || !allowed[c.Command] {
			continue
		}
		out = append(out, c)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

func (f *fakeControl) ClaimCommand(_ context.Context, id int64, workerID string) (*control.Command, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.commands {
		c := &f.commands[i]
		if c.ID != id || c.ConsumedAt != nil {
			continue
		}
		now := time.Now()
		w := workerID
		r := "running"
		c.ConsumedAt = &now
		c.ConsumedBy = &w
		c.Result = &r
		copy := *c
		return &copy, true, nil
	}
	return nil, false, nil
}

func (f *fakeControl) FinishCommand(_ context.Context, id int64, result, errText string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.commands {
		if f.commands[i].ID != id {
			continue
		}
		r, e := result, errText
		f.commands[i].Result = &r
		f.commands[i].Error = &e
	}
	return nil
}

func (f *fakeControl) Heartbeat(_ context.Context, st control.WorkerState) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	st.LastSeen = time.Now()
	f.worker = &st
	f.heartbeats++
	return nil
}

func (f *fakeControl) GetWorkerState(context.Context, string) (*control.WorkerState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.worker, nil
}

func (f *fakeControl) setDesired(state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state.DesiredState = state
	f.state.Version++
}

func (f *fakeControl) addCommand(command string, args string) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	if args == "" {
		args = "{}"
	}
	f.commands = append(f.commands, control.Command{
		ID: f.nextID, Source: "addisbiz", Command: command,
		Args: json.RawMessage(args), RequestedBy: "admin", RequestedAt: time.Now(),
	})
	return f.nextID
}

func (f *fakeControl) commandResult(id int64) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.commands {
		if c.ID == id && c.Result != nil {
			return *c.Result
		}
	}
	return ""
}

func (f *fakeControl) completionCalls() []completionCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]completionCall(nil), f.completes...)
}

func (f *fakeControl) workerState() *control.WorkerState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.worker
}

// --- fake source and run state ---------------------------------------------

type fakePageSource struct {
	mu        sync.Mutex
	runs      int
	runFn     func(context.Context) error
	retries   int
	retryErr  error
	retryHook func()
}

func (f *fakePageSource) Name() string { return "addisbiz" }

func (f *fakePageSource) Run(ctx context.Context, _ ingest.Deps) error {
	f.mu.Lock()
	f.runs++
	fn := f.runFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return nil
}

// Status makes the fake a page source (ingest.Reporter, not SourceReporter).
func (f *fakePageSource) Status(context.Context, uuid.UUID) (any, error) { return nil, nil }

func (f *fakePageSource) SourceRetry(context.Context) (int64, error) {
	f.mu.Lock()
	f.retries++
	err := f.retryErr
	hook := f.retryHook
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	return 1, err
}

func (f *fakePageSource) runCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runs
}

func (f *fakePageSource) retryCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.retries
}

type fakeRuns struct {
	mu         sync.Mutex
	latest     *ingest.Run
	status     string
	usage      int64
	incomplete *ingest.Run
	paused     []uuid.UUID
	cancelled  []uuid.UUID
}

func (f *fakeRuns) latestRun(context.Context, string) (*ingest.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.latest, nil
}

func (f *fakeRuns) runStatus(context.Context, uuid.UUID) (ingeststore.RunStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	status := f.status
	var id uuid.UUID
	if f.latest != nil {
		status = f.latest.Status
		id = f.latest.ID
	}
	return ingeststore.RunStatus{Run: ingest.Run{ID: id, Source: "addisbiz", Status: status}}, nil
}

func (f *fakeRuns) incompleteRun(context.Context, string) (*ingest.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.incomplete, nil
}

func (f *fakeRuns) markRun(_ context.Context, id uuid.UUID, status string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if status == "paused" {
		f.paused = append(f.paused, id)
	}
	return nil
}

func (f *fakeRuns) cancelRun(_ context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelled = append(f.cancelled, id)
	return nil
}

func (f *fakeRuns) usageNow(context.Context, string, time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.usage, nil
}

func (f *fakeRuns) cancelledIDs() []uuid.UUID {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]uuid.UUID(nil), f.cancelled...)
}

// --- runner helper ----------------------------------------------------------

func newTestRunner(src ingest.Source, ctl *fakeControl, runs *fakeRuns) *serveRunner {
	rt := &cliRuntime{
		LatestRun:     runs.latestRun,
		RunStatus:     runs.runStatus,
		IncompleteRun: runs.incompleteRun,
		MarkRun:       runs.markRun,
		CancelRun:     runs.cancelRun,
		Usage:         runs.usageNow,
	}
	return &serveRunner{
		src: src, source: "addisbiz", rt: rt, control: ctl, workerID: "test-worker",
		poll: 2 * time.Millisecond, env: true, budget: 100,
		log: zerolog.Nop(), now: time.Now, sleep: sleepContext,
		hbInterval: 2 * time.Millisecond, backoffMin: 2 * time.Millisecond, backoffMax: 5 * time.Millisecond,
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestServePauseCancelsRun(t *testing.T) {
	ctl := newFakeControl(control.DesiredRunning)
	src := &fakePageSource{runFn: func(ctx context.Context) error {
		<-ctx.Done()
		return nil
	}}
	runs := &fakeRuns{}
	runner := newTestRunner(src, ctl, runs)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.serve(ctx) }()

	waitFor(t, "the source to start", func() bool { return src.runCount() == 1 })
	ctl.setDesired(control.DesiredPaused)
	waitFor(t, "worker heartbeat paused", func() bool {
		st := ctl.workerState()
		return st != nil && st.Mode == control.DesiredPaused
	})

	cancel()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("serve did not stop")
	}
}

func TestServeHeartbeatsAndConsumesRetryDuringRun(t *testing.T) {
	ctl := newFakeControl(control.DesiredRunning)
	src := &fakePageSource{runFn: func(ctx context.Context) error {
		<-ctx.Done()
		return nil
	}}
	runs := &fakeRuns{}
	runner := newTestRunner(src, ctl, runs)
	cmdID := ctl.addCommand(control.CommandRetry, "{}")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.serve(ctx) }()

	waitFor(t, "the retry to execute", func() bool { return src.retryCount() == 1 })
	waitFor(t, "at least two heartbeats", func() bool {
		ctl.mu.Lock()
		defer ctl.mu.Unlock()
		return ctl.heartbeats >= 2
	})
	assert.Equal(t, "ok", ctl.commandResult(cmdID))

	cancel()
	<-done
}

func TestServeStopCancelsThePausedPageRun(t *testing.T) {
	ctl := newFakeControl(control.DesiredRunning)
	src := &fakePageSource{runFn: func(ctx context.Context) error {
		<-ctx.Done()
		return nil
	}}
	runID := uuid.New()
	runs := &fakeRuns{
		latest: &ingest.Run{ID: runID, Source: "addisbiz", Status: "paused"},
	}
	runner := newTestRunner(src, ctl, runs)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.serve(ctx) }()

	waitFor(t, "the source to start", func() bool { return src.runCount() == 1 })
	ctl.setDesired(control.DesiredStopped)
	waitFor(t, "the paused run to be cancelled", func() bool {
		return len(runs.cancelledIDs()) > 0
	})
	waitFor(t, "worker heartbeat stopped", func() bool {
		st := ctl.workerState()
		return st != nil && st.Mode == control.DesiredStopped
	})

	cancel()
	<-done
}

func TestServeReconciliation(t *testing.T) {
	runID := uuid.New()
	run := &ingest.Run{ID: runID, Source: "addisbiz", Status: "running"}

	t.Run("stopped intent cancels a stale running run", func(t *testing.T) {
		ctl := newFakeControl(control.DesiredStopped)
		runs := &fakeRuns{incomplete: run}
		runner := newTestRunner(&fakePageSource{}, ctl, runs)
		require.NoError(t, runner.reconcile(context.Background()))
		assert.Equal(t, []uuid.UUID{runID}, runs.cancelledIDs())
	})

	t.Run("paused intent pauses a stale running run", func(t *testing.T) {
		ctl := newFakeControl(control.DesiredPaused)
		runs := &fakeRuns{incomplete: run}
		runner := newTestRunner(&fakePageSource{}, ctl, runs)
		require.NoError(t, runner.reconcile(context.Background()))
		assert.Equal(t, []uuid.UUID{runID}, runs.paused)
	})

	t.Run("stopped intent cancels a stale paused run", func(t *testing.T) {
		ctl := newFakeControl(control.DesiredStopped)
		paused := &ingest.Run{ID: runID, Source: "addisbiz", Status: "paused"}
		runs := &fakeRuns{incomplete: paused}
		runner := newTestRunner(&fakePageSource{}, ctl, runs)
		require.NoError(t, runner.reconcile(context.Background()))
		assert.Equal(t, []uuid.UUID{runID}, runs.cancelledIDs())
	})

	t.Run("running intent leaves the run alone", func(t *testing.T) {
		ctl := newFakeControl(control.DesiredRunning)
		runs := &fakeRuns{incomplete: run}
		runner := newTestRunner(&fakePageSource{}, ctl, runs)
		require.NoError(t, runner.reconcile(context.Background()))
		assert.Empty(t, runs.cancelledIDs())
		assert.Empty(t, runs.paused)
	})
}

func TestServeCompletionStopsIntent(t *testing.T) {
	ctl := newFakeControl(control.DesiredRunning)
	runID := uuid.New()
	runs := &fakeRuns{latest: &ingest.Run{ID: runID, Source: "addisbiz", Status: "completed"}}
	runner := newTestRunner(&fakePageSource{}, ctl, runs)
	runner.once = true

	require.NoError(t, runner.runLoop(context.Background()))

	calls := ctl.completionCalls()
	require.Len(t, calls, 1)
	assert.Equal(t, int64(3), calls[0].version)
	assert.Equal(t, control.DesiredStopped, runner.modeValue())
	state, err := ctl.Get(context.Background(), "addisbiz")
	require.NoError(t, err)
	assert.Equal(t, control.DesiredStopped, state.DesiredState)
}

func TestServeBudgetPauseDoesNotTightLoop(t *testing.T) {
	ctl := newFakeControl(control.DesiredRunning)
	runID := uuid.New()
	runs := &fakeRuns{
		latest: &ingest.Run{ID: runID, Source: "addisbiz", Status: "paused"},
		usage:  500,
	}
	src := &fakePageSource{}
	runner := newTestRunner(src, ctl, runs)
	runner.budget = 100
	runner.budgetWait = func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.runLoop(ctx) }()

	waitFor(t, "the first run", func() bool { return src.runCount() == 1 })
	time.Sleep(30 * time.Millisecond)
	assert.Equal(t, 1, src.runCount(), "a budget pause must not re-enter the run")
	assert.Empty(t, ctl.completionCalls(), "a paused run is not a completed run")
	assert.Equal(t, control.DesiredPaused, runner.modeValue())

	cancel()
	<-done
}

func TestServeEnvDisabledClaimsNoWork(t *testing.T) {
	ctl := newFakeControl(control.DesiredRunning)
	src := &fakePageSource{}
	runs := &fakeRuns{}
	runner := newTestRunner(src, ctl, runs)
	runner.env = false
	runner.once = true

	require.NoError(t, runner.runLoop(context.Background()))
	assert.Zero(t, src.runCount())
	assert.Equal(t, "disabled", runner.modeValue())

	require.NoError(t, runner.writeHeartbeat(context.Background()))
	st := ctl.workerState()
	require.NotNil(t, st)
	assert.Equal(t, "disabled", st.Mode)
	assert.False(t, st.EnvEnabled)
}

func TestServeMissingControlRowIsStopped(t *testing.T) {
	ctl := &fakeControl{}
	src := &fakePageSource{}
	runner := newTestRunner(src, ctl, &fakeRuns{})
	runner.once = true

	require.NoError(t, runner.runLoop(context.Background()))
	assert.Zero(t, src.runCount())
	assert.Equal(t, control.DesiredStopped, runner.modeValue())
}

func TestServeStopCancelsAPausedIncompleteRun(t *testing.T) {
	ctl := newFakeControl(control.DesiredStopped)
	runID := uuid.New()
	runs := &fakeRuns{incomplete: &ingest.Run{ID: runID, Source: "addisbiz", Status: "paused"}}
	runner := newTestRunner(&fakePageSource{}, ctl, runs)
	runner.once = true

	require.NoError(t, runner.runLoop(context.Background()))
	assert.Equal(t, []uuid.UUID{runID}, runs.cancelledIDs(),
		"Stop must abandon a run left paused by Pause")
}

func TestServeStartNewCancelsIncompleteRun(t *testing.T) {
	ctl := newFakeControl(control.DesiredRunning)
	runID := uuid.New()
	runs := &fakeRuns{incomplete: &ingest.Run{ID: runID, Source: "addisbiz", Status: "paused"}}
	src := &fakePageSource{}
	runner := newTestRunner(src, ctl, runs)
	runner.once = true
	cmdID := ctl.addCommand(control.CommandStart, `{"mode":"new"}`)

	require.NoError(t, runner.runLoop(context.Background()))
	assert.Equal(t, []uuid.UUID{runID}, runs.cancelledIDs(),
		"start with mode=new must cancel the incomplete run")
	assert.Equal(t, 1, src.runCount())
	assert.Equal(t, "applied", ctl.commandResult(cmdID))
}

func TestServeFailedStartDoesNotCompleteStaleRun(t *testing.T) {
	ctl := newFakeControl(control.DesiredRunning)
	runID := uuid.New()
	runs := &fakeRuns{latest: &ingest.Run{ID: runID, Source: "addisbiz", Status: "completed"}}
	src := &fakePageSource{runFn: func(context.Context) error {
		return errors.New("source is already locked by another crawler")
	}}
	runner := newTestRunner(src, ctl, runs)
	runner.once = true

	require.NoError(t, runner.runLoop(context.Background()))
	assert.Empty(t, ctl.completionCalls(),
		"a failed start must not claim a previous completed run completed")
	assert.Equal(t, "error", runner.modeValue())
}

func TestServeBudgetWaitControlChangeKeepsWorkerAlive(t *testing.T) {
	ctl := newFakeControl(control.DesiredRunning)
	runID := uuid.New()
	runs := &fakeRuns{
		latest: &ingest.Run{ID: runID, Source: "addisbiz", Status: "paused"},
		usage:  500,
	}
	src := &fakePageSource{}
	runner := newTestRunner(src, ctl, runs)
	runner.budget = 100
	runner.budgetWait = func(context.Context) error {
		ctl.setDesired(control.DesiredStopped)
		return errControlChanged
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.runLoop(ctx) }()

	waitFor(t, "the budget-paused run", func() bool { return src.runCount() == 1 })
	time.Sleep(20 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("runLoop exited during a budget wait: %v", err)
	default:
	}
	cancel()
	<-done
}

func TestServeEnvDisabledSkipsServiceCommands(t *testing.T) {
	ctl := newFakeControl(control.DesiredRunning)
	reindexed := 0
	runner := newTestRunner(&fakePageSource{}, ctl, &fakeRuns{})
	runner.env = false
	runner.rt.Reindex = func(context.Context, string, int) (int, error) {
		reindexed++
		return 1, nil
	}
	cmdID := ctl.addCommand(control.CommandReindex, "{}")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runner.executeCommands(ctx)
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	<-done

	assert.Zero(t, reindexed, "CRAWLER_ENABLED=false must not execute reindex")
	assert.Empty(t, ctl.commandResult(cmdID), "the command stays pending while disabled")
}

func TestServeRunsSurveyCommandWhenIdle(t *testing.T) {
	ctl := newFakeControl(control.DesiredStopped)
	ctl.commands = []control.Command{{ID: 1, Source: "etrade", Command: "survey", Args: json.RawMessage(`{"anchors":[67000000]}`)}}
	src := &fakePageSource{}
	runs := &fakeRuns{}
	runner := newTestRunner(src, ctl, runs)
	runner.source = "etrade"
	called := make(chan string, 1)
	runner.rt.Survey = func(_ context.Context, args json.RawMessage) (string, error) {
		called <- string(args)
		return `{"requests":100}`, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = runner.serve(ctx) }()

	select {
	case got := <-called:
		assert.JSONEq(t, `{"anchors":[67000000]}`, got)
	case <-time.After(3 * time.Second):
		t.Fatal("survey command was not executed")
	}
	waitFor(t, "survey result recorded", func() bool {
		ctl.mu.Lock()
		defer ctl.mu.Unlock()
		return ctl.commands[0].Result != nil && *ctl.commands[0].Result == `{"requests":100}`
	})
}

func TestServeRunsBackfillCategoriesCommandWhenIdle(t *testing.T) {
	ctl := newFakeControl(control.DesiredStopped)
	ctl.commands = []control.Command{{ID: 1, Source: "etrade", Command: "backfill_categories", Args: json.RawMessage(`{"chunk_size":100}`)}}
	runner := newTestRunner(&fakePageSource{}, ctl, &fakeRuns{})
	runner.source = "etrade"
	called := make(chan string, 1)
	runner.rt.BackfillCategories = func(_ context.Context, args json.RawMessage) (string, error) {
		called <- string(args)
		return "updated 4 categories across 2 businesses", nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = runner.serve(ctx) }()

	select {
	case got := <-called:
		assert.JSONEq(t, `{"chunk_size":100}`, got)
	case <-time.After(3 * time.Second):
		t.Fatal("backfill_categories command was not executed")
	}
	waitFor(t, "backfill result recorded", func() bool {
		ctl.mu.Lock()
		defer ctl.mu.Unlock()
		return ctl.commands[0].Result != nil && *ctl.commands[0].Result == "updated 4 categories across 2 businesses"
	})
}

func TestServeSurveyCommandErrorIsRecorded(t *testing.T) {
	ctl := newFakeControl(control.DesiredStopped)
	ctl.commands = []control.Command{{ID: 1, Source: "etrade", Command: "survey", Args: json.RawMessage(`{}`)}}
	runner := newTestRunner(&fakePageSource{}, ctl, &fakeRuns{})
	runner.source = "etrade"
	runner.rt.Survey = func(context.Context, json.RawMessage) (string, error) {
		return "", errors.New("another etrade process holds the lock")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = runner.serve(ctx) }()

	waitFor(t, "survey error recorded", func() bool {
		ctl.mu.Lock()
		defer ctl.mu.Unlock()
		return ctl.commands[0].Error != nil && *ctl.commands[0].Error != ""
	})
	ctl.mu.Lock()
	defer ctl.mu.Unlock()
	assert.Contains(t, *ctl.commands[0].Error, "holds the lock")
}

func TestSurveyArgsDefaults(t *testing.T) {
	cfg := &config.Config{SurveySamplesPerAnchor: 100, SurveyMinHitRate: 0.2, EtradeMaxRangeWidth: 1_000_000}

	got, err := parseSurveyArgs(json.RawMessage(`{}`), cfg)
	require.NoError(t, err)
	assert.Equal(t, 100, got.Samples)
	assert.InDelta(t, 0.2, got.MinHitRate, 1e-9)
	assert.True(t, got.Refine && got.Seed)
	assert.Empty(t, got.Anchors)

	explicit, err := parseSurveyArgs(json.RawMessage(`{"anchors":[67000000],"samples":50,"min_hit_rate":0.05,"refine":false,"seed":true}`), cfg)
	require.NoError(t, err)
	assert.Equal(t, []int64{67_000_000}, explicit.Anchors)
	assert.Equal(t, 50, explicit.Samples)
	assert.InDelta(t, 0.05, explicit.MinHitRate, 1e-9)
	assert.False(t, explicit.Refine)
	assert.True(t, explicit.Seed)

	_, err = parseSurveyArgs(json.RawMessage(`{"samples":-1}`), cfg)
	assert.Error(t, err)
	_, err = parseSurveyArgs(json.RawMessage(`{"anchors":[-1]}`), cfg)
	assert.Error(t, err)
}
