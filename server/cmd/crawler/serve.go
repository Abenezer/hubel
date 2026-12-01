package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/control"
	"hubel/server/internal/ingest/pagecrawl"
)

// errControlChanged means the operator changed intent while the worker was
// waiting; the worker goes back to the idle branch instead of exiting.
var errControlChanged = errors.New("control changed")

const (
	defaultServePoll = 3 * time.Second
	heartbeatEvery   = 10 * time.Second
	backoffBase      = time.Minute
	backoffMax       = 15 * time.Minute
	budgetWakeMax    = 30 * time.Second
)

// cmdServe keeps one source alive and honors the database control plane. It is
// the production crawler entrypoint; the one-shot commands remain available
// for break-glass operations.
func cmdServe(ctx context.Context, args []string, deps cliDeps) error {
	fs := newFlagSet("serve", deps)
	source := fs.String("source", "", "source registry name")
	poll := fs.Duration("poll", 0, "control poll interval (default CRAWLER_SERVE_POLL_INTERVAL)")
	workerID := fs.String("worker-id", "", "stable worker identity (default hostname-pid)")
	once := fs.Bool("once", false, "run one iteration and exit (page sources)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *source == "" {
		return usagef("serve requires --source")
	}
	if *poll < 0 {
		return usagef("serve: --poll must not be negative")
	}

	cfg, err := loadConfig(deps)
	if err != nil {
		return err
	}
	if *poll == 0 {
		*poll = cfg.CrawlerServePollInterval
	}
	if *poll <= 0 {
		*poll = defaultServePoll
	}
	if *workerID == "" {
		*workerID = defaultWorkerID()
	}

	rt, closeRuntime, err := openRuntime(ctx, deps, cfg, pagecrawl.Options{
		Mode: pagecrawl.ModeAuto,
		Now:  deps.Now,
	}, serveNeeds)
	if err != nil {
		return err
	}
	defer closeRuntime()

	src, err := resolveSource(rt, *source)
	if err != nil {
		return err
	}
	if rt.Control == nil {
		return fmt.Errorf("serve: control store is not configured")
	}

	logger := zerolog.New(deps.Err).With().
		Timestamp().
		Str("source", *source).
		Str("worker_id", *workerID).
		Logger()

	runner := &serveRunner{
		src:        src,
		source:     *source,
		rt:         rt,
		control:    rt.Control,
		workerID:   *workerID,
		poll:       *poll,
		env:        cfg.CrawlerEnabled,
		budget:     rt.Budgets[*source],
		log:        logger,
		now:        deps.Now,
		sleep:      sleepContext,
		once:       *once,
		hbInterval: heartbeatEvery,
		backoffMin: backoffBase,
		backoffMax: backoffMax,
	}
	return runner.serve(ctx)
}

type serveRunner struct {
	src      ingest.Source
	source   string
	rt       *cliRuntime
	control  control.Store
	workerID string
	poll     time.Duration
	env      bool
	budget   int64
	log      zerolog.Logger
	now      func() time.Time
	sleep    func(context.Context, time.Duration) error
	once     bool

	hbInterval time.Duration
	backoffMin time.Duration
	backoffMax time.Duration
	// budgetWait blocks until the daily budget window reopens. Tests replace it
	// so a paused run does not sleep until real midnight.
	budgetWait func(context.Context) error

	mu     sync.Mutex
	cancel context.CancelFunc
	mode   string
	note   string
}

func (r *serveRunner) serve(ctx context.Context) error {
	if err := r.reconcile(ctx); err != nil {
		r.log.Warn().Err(err).Msg("serve: startup reconciliation failed")
	}

	runCtx, stop := context.WithCancel(ctx)
	defer stop()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		r.supervise(runCtx)
	}()
	go func() {
		defer wg.Done()
		r.executeCommands(runCtx)
	}()

	err := r.runLoop(runCtx)
	stop()
	wg.Wait()
	if ctx.Err() != nil {
		// SIGTERM is a pause: leave operator intent untouched.
		r.setMode(control.DesiredPaused)
		_ = r.writeHeartbeat(context.WithoutCancel(ctx))
		return nil
	}
	return err
}

func (r *serveRunner) isPage() bool {
	_, continuous := r.src.(ingest.SourceReporter)
	return !continuous
}

