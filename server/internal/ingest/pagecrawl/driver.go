// Package pagecrawl is the reusable, resumable queue driver for page-based
// directory sources. A PageSource only seeds, fetches nothing, parses bytes,
// and returns next work items; this driver owns HTTP through the shared fetch
// client and persistence through the shared store and publisher.
package pagecrawl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog"

	"hubel/server/internal/ingest"
	ingeststore "hubel/server/internal/ingest/store"
)

const (
	modeNew    = "new"
	modeResume = "resume"
	// ModeAuto resumes the source's incomplete run when one exists and creates
	// a fresh run otherwise. It is the serve-mode default.
	ModeAuto = "auto"

	defaultMaxAttempts = 3
	defaultLease       = 15 * time.Minute

	idlePoll       = time.Second
	heartbeatEvery = 30 * time.Second
	heartbeatItems = 100

	rateLimitBackoff = time.Hour
	// A queued retry can be hours away; wake at least this often so the run
	// stays alive and can react to cancellation.
	retryWakeCap = 5 * time.Minute
)

var retryDelays = []time.Duration{time.Minute, 10 * time.Minute, time.Hour}

// Options controls one crawl invocation.
type Options struct {
	Mode        string // "new" or "resume"
	RunID       uuid.UUID
	DryRun      bool
	MaxDetails  int
	MaxRequests int
	Now         func() time.Time
	// Out receives dry-run record JSON. Nil writes to os.Stdout.
	Out io.Writer
	// Sleep waits for d or the context, whichever comes first. Tests inject it
	// to avoid real backoff delays; nil uses a context-aware timer.
	Sleep func(context.Context, time.Duration) error
}

// Store is the run/work half of the shared ingestion store. The registry,
// source lock, and usage counters come from ingest.Store in Deps.
type Store interface {
	CreateRun(ctx context.Context, source string, cfg map[string]any) (ingest.Run, error)
	IncompleteRun(ctx context.Context, source string) (*ingest.Run, error)
	GetRun(ctx context.Context, runID uuid.UUID) (ingest.Run, error)
	ResumeRun(ctx context.Context, source string, runID uuid.UUID) (ingest.Run, error)
	CancelRun(ctx context.Context, runID uuid.UUID) error
	SeedWork(ctx context.Context, runID uuid.UUID, items []ingest.WorkItem) error
	ReclaimStale(ctx context.Context, runID uuid.UUID, lease time.Duration) (int64, error)
	ClaimWork(ctx context.Context, runID uuid.UUID) (*ingest.Work, error)
	Begin(ctx context.Context) (pgx.Tx, error)
	CompleteWork(ctx context.Context, tx pgx.Tx, runID uuid.UUID, workID int64, out ingest.WorkOutcome) error
	HasRunning(ctx context.Context, runID uuid.UUID) (bool, error)
	HasPending(ctx context.Context, runID uuid.UUID) (bool, error)
	NextQueuedAt(ctx context.Context, runID uuid.UUID) (*time.Time, error)
	MarkRun(ctx context.Context, runID uuid.UUID, status string) error
	Heartbeat(ctx context.Context, runID uuid.UUID) error
	Counters(ctx context.Context, runID uuid.UUID) (ingest.RunCounters, error)
}

// New returns a page crawl Source for ps. The CLI wires the concrete store and
// dependencies; this package never fetches a browser, parses HTML itself, or
// knows a source's URL shape.
func New(ps ingest.PageSource, st Store, opts Options) ingest.Source {
	return newDriver(ps, st, opts, opts.Out)
}

type driver struct {
	ps    ingest.PageSource
	st    Store
	opts  Options
	out   io.Writer
	sleep func(context.Context, time.Duration) error
}

var _ ingest.Source = (*driver)(nil)
var _ ingest.Reporter = (*driver)(nil)
var _ ingest.Retryer = (*driver)(nil)

