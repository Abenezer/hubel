package etrade

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"hubel/server/internal/business"
	"hubel/server/internal/ingest"
)

// WorkerStore is the source-local persistence the worker needs.
type WorkerStore interface {
	TryLock(ctx context.Context) (release func(), ok bool, err error)
	Heartbeat(ctx context.Context, mode, currentTIN, note string) error
	Usage(ctx context.Context, day time.Time) (int64, error)
	ClaimJob(ctx context.Context) (*Job, error)
	FinishJob(ctx context.Context, tin, status, errText string) error
	NextRange(ctx context.Context) (*Range, error)
	CompleteRange(ctx context.Context, r *Range) error
	CommitOutcome(ctx context.Context, out Outcome, pub ingest.Publisher) (uuid.UUID, error)
	IsClaimed(ctx context.Context, tin string) (bool, error)
	LegalConditions(ctx context.Context) (map[string]business.BusinessType, error)
	EnqueueDueTINs(ctx context.Context) (int64, error)
	GetProbe(ctx context.Context, tin string) (*Probe, error)
	SkipRangeTIN(ctx context.Context, r *Range, nextTIN int64) error
	ReleaseJob(ctx context.Context, tin string) error
	ReclaimStaleJobs(ctx context.Context, olderThan time.Time) (int64, error)
}

// WorkerConfig is the run-loop policy.
type WorkerConfig struct {
	Enabled         bool
	Budget          int64
	PriorityReserve int64
	StopAfterAbsent int
	// MaxConsecutiveFailures pauses the run after this many transient portal
	// errors in a row. Zero disables the guard.
	MaxConsecutiveFailures int
	// FailureBackoff is how long the run sleeps when the guard trips.
	FailureBackoff time.Duration
	RecheckFetched time.Duration
	RecheckAbsent  time.Duration
	ClaimedRecheck time.Duration
	// EnqueueEvery controls how often the run loop turns due probes and stale
	// running jobs back into work. Zero means five minutes.
	EnqueueEvery time.Duration
	// BaseURL is the portal base recorded in provenance URLs.
	BaseURL string
}

// Worker processes priority jobs first, then budgeted ranges.
type Worker struct {
	portal    Portal
	store     WorkerStore
	publisher ingest.Publisher
	indexer   ingest.Indexer
	cfg       WorkerConfig

	now   func() time.Time
	sleep func(context.Context, time.Duration) error
	log   zerolog.Logger
}

func NewWorker(portal Portal, store WorkerStore, publisher ingest.Publisher, indexer ingest.Indexer, cfg WorkerConfig) *Worker {
	return &Worker{
		portal:    portal,
		store:     store,
		publisher: publisher,
		indexer:   indexer,
		cfg:       cfg,
		now:       func() time.Time { return time.Now().UTC() },
		sleep:     sleepContext,
		log:       zerolog.Nop(),
	}
}