func (r *serveRunner) deps() ingest.Deps {
	if r.rt == nil {
		return ingest.Deps{}
	}
	if d, ok := r.rt.DepsBySource[r.source]; ok {
		return d
	}
	return r.rt.Deps
}

func (r *serveRunner) nowUTC() time.Time {
	if r.now == nil {
		return time.Now().UTC()
	}
	return r.now().UTC()
}

func (r *serveRunner) sleepFor(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		d = r.poll
	}
	sleep := r.sleep
	if sleep == nil {
		sleep = sleepContext
	}
	return sleep(ctx, d)
}

// runLoop is the only goroutine that executes the source.
func (r *serveRunner) runLoop(ctx context.Context) error {
	for {
		if ctx.Err() != nil {
			return nil
		}
		if !r.env {
			r.setMode("disabled")
			if r.once {
				return nil
			}
			if err := r.sleepFor(ctx, r.poll); err != nil {
				return nil
			}
			continue
		}

		st, err := r.control.Get(ctx, r.source)
		if errors.Is(err, control.ErrNoControlRow) {
			r.setMode(control.DesiredStopped, "no crawl_control row; treating as stopped")
			if r.once {
				return nil
			}
			if err := r.sleepFor(ctx, r.poll); err != nil {
				return nil
			}
			continue
		}
		if err != nil {
			r.setMode("error", err.Error())
			if err := r.sleepFor(ctx, r.poll); err != nil {
				return nil
			}
			continue
		}
		if st.DesiredState != control.DesiredRunning {
			if st.DesiredState == control.DesiredStopped {
				// Stop means abandon the run, including a run left paused by an
				// earlier Pause. Reconcile on every idle tick so an offline
				// operator's Stop eventually lands.
				r.cancelIncompleteRun(ctx)
			}
			r.setMode(st.DesiredState)
			if r.once {
				return nil
			}
			if err := r.sleepFor(ctx, r.poll); err != nil {
				return nil
			}
			continue
		}

		// Consume a pending Start before choosing a run mode, so Start-new can
		// cancel the incomplete run before auto mode would resume it.
		r.consumeStateCommands(ctx)

		runCtx, cancel := context.WithCancel(ctx)
		r.setCancel(cancel)
		r.setMode(control.DesiredRunning)
		runErr := r.src.Run(runCtx, r.deps())
		r.setCancel(nil)
		cancel()

		if ctx.Err() != nil {
			r.setMode(control.DesiredPaused)
			return nil
		}
		if !r.isPage() {
			if runErr != nil {
				r.setMode("error", runErr.Error())
			} else {
				r.setMode(control.DesiredRunning)
			}
			if r.once {
				return nil
			}
			if err := r.sleepFor(ctx, r.poll); err != nil {
				return nil
			}
			continue
		}

		wait, mode, note := r.classifyRun(ctx, st.Version, runErr)
		r.setMode(mode, note)
		if r.once {
			return nil
		}
		if wait != nil {
			if err := wait(ctx); err != nil {
				if errors.Is(err, errControlChanged) {
					continue
				}
				return nil
			}
		} else if err := r.sleepFor(ctx, r.poll); err != nil {
			return nil
		}
	}
}