func newDriver(ps ingest.PageSource, st Store, opts Options, out io.Writer) *driver {
	if out == nil {
		out = os.Stdout
	}
	sleep := opts.Sleep
	if sleep == nil {
		sleep = sleepContext
	}
	return &driver{
		ps:    ps,
		st:    st,
		opts:  opts,
		out:   out,
		sleep: sleep,
	}
}

// Name is the source registry name.
func (d *driver) Name() string {
	if d.ps == nil {
		return ""
	}
	return d.ps.Name()
}

// Status delegates the run-status report to the concrete store after checking
// that the run belongs to this source. A store that cannot report status is an
// error, never a panic.
func (d *driver) Status(ctx context.Context, runID uuid.UUID) (any, error) {
	if err := d.verifyRunSource(ctx, runID); err != nil {
		return nil, err
	}
	st, ok := d.st.(interface {
		RunStatus(ctx context.Context, runID uuid.UUID) (ingeststore.RunStatus, error)
	})
	if !ok || st == nil {
		return nil, errors.New("pagecrawl: store does not support run status")
	}
	return st.RunStatus(ctx, runID)
}

// Retry delegates the failed-item reset to the concrete store after checking
// that the run belongs to this source. A store that cannot reset work is an
// error, never a panic.
func (d *driver) Retry(ctx context.Context, runID uuid.UUID) (int64, error) {
	if err := d.verifyRunSource(ctx, runID); err != nil {
		return 0, err
	}
	run, err := d.st.GetRun(ctx, runID)
	if err != nil {
		return 0, err
	}
	if run.Status != "running" && run.Status != "paused" {
		return 0, fmt.Errorf(
			"pagecrawl: run %s is %q; a completed run cannot be reopened, start a new run: %w",
			run.ID, run.Status, ingest.ErrRunNotRetryable,
		)
	}
	st, ok := d.st.(interface {
		ResetFailed(ctx context.Context, source string, runID uuid.UUID) (int64, error)
	})
	if !ok || st == nil {
		return 0, errors.New("pagecrawl: store does not support retry")
	}
	return st.ResetFailed(ctx, d.ps.Name(), runID)
}

// verifyRunSource refuses a run owned by a different source, matching the
// resume check in prepareRun. Operational commands must not read or requeue
// another source's work.
func (d *driver) verifyRunSource(ctx context.Context, runID uuid.UUID) error {
	if d.ps == nil {
		return errors.New("pagecrawl: nil page source")
	}
	if d.st == nil {
		return errors.New("pagecrawl: nil run store")
	}
	run, err := d.st.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	if run.Source != d.ps.Name() {
		return fmt.Errorf(
			"pagecrawl: run %s belongs to source %q, not %q: %w",
			run.ID, run.Source, d.ps.Name(), ingest.ErrRunSourceMismatch,
		)
	}
	return nil
}

// Run executes (or resumes) one crawl. A cancelled context is a clean pause:
// the run is marked paused, the lock is released, and nil is returned.
func (d *driver) Run(ctx context.Context, deps ingest.Deps) error {
	if d.ps == nil {
		return errors.New("pagecrawl: nil page source")
	}
	if d.opts.DryRun {
		return d.runDry(ctx, deps)
	}
	if d.st == nil {
		return errors.New("pagecrawl: nil run store")
	}
	if deps.Store == nil {
		return errors.New("pagecrawl: nil ingestion store")
	}
	if deps.Fetch == nil {
		return errors.New("pagecrawl: nil fetcher")
	}
	if deps.Publish == nil {
		return errors.New("pagecrawl: nil publisher")
	}

	source := d.ps.Name()
	if _, err := deps.Store.ResolveSource(ctx, source); err != nil {
		return fmt.Errorf("pagecrawl: %w", err)
	}

	release, ok, err := deps.Store.TryLock(ctx, source)
	if err != nil {
		return fmt.Errorf("pagecrawl: lock source %q: %w", source, err)
	}
	if !ok {
		return fmt.Errorf("pagecrawl: source %q is already locked by another crawler", source)
	}
	defer release()

	run, err := d.prepareRun(ctx, deps, source)
	if err != nil {
		return err
	}

	log := deps.Log.With().Str("source", source).Str("run_id", run.ID.String()).Logger()

	if !deps.Config.Enabled {
		if err := d.markRun(ctx, run.ID, "paused"); err != nil {
			return err
		}
		log.Info().Msg("crawler disabled; run left paused")
		return nil
	}

	if _, err := d.st.ReclaimStale(ctx, run.ID, d.leaseTimeout(deps.Config)); err != nil {
		return err
	}
	if err := d.st.SeedWork(ctx, run.ID, d.ps.Seeds()); err != nil {
		return err
	}

	c := &crawler{
		driver:        d,
		deps:          deps,
		source:        source,
		run:           run,
		log:           log,
		lastHeartbeat: d.now(),
	}

	log.Info().
		Int("max_details", d.opts.MaxDetails).
		Int("max_requests", d.opts.MaxRequests).
		Msg("crawl started")

	return c.loop(ctx)
}