// Run acquires the per-source lock and loops until the context is cancelled. A
// cancelled context is the clean pause path.
func (w *Worker) Run(ctx context.Context) error {
	release, ok, err := w.store.TryLock(ctx)
	if err != nil {
		return fmt.Errorf("etrade worker: lock: %w", err)
	}
	if !ok {
		return nil
	}
	defer release()

	legal, err := w.store.LegalConditions(ctx)
	if err != nil {
		return fmt.Errorf("etrade worker: legal conditions: %w", err)
	}

	rateLimits := 0
	consecutiveFailures := 0
	lastMaintenance := time.Time{}
	lastHeartbeat := time.Time{}
	for {
		if ctx.Err() != nil {
			return nil
		}

		if !w.cfg.Enabled {
			_ = w.store.Heartbeat(ctx, "disabled", "", "")
			if err := w.sleep(ctx, time.Minute); err != nil {
				return cleanContext(ctx, err)
			}
			continue
		}

		if lastHeartbeat.IsZero() || w.now().Sub(lastHeartbeat) >= 30*time.Second {
			_ = w.store.Heartbeat(ctx, "running", "", "")
			lastHeartbeat = w.now()
		}

		// Due probes and stale job leases are the background retry path; they
		// must be picked up without an operator running revalidate.
		every := w.cfg.EnqueueEvery
		if every <= 0 {
			every = 5 * time.Minute
		}
		if lastMaintenance.IsZero() || w.now().Sub(lastMaintenance) >= every {
			if n, qerr := w.store.EnqueueDueTINs(ctx); qerr != nil {
				w.log.Warn().Err(qerr).Msg("etrade: enqueue due probes failed")
			} else if n > 0 {
				w.log.Info().Int64("jobs", n).Msg("etrade: enqueued due probes")
			}
			if n, rerr := w.store.ReclaimStaleJobs(ctx, w.now().Add(-15*time.Minute)); rerr != nil {
				w.log.Warn().Err(rerr).Msg("etrade: reclaim stale jobs failed")
			} else if n > 0 {
				w.log.Info().Int64("jobs", n).Msg("etrade: reclaimed stale jobs")
			}
			lastMaintenance = w.now()
		}

		job, err := w.store.ClaimJob(ctx)
		if err != nil {
			return fmt.Errorf("etrade worker: claim job: %w", err)
		}
		if job != nil {
			usage, uerr := w.store.Usage(ctx, w.now())
			if uerr != nil {
				return fmt.Errorf("etrade worker: usage: %w", uerr)
			}
			if w.cfg.Budget > 0 && usage >= w.cfg.Budget+w.cfg.PriorityReserve {
				// Do not leave a claimed job running while we sleep.
				_ = w.store.ReleaseJob(ctx, job.TIN)
				if err := w.sleep(ctx, untilNextUTCMidnight(w.now())); err != nil {
					return cleanContext(ctx, err)
				}
				continue
			}
			limited, failed, err := w.process(ctx, job.TIN, nil, job, legal)
			if err != nil {
				if ctx.Err() != nil {
					releaseWithBackgroundContext(w.store, job.TIN)
					return nil
				}
				return err
			}
			rateLimits = nextRateLimitStreak(rateLimits, limited)
			if rateLimits >= 5 {
				_ = w.store.Heartbeat(ctx, "run", job.TIN, "paused_waf")
				if err := w.sleep(ctx, time.Hour); err != nil {
					return cleanContext(ctx, err)
				}
				rateLimits = 0
			}
			if err := w.trackProbeFailure(ctx, job.TIN, failed, &consecutiveFailures); err != nil {
				return err
			}
			continue
		}

		usage, err := w.store.Usage(ctx, w.now())
		if err != nil {
			return fmt.Errorf("etrade worker: usage: %w", err)
		}
		if w.cfg.Budget > 0 && usage >= w.cfg.Budget {
			if err := w.sleep(ctx, untilNextUTCMidnight(w.now())); err != nil {
				return cleanContext(ctx, err)
			}
			continue
		}

		rng, err := w.store.NextRange(ctx)
		if err != nil {
			return fmt.Errorf("etrade worker: next range: %w", err)
		}
		if rng == nil {
			// Cache-through expects an idle worker to notice a queued job
			// within one LOOKUP_WAIT, not after a full minute.
			if err := w.sleep(ctx, 5*time.Second); err != nil {
				return cleanContext(ctx, err)
			}
			continue
		}

		next := rng.LastTIN
		if next < rng.StartTIN {
			next = rng.StartTIN
		}
		if next > rng.EndTIN {
			if err := w.store.CompleteRange(ctx, rng); err != nil {
				return fmt.Errorf("etrade worker: complete range: %w", err)
			}
			continue
		}
		tin := formatTIN(next)
		if tin == "" {
			if err := w.store.CompleteRange(ctx, rng); err != nil {
				return fmt.Errorf("etrade worker: complete range: %w", err)
			}
			continue
		}

		// Never re-probe a TIN whose next_attempt_at is in the future; a
		// cache-through or earlier range may already have resolved it.
		if probe, probeErr := w.store.GetProbe(ctx, tin); probeErr == nil &&
			probe != nil && probe.NextAttemptAt != nil && probe.NextAttemptAt.After(w.now()) {
			if err := w.store.SkipRangeTIN(ctx, rng, next+1); err != nil {
				return err
			}
			continue
		}

		limited, failed, err := w.process(ctx, tin, rng, nil, legal)
		if err != nil {
			return err
		}
		rateLimits = nextRateLimitStreak(rateLimits, limited)
		if rateLimits >= 5 {
			_ = w.store.Heartbeat(ctx, "run", tin, "paused_waf")
			if err := w.sleep(ctx, time.Hour); err != nil {
				return cleanContext(ctx, err)
			}
			rateLimits = 0
		}
		if err := w.trackProbeFailure(ctx, tin, failed, &consecutiveFailures); err != nil {
			return err
		}
	}
}

// trackProbeFailure pauses the run when transient portal errors pile up. A
// portal outage then costs a few requests instead of a whole range.
func (w *Worker) trackProbeFailure(ctx context.Context, tin string, failed bool, streak *int) error {
	if !failed {
		*streak = 0
		return nil
	}
	*streak++
	if w.cfg.MaxConsecutiveFailures <= 0 || *streak < w.cfg.MaxConsecutiveFailures {
		return nil
	}
	_ = w.store.Heartbeat(ctx, "run", tin, "portal errors; backing off")
	delay := w.cfg.FailureBackoff
	if delay <= 0 {
		delay = 15 * time.Minute
	}
	*streak = 0
	if err := w.sleep(ctx, delay); err != nil {
		return cleanContext(ctx, err)
	}
	return nil
}