// classifyRun turns the page run's final row into the next action. It never
// treats a paused run as completed, and a budget pause waits for the next UTC
// day instead of re-entering the run immediately.
func (r *serveRunner) classifyRun(ctx context.Context, version int64, runErr error) (wait func(context.Context) error, mode, note string) {
	// A failed start (lock contention, DB error before a run exists) must not
	// inspect a previous completed run and conclude this attempt completed.
	if runErr != nil {
		return r.backoff, "error", runErr.Error()
	}

	latest, err := r.latestRun(ctx)
	if err != nil {
		r.log.Warn().Err(err).Msg("serve: read final run")
	}
	if latest == nil {
		return nil, control.DesiredRunning, ""
	}

	final := latest.Status
	if r.rt != nil && r.rt.RunStatus != nil {
		if status, serr := r.rt.RunStatus(ctx, latest.ID); serr == nil {
			final = status.Run.Status
		}
	}

	switch final {
	case "completed":
		if r.control != nil {
			ok, cerr := r.control.CompleteRunGuarded(ctx, r.source, version,
				fmt.Sprintf("run %s completed", latest.ID), "worker:"+r.workerID)
			if cerr != nil {
				r.log.Warn().Err(cerr).Msg("serve: guarded completion")
			} else if !ok {
				r.log.Info().Msg("serve: operator changed intent during completion; leaving it")
			}
		}
		return nil, control.DesiredStopped, fmt.Sprintf("run %s completed", latest.ID)
	case "paused":
		if st, gerr := r.control.Get(ctx, r.source); gerr == nil && st.DesiredState == control.DesiredStopped {
			if r.rt != nil && r.rt.CancelRun != nil {
				if cerr := r.rt.CancelRun(ctx, latest.ID); cerr != nil {
					r.log.Warn().Err(cerr).Msg("serve: cancel paused run")
				}
			}
			return nil, control.DesiredStopped, fmt.Sprintf("run %s cancelled", latest.ID)
		}
		if r.budgetExhausted(ctx) {
			return r.waitForBudget, control.DesiredPaused, "daily request budget exhausted"
		}
		return r.backoff, control.DesiredPaused, ""
	case "cancelled":
		return nil, control.DesiredStopped, fmt.Sprintf("run %s cancelled", latest.ID)
	}

	return nil, control.DesiredRunning, ""
}

func (r *serveRunner) budgetExhausted(ctx context.Context) bool {
	if r.budget <= 0 || r.rt == nil || r.rt.Usage == nil {
		return false
	}
	used, err := r.rt.Usage(ctx, r.source, r.nowUTC())
	if err != nil {
		r.log.Warn().Err(err).Msg("serve: read usage")
		return false
	}
	return used >= r.budget
}

func (r *serveRunner) backoff(ctx context.Context) error {
	delay := r.backoffMin
	if delay <= 0 {
		delay = backoffBase
	}
	if max := r.backoffMax; max > 0 && delay > max {
		delay = max
	}
	return r.sleepFor(ctx, delay)
}

func (r *serveRunner) waitForBudget(ctx context.Context) error {
	if r.budgetWait != nil {
		return r.budgetWait(ctx)
	}
	now := r.nowUTC()
	next := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).Add(24 * time.Hour)
	for {
		remaining := time.Until(next)
		if remaining <= 0 {
			return nil
		}
		chunk := remaining
		if chunk > budgetWakeMax {
			chunk = budgetWakeMax
		}
		if err := r.sleepFor(ctx, chunk); err != nil {
			return err
		}
		st, err := r.control.Get(ctx, r.source)
		if err == nil && st.DesiredState != control.DesiredRunning {
			return errControlChanged
		}
	}
}

func (r *serveRunner) reconcile(ctx context.Context) error {
	if !r.isPage() || r.rt == nil || r.rt.IncompleteRun == nil {
		return nil
	}
	st, err := r.control.Get(ctx, r.source)
	if errors.Is(err, control.ErrNoControlRow) {
		return nil
	}
	if err != nil {
		return err
	}
	run, err := r.rt.IncompleteRun(ctx, r.source)
	if err != nil || run == nil {
		return err
	}
	switch st.DesiredState {
	case control.DesiredPaused:
		if run.Status == "running" && r.rt.MarkRun != nil {
			return r.rt.MarkRun(ctx, run.ID, "paused")
		}
	case control.DesiredStopped:
		// Stop abandons both running and paused incomplete runs.
		return r.cancelRunRow(ctx, run.ID)
	}
	return nil
}

// cancelIncompleteRun applies stopped intent to any incomplete run. It is
// idempotent and safe to call on every idle tick.
func (r *serveRunner) cancelIncompleteRun(ctx context.Context) {
	if !r.isPage() || r.rt == nil || r.rt.IncompleteRun == nil || r.rt.CancelRun == nil {
		return
	}
	run, err := r.rt.IncompleteRun(ctx, r.source)
	if err != nil || run == nil {
		return
	}
	if run.Status != "running" && run.Status != "paused" {
		return
	}
	if err := r.cancelRunRow(ctx, run.ID); err != nil {
		r.log.Warn().Err(err).Msg("serve: cancel incomplete run")
	}
}

func (r *serveRunner) cancelRunRow(ctx context.Context, runID uuid.UUID) error {
	if r.rt == nil || r.rt.CancelRun == nil {
		return nil
	}
	return r.rt.CancelRun(ctx, runID)
}