func (d *driver) prepareRun(ctx context.Context, deps ingest.Deps, source string) (ingest.Run, error) {
	switch d.opts.Mode {
	case ModeAuto:
		incomplete, err := d.st.IncompleteRun(ctx, source)
		if err != nil {
			return ingest.Run{}, err
		}
		if incomplete != nil {
			return d.st.ResumeRun(ctx, source, incomplete.ID)
		}
		return d.st.CreateRun(ctx, source, runConfig(deps.Config))
	case "", modeNew:
		incomplete, err := d.st.IncompleteRun(ctx, source)
		if err != nil {
			return ingest.Run{}, err
		}
		if incomplete != nil {
			if d.opts.Mode != modeNew {
				return ingest.Run{}, fmt.Errorf(
					"pagecrawl: source %q already has incomplete run %s; resume it with --resume or start a fresh run with --new",
					source, incomplete.ID,
				)
			}
			// Design §9.11: --new explicitly abandons the incomplete run so a
			// fresh pass can start. Default mode still refuses above.
			if err := d.st.CancelRun(ctx, incomplete.ID); err != nil {
				return ingest.Run{}, fmt.Errorf("pagecrawl: cancel incomplete run %s: %w", incomplete.ID, err)
			}
		}
		return d.st.CreateRun(ctx, source, runConfig(deps.Config))
	case modeResume:
		if d.opts.RunID == uuid.Nil {
			return ingest.Run{}, errors.New("pagecrawl: resume mode requires a run id")
		}
		// Verify ownership before the UPDATE. A foreign run must not have its
		// status or finished_at touched, even transiently.
		run, err := d.st.GetRun(ctx, d.opts.RunID)
		if err != nil {
			return ingest.Run{}, err
		}
		if run.Source != source {
			return ingest.Run{}, fmt.Errorf(
				"pagecrawl: run %s belongs to source %q, not %q",
				run.ID, run.Source, source,
			)
		}
		return d.st.ResumeRun(ctx, source, d.opts.RunID)
	default:
		return ingest.Run{}, fmt.Errorf("pagecrawl: unknown mode %q", d.opts.Mode)
	}
}

func runConfig(cfg ingest.Config) map[string]any {
	return map[string]any{
		"min_interval":         cfg.MinInterval.String(),
		"max_concurrency":      cfg.MaxConcurrency,
		"max_depth":            cfg.MaxDepth,
		"daily_request_budget": cfg.DailyRequestBudget,
		"user_agent":           userAgent(cfg),
	}
}

func userAgent(cfg ingest.Config) string {
	const base = "HubelBot/1.0"
	if contact := strings.TrimSpace(cfg.ContactURL); contact != "" {
		return base + " (+" + contact + ")"
	}
	return base
}

func (d *driver) now() time.Time {
	if d.opts.Now == nil {
		return time.Now().UTC()
	}
	return d.opts.Now().UTC()
}