// process fetches one TIN, builds its record, commits the outcome, and indexes
// after commit. It reports whether the attempt hit a rate limit and whether it
// was a transient failure (the outage-guard signal).
func (w *Worker) process(ctx context.Context, tin string, rng *Range, job *Job, legal map[string]business.BusinessType) (bool, bool, error) {
	now := w.now()
	out := Outcome{TIN: tin, TinLookups: 1}
	if job != nil {
		out.JobTIN = job.TIN
	}
	previousAbsent := 0
	if rng != nil {
		out.RangeID = rng.ID
		out.NextTIN = rng.LastTIN + 1
		if out.NextTIN < rng.StartTIN+1 {
			out.NextTIN = rng.StartTIN + 1
		}
		previousAbsent = rng.ConsecutiveAbsent
		out.ConsecutiveAbsent = previousAbsent
	}

	limited := false
	reg, err := w.portal.Registration(ctx, tin)
	out.HTTPRequests += httpAttempts(w.portal)
	if err != nil {
		switch {
		case errors.Is(err, ErrNotFound):
			out.Status = ProbeAbsent
			out.HTTPStatus = 204
			out.ConsecutiveAbsent = previousAbsent + 1
			out.CompleteRange = w.cfg.StopAfterAbsent > 0 && out.ConsecutiveAbsent >= w.cfg.StopAfterAbsent
			out.NextAttemptAt = now.Add(w.cfg.RecheckAbsent)
		case errors.Is(err, ErrRateLimited):
			limited = true
			out.Status = ProbeFailed
			out.HTTPStatus = httpStatus(err)
			out.ErrText = err.Error()
			out.NextAttemptAt = now.Add(30 * time.Second)
		case errors.Is(err, ErrPermanent):
			out.Status = ProbeSkipped
			out.HTTPStatus = httpStatus(err)
			out.ErrText = err.Error()
			out.NextAttemptAt = now.Add(30 * 24 * time.Hour)
		default:
			out.Status = ProbeFailed
			out.HTTPStatus = httpStatus(err)
			out.ErrText = err.Error()
			out.NextAttemptAt = now.Add(6 * time.Hour)
		}
	} else {
		out.HTTPStatus = 200
		details := make(map[string]*LicenseDetail, len(reg.Businesses))
		partial := false
		for _, summary := range reg.Businesses {
			if summary.LicenceNumber == "" {
				partial = true
				continue
			}
			detail, derr := w.portal.License(ctx, summary.LicenceNumber, tin)
			out.HTTPRequests += httpAttempts(w.portal)
			out.LicenseLookups++
			if derr != nil {
				partial = true
				if errors.Is(derr, ErrRateLimited) {
					limited = true
				}
				continue
			}
			details[summary.LicenceNumber] = detail
		}

		record, buildErr := BuildRecord(reg, details, legal, w.cfg.BaseURL)
		if buildErr != nil {
			// An unparseable or incomplete identity is not retried soon.
			out.Status = ProbeSkipped
			out.ErrText = buildErr.Error()
			out.NextAttemptAt = now.Add(30 * 24 * time.Hour)
		} else {
			out.Record = record
			out.ConsecutiveAbsent = 0
			if partial {
				out.Status = ProbePartial
				out.NextAttemptAt = now.Add(6 * time.Hour)
			} else {
				out.Status = ProbeFetched
				claimed, cerr := w.store.IsClaimed(ctx, tin)
				if cerr != nil {
					return limited, false, fmt.Errorf("etrade worker: claimed state %s: %w", tin, cerr)
				}
				if claimed {
					out.NextAttemptAt = now.Add(w.cfg.ClaimedRecheck)
				} else {
					out.NextAttemptAt = now.Add(w.cfg.RecheckFetched)
				}
			}
		}
	}

	businessID, err := w.store.CommitOutcome(ctx, out, w.publisher)
	if err != nil {
		return limited, false, fmt.Errorf("etrade worker: commit %s: %w", tin, err)
	}
	if businessID != uuid.Nil && w.indexer != nil {
		// Indexing is derived; the shared reindex command repairs a failure, but
		// a silent failure hides drift until someone notices.
		if err := w.indexer.IndexBusiness(ctx, businessID); err != nil {
			w.log.Warn().Err(err).Str("tin", tin).Str("business_id", businessID.String()).
				Msg("etrade: index business failed; run crawler reindex")
		}
	}
	return limited, out.Status == ProbeFailed && !limited, nil
}

func nextRateLimitStreak(current int, limited bool) int {
	if limited {
		return current + 1
	}
	return 0
}

func untilNextUTCMidnight(now time.Time) time.Duration {
	next := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
	if !next.After(now) {
		return time.Minute
	}
	return next.Sub(now)
}

func httpStatus(err error) int {
	var statusErr *StatusError
	if errors.As(err, &statusErr) {
		return statusErr.Code
	}
	return 0
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func cleanContext(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func releaseWithBackgroundContext(store WorkerStore, tin string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = store.ReleaseJob(ctx, tin)
}