// supervise keeps the worker heartbeat fresh and reacts to operator intent
// while the run loop is blocked inside a long crawl.
func (r *serveRunner) supervise(ctx context.Context) {
	ticker := time.NewTicker(r.poll)
	defer ticker.Stop()

	lastBeat := time.Time{}
	lastMode := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		st, err := r.control.Get(ctx, r.source)
		if err == nil && st.DesiredState != control.DesiredRunning {
			r.cancelRun()
		}
		r.consumeStateCommands(ctx)

		mode := r.modeValue()
		interval := r.hbInterval
		if interval <= 0 {
			interval = heartbeatEvery
		}
		if mode != lastMode || lastBeat.IsZero() || r.nowUTC().Sub(lastBeat) >= interval {
			_ = r.writeHeartbeat(ctx)
			lastBeat = r.nowUTC()
			lastMode = mode
		}
	}
}

func (r *serveRunner) consumeStateCommands(ctx context.Context) {
	cmds, err := r.control.PendingCommands(ctx, r.source,
		[]string{control.CommandStart, control.CommandPause, control.CommandStop}, 10)
	if err != nil {
		r.log.Warn().Err(err).Msg("serve: pending state commands")
		return
	}
	for _, c := range cmds {
		claimed, ok, err := r.control.ClaimCommand(ctx, c.ID, r.workerID)
		if err != nil || !ok {
			continue
		}
		result := "applied"
		if claimed.Command == control.CommandStart {
			var args serveCommandArgs
			if len(claimed.Args) > 0 {
				_ = json.Unmarshal(claimed.Args, &args)
			}
			if r.hasActiveRun() {
				result = "already_running"
			} else if args.Mode == "new" {
				// Start-new is "cancel the incomplete run, then auto starts
				// fresh". Cancelling here makes the next auto run create one.
				r.cancelIncompleteRun(ctx)
			}
		}
		if err := r.control.FinishCommand(ctx, claimed.ID, result, ""); err != nil {
			r.log.Warn().Err(err).Msg("serve: finish state command")
		}
	}
}

func (r *serveRunner) executeCommands(ctx context.Context) {
	ticker := time.NewTicker(r.poll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if !r.env {
			// The environment kill switch claims no work, including reindex.
			continue
		}
		for {
			cmds, err := r.control.PendingCommands(ctx, r.source,
				[]string{control.CommandRetry, control.CommandReindex}, 1)
			if err != nil || len(cmds) == 0 {
				break
			}
			claimed, ok, err := r.control.ClaimCommand(ctx, cmds[0].ID, r.workerID)
			if err != nil || !ok {
				continue
			}
			result, errText := r.runServiceCommand(ctx, *claimed)
			if err := r.control.FinishCommand(ctx, claimed.ID, result, errText); err != nil {
				r.log.Warn().Err(err).Msg("serve: finish service command")
			}
		}

		// Surveys need the etrade advisory lock, and category backfills need a
		// stable category set, so both only run while no crawl is active. A
		// running crawler leaves the command queued.
		r.runIdleCommand(ctx, control.CommandSurvey, r.rt != nil && r.rt.Survey != nil)
		r.runIdleCommand(ctx, control.CommandBackfillCategories, r.rt != nil && r.rt.BackfillCategories != nil)
	}
}

// runIdleCommand consumes one queued command only when no crawl is active.
func (r *serveRunner) runIdleCommand(ctx context.Context, command string, supported bool) {
	if !supported || r.rt == nil || r.hasActiveRun() {
		return
	}
	cmds, err := r.control.PendingCommands(ctx, r.source, []string{command}, 1)
	if err != nil || len(cmds) == 0 {
		return
	}
	claimed, ok, err := r.control.ClaimCommand(ctx, cmds[0].ID, r.workerID)
	if err != nil || !ok {
		return
	}
	result, errText := r.runServiceCommand(ctx, *claimed)
	if err := r.control.FinishCommand(ctx, claimed.ID, result, errText); err != nil {
		r.log.Warn().Err(err).Msg("serve: finish " + command + " command")
	}
}

type serveCommandArgs struct {
	RunID string `json:"run_id"`
	Limit int    `json:"limit"`
	Mode  string `json:"mode"`
}