// maxAttempts bounds the number of work-item attempts. The fetch client also
// retries transient HTTP failures within one work attempt, so the worst case
// for one item is bounded but multiplicative: maxAttempts × the client's own
// HTTP attempt budget. Permanent fetch errors bypass this count entirely and
// terminate after the first work attempt.
func (d *driver) maxAttempts(cfg ingest.Config) int {
	if cfg.MaxAttempts > 0 {
		return cfg.MaxAttempts
	}
	return defaultMaxAttempts
}

func (d *driver) leaseTimeout(cfg ingest.Config) time.Duration {
	if cfg.LeaseTimeout > 0 {
		return cfg.LeaseTimeout
	}
	return defaultLease
}

// markRun marks a run even when the caller's context is already cancelled.
func (d *driver) markRun(ctx context.Context, runID uuid.UUID, status string) error {
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
	}
	return d.st.MarkRun(ctx, runID, status)
}

type crawler struct {
	driver         *driver
	deps           ingest.Deps
	source         string
	run            ingest.Run
	log            zerolog.Logger
	details        int
	requests       int
	lastHeartbeat  time.Time
	sinceHeartbeat int
}

func (c *crawler) loop(ctx context.Context) error {
	for {
		stop, err := c.step(ctx)
		if err != nil {
			return err
		}
		if stop {
			return nil
		}
	}
}

func (c *crawler) step(ctx context.Context) (bool, error) {
	if ctx.Err() != nil {
		return true, c.pause(ctx)
	}
	if c.limitReached() {
		c.log.Info().
			Int("requests", c.requests).
			Int("details", c.details).
			Msg("crawl limit reached; pausing")
		return true, c.pause(ctx)
	}

	now := c.driver.now()
	usage, err := c.deps.Store.Usage(ctx, c.source, now)
	if err != nil {
		return true, c.storeError(ctx, err)
	}
	if usage >= c.deps.Config.DailyRequestBudget {
		c.log.Info().
			Int64("usage", usage).
			Int64("budget", c.deps.Config.DailyRequestBudget).
			Msg("daily request budget exhausted; pausing")
		return true, c.pause(ctx)
	}

	work, err := c.driver.st.ClaimWork(ctx, c.run.ID)
	if err != nil {
		return true, c.storeError(ctx, err)
	}
	if work == nil {
		running, err := c.driver.st.HasRunning(ctx, c.run.ID)
		if err != nil {
			return true, c.storeError(ctx, err)
		}
		if running {
			// A cancelled or crashed process can leave a running row whose
			// lease has not expired yet. Reclaim on every idle tick instead of
			// sleeping forever while holding the source lock.
			reclaimed, err := c.driver.st.ReclaimStale(
				ctx, c.run.ID, c.driver.leaseTimeout(c.deps.Config),
			)
			if err != nil {
				return true, c.storeError(ctx, err)
			}
			if reclaimed > 0 {
				c.log.Info().Int64("reclaimed", reclaimed).Msg("reclaimed stale work while waiting")
				return false, nil
			}
			c.heartbeat(ctx)
			if err := c.driver.sleep(ctx, idlePoll); err != nil {
				if ctx.Err() != nil {
					return true, c.pause(ctx)
				}
				return true, err
			}
			return false, nil
		}

		// Completion depends on the whole queue, not just work this process
		// scheduled: a future retry from an earlier invocation still counts.
		pending, err := c.driver.st.HasPending(ctx, c.run.ID)
		if err != nil {
			return true, c.storeError(ctx, err)
		}
		if pending {
			nextAt, err := c.driver.st.NextQueuedAt(ctx, c.run.ID)
			if err != nil {
				return true, c.storeError(ctx, err)
			}
			delay := idlePoll
			if nextAt != nil {
				delay = nextAt.Sub(c.driver.now())
				if delay <= 0 {
					delay = idlePoll
				} else if delay > retryWakeCap {
					delay = retryWakeCap
				}
				c.log.Info().
					Time("next_attempt_at", *nextAt).
					Dur("wait", delay).
					Msg("waiting for queued retry")
			} else {
				c.log.Info().Msg("queued work is not claimable yet; polling")
			}
			c.heartbeat(ctx)
			if err := c.driver.sleep(ctx, delay); err != nil {
				if ctx.Err() != nil {
					return true, c.pause(ctx)
				}
				return true, err
			}
			c.heartbeat(ctx)
			return false, nil
		}

		if err := c.driver.st.MarkRun(ctx, c.run.ID, "completed"); err != nil {
			return true, err
		}
		c.log.Info().Msg("crawl completed")
		return true, nil
	}

	return c.process(ctx, work)
}

func (c *crawler) process(ctx context.Context, work *ingest.Work) (bool, error) {
	now := c.driver.now()
	response, fetchErr := fetchItem(ctx, c.driver.ps, c.deps.Fetch, workItemOf(work))
	attempts := fetchAttempts(response, fetchErr)
	c.requests += attempts

	if ctx.Err() != nil {
		return true, c.pause(ctx)
	}
	if fetchErr != nil {
		return c.fetchFailed(ctx, work, response, fetchErr, attempts, now)
	}

	if !acceptsContent(c.driver.ps, work.Kind, response.ContentType) {
		outcome := ingest.WorkOutcome{
			Status:     "failed",
			HTTPStatus: response.StatusCode,
			ErrText:    fmt.Sprintf("unexpected content type %q", response.ContentType),
			Requests:   attempts,
		}
		if _, err := c.finish(ctx, work, outcome, nil, now); err != nil {
			return true, c.storeError(ctx, err)
		}
		c.heartbeat(ctx)
		return false, nil
	}

	result, parseErr := c.driver.ps.Parse(workItemOf(work), response.Body)
	if parseErr != nil {
		outcome := ingest.WorkOutcome{
			Status:     "failed",
			HTTPStatus: response.StatusCode,
			ErrText:    parseErr.Error(),
			Requests:   attempts,
		}
		// A malformed page is retried once: a transient challenge page or a
		// truncated response can look like a parse failure.
		if work.Attempts <= 1 {
			outcome.Status = "queued"
			outcome.NextAttemptAt = now.Add(retryDelays[0])
		}
		if _, err := c.finish(ctx, work, outcome, nil, now); err != nil {
			return true, c.storeError(ctx, err)
		}
		c.heartbeat(ctx)
		return false, nil
	}

	if work.Kind == "detail" {
		c.details++
	}

	outcome := ingest.WorkOutcome{
		Status:     "done",
		HTTPStatus: response.StatusCode,
		Next:       c.filterNext(result.Next),
		Requests:   attempts,
	}

	var published *ingest.PublishResult
	if result.Record == nil {
		if _, err := c.finish(ctx, work, outcome, nil, now); err != nil {
			return true, c.storeError(ctx, err)
		}
	} else {
		var err error
		published, err = c.finish(ctx, work, outcome, result.Record, now)
		if err != nil {
			var publishErr *publishFailure
			if errors.As(err, &publishErr) {
				c.log.Warn().
					Err(err).
					Str("url", work.URL).
					Msg("publish failed; marking work item failed")
				failed := ingest.WorkOutcome{
					Status:     "failed",
					HTTPStatus: response.StatusCode,
					ErrText:    err.Error(),
					Requests:   attempts,
				}
				if _, finishErr := c.finish(ctx, work, failed, nil, now); finishErr != nil {
					return true, c.storeError(ctx, finishErr)
				}
				c.heartbeat(ctx)
				return false, nil
			}
			return true, c.storeError(ctx, err)
		}
	}

	c.index(ctx, published)
	c.heartbeat(ctx)
	return false, nil
}