func (r *serveRunner) runServiceCommand(ctx context.Context, cmd control.Command) (string, string) {
	var args serveCommandArgs
	if len(cmd.Args) > 0 {
		if err := json.Unmarshal(cmd.Args, &args); err != nil {
			return "error", "invalid command args: " + err.Error()
		}
	}

	switch cmd.Command {
	case control.CommandRetry:
		if retrier, ok := r.src.(ingest.SourceRetrier); ok {
			if _, err := retrier.SourceRetry(ctx); err != nil {
				return "error", err.Error()
			}
			return "ok", ""
		}
		retrier, ok := r.src.(ingest.Retryer)
		if !ok {
			return "unsupported", "source does not support retry"
		}
		runID, err := r.retryRunID(ctx, args.RunID)
		if err != nil {
			return "error", err.Error()
		}
		if _, err := retrier.Retry(ctx, runID); err != nil {
			return "error", err.Error()
		}
		return "ok", ""
	case control.CommandReindex:
		if r.rt == nil || r.rt.Reindex == nil {
			return "unsupported", "reindex is not configured"
		}
		if _, err := r.rt.Reindex(ctx, r.source, args.Limit); err != nil {
			return "error", err.Error()
		}
		return "ok", ""
	case control.CommandSurvey:
		if r.rt == nil || r.rt.Survey == nil {
			return "unsupported", "survey is not configured for this source"
		}
		out, err := r.rt.Survey(ctx, cmd.Args)
		if err != nil {
			return "error", err.Error()
		}
		return out, ""
	case control.CommandBackfillCategories:
		if r.rt == nil || r.rt.BackfillCategories == nil {
			return "unsupported", "backfill_categories is not configured for this source"
		}
		out, err := r.rt.BackfillCategories(ctx, cmd.Args)
		if err != nil {
			return "error", err.Error()
		}
		return out, ""
	default:
		return "error", "unexpected command " + cmd.Command
	}
}

func (r *serveRunner) retryRunID(ctx context.Context, raw string) (uuid.UUID, error) {
	if raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return uuid.Nil, fmt.Errorf("invalid run_id %q", raw)
		}
		return id, nil
	}
	run, err := r.latestRun(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	if run == nil {
		return uuid.Nil, fmt.Errorf("no run to retry")
	}
	return run.ID, nil
}

func (r *serveRunner) latestRun(ctx context.Context) (*ingest.Run, error) {
	if r.rt == nil || r.rt.LatestRun == nil {
		return nil, nil
	}
	return r.rt.LatestRun(ctx, r.source)
}

func (r *serveRunner) writeHeartbeat(ctx context.Context) error {
	if r.control == nil {
		return nil
	}
	var runID *uuid.UUID
	if r.isPage() && r.rt != nil && r.rt.IncompleteRun != nil {
		if run, err := r.rt.IncompleteRun(ctx, r.source); err == nil && run != nil {
			runID = &run.ID
		}
	}
	mode, note := r.modeState()
	return r.control.Heartbeat(ctx, control.WorkerState{
		Source:       r.source,
		WorkerID:     r.workerID,
		Mode:         mode,
		EnvEnabled:   r.env,
		DailyBudget:  r.budget,
		CurrentRunID: runID,
		CurrentItem:  "",
		Note:         note,
	})
}

func (r *serveRunner) modeState() (string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	mode := r.mode
	note := r.note
	if !r.env {
		return "disabled", note
	}
	if mode == "" {
		mode = control.DesiredStopped
	}
	if r.cancel != nil && mode != "disabled" {
		mode = control.DesiredRunning
	}
	return mode, note
}

func (r *serveRunner) modeValue() string {
	mode, _ := r.modeState()
	return mode
}

func (r *serveRunner) setMode(mode string, notes ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.mode = mode
	if len(notes) > 0 {
		r.note = notes[0]
	} else {
		r.note = ""
	}
}

func (r *serveRunner) setCancel(cancel context.CancelFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cancel = cancel
}

func (r *serveRunner) hasActiveRun() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cancel != nil
}

func (r *serveRunner) cancelRun() {
	r.mu.Lock()
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func defaultWorkerID() string {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		host = "crawler"
	}
	return fmt.Sprintf("%s-%d", host, os.Getpid())
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