func (c *crawler) fetchFailed(
	ctx context.Context,
	work *ingest.Work,
	response ingest.Response,
	fetchErr error,
	attempts int,
	now time.Time,
) (bool, error) {
	status := responseStatus(response, fetchErr)

	switch {
	case errors.Is(fetchErr, ingest.ErrRobotsDisallowed):
		outcome := ingest.WorkOutcome{
			Status:   "skipped",
			ErrText:  fetchErr.Error(),
			Requests: attempts,
		}
		if work.Depth == 0 {
			outcome.Status = "failed"
			if _, err := c.finish(ctx, work, outcome, nil, now); err != nil {
				return true, c.storeError(ctx, err)
			}
			if err := c.driver.markRun(ctx, c.run.ID, "failed"); err != nil {
				return true, err
			}
			return true, fmt.Errorf(
				"pagecrawl: robots.txt disallows seed %s for source %q: %w",
				work.URL, c.source, fetchErr,
			)
		}
		if _, err := c.finish(ctx, work, outcome, nil, now); err != nil {
			return true, c.storeError(ctx, err)
		}
		c.heartbeat(ctx)
		return false, nil

	case errors.Is(fetchErr, ingest.ErrNotFound):
		outcome := ingest.WorkOutcome{
			Status:     "skipped",
			HTTPStatus: status,
			Requests:   attempts,
		}
		if _, err := c.finish(ctx, work, outcome, nil, now); err != nil {
			return true, c.storeError(ctx, err)
		}
		c.heartbeat(ctx)
		return false, nil

	case errors.Is(fetchErr, ingest.ErrRateLimited):
		outcome := ingest.WorkOutcome{
			Status:        "queued",
			HTTPStatus:    status,
			ErrText:       fetchErr.Error(),
			NextAttemptAt: now.Add(rateLimitBackoff),
			Requests:      attempts,
		}
		if _, err := c.finish(ctx, work, outcome, nil, now); err != nil {
			return true, c.storeError(ctx, err)
		}
		if err := c.driver.markRun(ctx, c.run.ID, "paused"); err != nil {
			return true, err
		}
		c.log.Warn().
			Err(fetchErr).
			Time("next_attempt_at", outcome.NextAttemptAt).
			Msg("rate limited; pausing run")
		return true, nil

	default:
		outcome := ingest.WorkOutcome{
			HTTPStatus: status,
			ErrText:    fetchErr.Error(),
			Requests:   attempts,
		}
		if errors.Is(fetchErr, ingest.ErrPermanent) {
			// A permanent fetch error cannot improve by fetching again:
			// unexpected 4xx, off-site redirect, or an oversized body. The
			// work item is terminal after this one attempt. Off-site and
			// oversized responses are skips because the URL is valid but the
			// payload is not usable.
			outcome.Status = "failed"
			if isOffsiteOrTooLarge(fetchErr) {
				outcome.Status = "skipped"
			}
		} else if work.Attempts < c.driver.maxAttempts(c.deps.Config) {
			outcome.Status = "queued"
			outcome.NextAttemptAt = now.Add(retryDelay(work.Attempts))
		} else {
			outcome.Status = "failed"
		}
		if _, err := c.finish(ctx, work, outcome, nil, now); err != nil {
			return true, c.storeError(ctx, err)
		}
		c.heartbeat(ctx)
		return false, nil
	}
}

// isOffsiteOrTooLarge distinguishes a permanent URL/payload rejection that is
// best recorded as skipped from an unexpected error status that is a failure.
func isOffsiteOrTooLarge(err error) bool {
	var httpErr *ingest.HTTPError
	if errors.As(err, &httpErr) {
		reason := strings.ToLower(httpErr.Body)
		if strings.Contains(reason, "off-site") || strings.Contains(reason, "body exceeds") {
			return true
		}
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "off-site") ||
		strings.Contains(message, "8 mib") ||
		strings.Contains(message, "body exceeds")
}

// finish publishes (when there is a record), records the work outcome, and
// adds the day's usage in one transaction. Indexing deliberately happens after
// this returns and the transaction is committed.
func (c *crawler) finish(
	ctx context.Context,
	work *ingest.Work,
	outcome ingest.WorkOutcome,
	record *ingest.Record,
	now time.Time,
) (*ingest.PublishResult, error) {
	tx, err := c.driver.st.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		// A committed transaction returns ErrTxClosed here; that is expected.
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	var published *ingest.PublishResult
	if record != nil {
		result, err := c.deps.Publish.Publish(ctx, tx, record)
		if err != nil {
			return nil, &publishFailure{err: err}
		}
		published = &result
		outcome.Published = published
		outcome.Invalid = result.Status == "invalid"
	}

	if err := c.driver.st.CompleteWork(ctx, tx, c.run.ID, work.ID, outcome); err != nil {
		return nil, err
	}

	details := map[string]int{}
	if work.Kind == "detail" {
		details["detail_pages"] = 1
	} else {
		details["index_pages"] = 1
	}
	if err := c.deps.Store.AddUsage(ctx, tx, c.source, now, outcome.Requests, details); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return published, nil
}

func (c *crawler) index(ctx context.Context, published *ingest.PublishResult) {
	if published == nil || c.deps.Indexer == nil || !c.deps.Config.SearchEnabled {
		return
	}
	switch published.Status {
	case "applied", "updated", "linked":
	default:
		return
	}
	if err := c.deps.Indexer.IndexBusiness(ctx, published.BusinessID); err != nil {
		c.log.Warn().
			Err(err).
			Str("business_id", published.BusinessID.String()).
			Msg("index business after commit failed")
	}
}

func (c *crawler) heartbeat(ctx context.Context) {
	c.sinceHeartbeat++
	now := c.driver.now()
	if c.sinceHeartbeat < heartbeatItems && now.Sub(c.lastHeartbeat) < heartbeatEvery {
		return
	}
	if err := c.driver.st.Heartbeat(ctx, c.run.ID); err != nil {
		c.log.Warn().Err(err).Msg("crawl heartbeat failed")
	}
	c.lastHeartbeat = now
	c.sinceHeartbeat = 0
}

func (c *crawler) limitReached() bool {
	if c.driver.opts.MaxRequests > 0 && c.requests >= c.driver.opts.MaxRequests {
		return true
	}
	if c.driver.opts.MaxDetails > 0 && c.details >= c.driver.opts.MaxDetails {
		return true
	}
	return false
}

func (c *crawler) filterNext(items []ingest.WorkItem) []ingest.WorkItem {
	maxDepth := c.deps.Config.MaxDepth
	filtered := make([]ingest.WorkItem, 0, len(items))
	for _, item := range items {
		if item.Depth > maxDepth {
			continue
		}
		filtered = append(filtered, item)
	}
	return filtered
}

func (c *crawler) pause(ctx context.Context) error {
	if err := c.driver.markRun(ctx, c.run.ID, "paused"); err != nil {
		return err
	}
	c.log.Info().Msg("crawl paused")
	return nil
}

// storeError turns a store failure caused by cancellation into a clean pause;
// any other failure is fatal and propagates.
func (c *crawler) storeError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return c.pause(ctx)
	}
	return err
}

// runDry walks the page graph in memory, prints one JSON record per line, and
// never opens a transaction or writes a run, work item, or usage counter.
func (d *driver) runDry(ctx context.Context, deps ingest.Deps) error {
	if deps.Fetch == nil {
		return errors.New("pagecrawl: nil fetcher")
	}

	type workKey struct {
		kind string
		key  string
	}
	seen := make(map[workKey]bool)
	queue := make([]ingest.WorkItem, 0, len(d.ps.Seeds()))
	enqueue := func(items []ingest.WorkItem) {
		for _, item := range items {
			if item.Depth > deps.Config.MaxDepth {
				continue
			}
			k := workKey{kind: item.Kind, key: item.Key}
			if seen[k] {
				continue
			}
			seen[k] = true
			queue = append(queue, item)
		}
	}
	enqueue(d.ps.Seeds())

	encoder := json.NewEncoder(d.out)
	var requests, details int

	for len(queue) > 0 {
		if ctx.Err() != nil {
			return nil
		}
		if d.opts.MaxRequests > 0 && requests >= d.opts.MaxRequests {
			break
		}
		if d.opts.MaxDetails > 0 && details >= d.opts.MaxDetails {
			break
		}

		item := queue[0]
		queue = queue[1:]

		response, err := fetchItem(ctx, d.ps, deps.Fetch, item)
		requests += fetchAttempts(response, err)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			deps.Log.Warn().Err(err).Str("url", item.URL).Msg("dry run fetch failed; skipping")
			continue
		}
		if !acceptsContent(d.ps, item.Kind, response.ContentType) {
			deps.Log.Warn().
				Str("url", item.URL).
				Str("content_type", response.ContentType).
				Msg("dry run content type is not accepted; skipping")
			continue
		}

		result, err := d.ps.Parse(item, response.Body)
		if err != nil {
			deps.Log.Warn().Err(err).Str("url", item.URL).Msg("dry run parse failed; skipping")
			continue
		}
		if item.Kind == "detail" {
			details++
		}
		enqueue(result.Next)
		if result.Record != nil {
			if err := encoder.Encode(result.Record); err != nil {
				return fmt.Errorf("pagecrawl: write dry-run record: %w", err)
			}
		}
	}
	return nil
}

type publishFailure struct {
	err error
}

func (e *publishFailure) Error() string { return e.err.Error() }

func (e *publishFailure) Unwrap() error { return e.err }

func workItemOf(work *ingest.Work) ingest.WorkItem {
	return ingest.WorkItem{
		Kind:     work.Kind,
		URL:      work.URL,
		Key:      work.Key,
		Depth:    work.Depth,
		Priority: work.Priority,
	}
}

// fetchItem executes one work item. Ordinary page sources use GET; a source
// that implements ingest.RequestSource can ask for a POST, which the shared
// fetcher must then support. Anything else is a programming error, not a
// transient network failure.
func fetchItem(ctx context.Context, ps ingest.PageSource, fetcher ingest.Fetcher, item ingest.WorkItem) (ingest.Response, error) {
	rs, ok := ps.(ingest.RequestSource)
	if !ok {
		return fetcher.Get(ctx, item.URL)
	}
	req, err := rs.Request(item)
	if err != nil {
		return ingest.Response{}, err
	}
	target := req.URL
	if target == "" {
		target = item.URL
	}
	switch strings.ToUpper(strings.TrimSpace(req.Method)) {
	case "", http.MethodGet:
		return fetcher.Get(ctx, target)
	case http.MethodPost:
		poster, ok := fetcher.(ingest.Poster)
		if !ok {
			return ingest.Response{}, fmt.Errorf(
				"pagecrawl: source %q needs POST but the fetcher does not support it: %w",
				ps.Name(), ingest.ErrPermanent)
		}
		return poster.Post(ctx, target, req.ContentType, req.Body)
	default:
		return ingest.Response{}, fmt.Errorf(
			"pagecrawl: source %q requested unsupported method %q: %w",
			ps.Name(), req.Method, ingest.ErrPermanent)
	}
}

func fetchAttempts(response ingest.Response, err error) int {
	attempts := response.Attempts
	if err != nil {
		attempts = 0
		var httpErr *ingest.HTTPError
		if errors.As(err, &httpErr) {
			attempts = httpErr.Attempts
		}
	}
	if attempts < 1 {
		attempts = 1
	}
	return attempts
}

func responseStatus(response ingest.Response, err error) int {
	if response.StatusCode != 0 {
		return response.StatusCode
	}
	var httpErr *ingest.HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.Code
	}
	return 0
}

func retryDelay(attempt int) time.Duration {
	index := attempt - 1
	if index < 0 {
		index = 0
	}
	if index >= len(retryDelays) {
		index = len(retryDelays) - 1
	}
	return retryDelays[index]
}

func isHTML(contentType string) bool {
	return strings.Contains(strings.ToLower(contentType), "text/html")
}

// acceptsContent applies the source's optional content-type capability. A
// source that does not declare one keeps the HTML-only default.
func acceptsContent(ps ingest.PageSource, kind, contentType string) bool {
	if acceptor, ok := ps.(ingest.ContentTypeAcceptor); ok {
		return acceptor.Accepts(kind, contentType)
	}
	return isHTML(contentType)
}

func sleepContext(ctx context.Context, duration time.Duration) error {
	if duration <= 0 {
		return nil
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
