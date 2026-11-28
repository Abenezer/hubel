package etrade

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// MaxTINValue is the inclusive upper bound of the ten-digit TIN space.
const MaxTINValue int64 = 9_999_999_999

// Limits shared by the CLI, the admin API, and the serve command.
const (
	MaxSurveyAnchors = 50
	MaxSurveySamples = 500
)

// DefaultSurveyAnchors are the empirically chosen probes from design §11.
var DefaultSurveyAnchors = []int64{
	0,
	1_000,
	10_000,
	100_000,
	1_000_000,
	2_000_000,
	5_000_000,
	10_000_000,
	20_000_000,
	50_000_000,
	100_000_000,
	200_000_000,
	500_000_000,
	1_000_000_000,
	2_000_000_000,
	5_000_000_000,
	9_000_000_000,
}

// SurveyConfig controls one survey run.
type SurveyConfig struct {
	Anchors            []int64
	SamplesPerAnchor   int
	MinHitRate         float64
	MaxRangeWidth      int64
	DailyRequestBudget int
	RefineBoundary     bool
	BoundarySamples    int
	// Seed inserts the recommended ranges. Without it, RunSurvey only reports.
	Seed bool
}

// SurveyRange is one range the survey recommends seeding.
type SurveyRange struct {
	Name     string `json:"name"`
	StartTIN int64  `json:"start_tin"`
	EndTIN   int64  `json:"end_tin"`
	Priority int    `json:"priority"`
}

// AnchorReport is one anchor's measured hit rate.
type AnchorReport struct {
	Anchor  int64   `json:"anchor"`
	Samples int     `json:"samples"`
	Hits    int     `json:"hits"`
	HitRate float64 `json:"hit_rate"`
}

// SurveyReport is the survey's output. The operator reviews it before seeding.
type SurveyReport struct {
	Anchors  []AnchorReport `json:"anchors"`
	Ranges   []SurveyRange  `json:"ranges"`
	Requests int            `json:"requests"`
}

// SurveyStore persists evidence and recommended ranges, and reports the day's
// already-spent budget.
type SurveyStore interface {
	RecordSurveySample(ctx context.Context, blockStart int64, tin string, httpStatus int, hit bool) error
	SeedRange(ctx context.Context, r SurveyRange) error
	Usage(ctx context.Context, day time.Time) (int64, error)
	AddUsage(ctx context.Context, requests int) error
	AnchorStats(ctx context.Context, blockStart int64) (samples int, hits int, found bool, err error)
	TryLock(ctx context.Context) (release func(), ok bool, err error)
}

// RunSurvey probes consecutive TINs at each anchor, refines the dense/sparse
// boundary when asked, records every sample, and (for dense anchors) reports
// bounded ranges. It never exceeds the remaining daily request budget.
func RunSurvey(ctx context.Context, portal Portal, store SurveyStore, cfg SurveyConfig) (*SurveyReport, error) {
	if len(cfg.Anchors) == 0 {
		cfg.Anchors = DefaultSurveyAnchors
	}
	if cfg.SamplesPerAnchor <= 0 {
		cfg.SamplesPerAnchor = 100
	}
	if cfg.MinHitRate <= 0 {
		cfg.MinHitRate = 0.20
	}
	if cfg.MaxRangeWidth <= 0 {
		cfg.MaxRangeWidth = 1_000_000
	}
	if cfg.BoundarySamples <= 0 {
		cfg.BoundarySamples = 30
	}

	if store != nil {
		release, ok, lockErr := store.TryLock(ctx)
		if lockErr != nil {
			return nil, fmt.Errorf("etrade survey: lock: %w", lockErr)
		}
		if !ok {
			return nil, fmt.Errorf("etrade survey: another etrade process holds the lock; stop the worker first")
		}
		defer release()
	}

	used := int64(0)
	if cfg.DailyRequestBudget > 0 {
		current, err := store.Usage(ctx, time.Now().UTC())
		if err != nil {
			return nil, fmt.Errorf("etrade survey: read usage: %w", err)
		}
		used = current
	}
	remaining := func() int {
		if cfg.DailyRequestBudget <= 0 {
			return int(^uint(0) >> 1)
		}
		left := int64(cfg.DailyRequestBudget) - used
		if left <= 0 {
			return 0
		}
		return int(left)
	}

	report := &SurveyReport{Anchors: make([]AnchorReport, 0, len(cfg.Anchors))}
	probed := 0

	for _, anchor := range cfg.Anchors {
		if samples, hits, found, err := store.AnchorStats(ctx, anchor); err != nil {
			return nil, fmt.Errorf("etrade survey: anchor stats %d: %w", anchor, err)
		} else if found && samples > 0 {
			report.Anchors = append(report.Anchors, AnchorReport{
				Anchor:  anchor,
				Samples: samples,
				Hits:    hits,
				HitRate: float64(hits) / float64(samples),
			})
			continue
		}

		limit := remaining()
		if limit <= 0 {
			break
		}
		if limit > cfg.SamplesPerAnchor {
			limit = cfg.SamplesPerAnchor
		}

		anchorRequests := 0
		result := AnchorReport{Anchor: anchor}
		for offset := 0; offset < limit; offset++ {
			tin := formatTIN(anchor + int64(offset))
			if tin == "" {
				break
			}
			status, hit, requests := probeRegistration(ctx, portal, tin)
			used += int64(requests)
			probed += requests
			anchorRequests += requests
			if err := store.RecordSurveySample(ctx, anchor, tin, status, hit); err != nil {
				return nil, fmt.Errorf("etrade survey: record sample %s: %w", tin, err)
			}
			result.Samples++
			if hit {
				result.Hits++
			}
		}
		if result.Samples == 0 {
			continue
		}
		result.HitRate = float64(result.Hits) / float64(result.Samples)
		report.Anchors = append(report.Anchors, result)
		if anchorRequests > 0 {
			if err := store.AddUsage(ctx, anchorRequests); err != nil {
				return nil, fmt.Errorf("etrade survey: record usage: %w", err)
			}
		}
	}

	caps := make(map[int]int64)
	if cfg.RefineBoundary {
		for i := 0; i+1 < len(report.Anchors); i++ {
			dense, sparse := report.Anchors[i], report.Anchors[i+1]
			if dense.HitRate < cfg.MinHitRate || sparse.HitRate >= cfg.MinHitRate {
				continue
			}
			boundary, requests, err := refineBoundary(ctx, portal, store, cfg, dense.Anchor, sparse.Anchor, remaining)
			if err != nil {
				return nil, err
			}
			used += int64(requests)
			probed += requests
			if requests > 0 {
				if err := store.AddUsage(ctx, requests); err != nil {
					return nil, fmt.Errorf("etrade survey: record boundary usage: %w", err)
				}
			}
			caps[i] = boundary
			break
		}
	}

	for i, result := range report.Anchors {
		if result.HitRate < cfg.MinHitRate {
			continue
		}
		end := result.Anchor + cfg.MaxRangeWidth - 1
		if cap, ok := caps[i]; ok && cap < end {
			end = cap
		}
		if end > MaxTINValue {
			end = MaxTINValue
		}
		if end < result.Anchor {
			continue
		}

		seed := SurveyRange{
			Name:     fmt.Sprintf("survey-%010d-%010d", result.Anchor, end),
			StartTIN: result.Anchor,
			EndTIN:   end,
			Priority: int((1 - result.HitRate) * 1000),
		}
		if cfg.Seed {
			if err := store.SeedRange(ctx, seed); err != nil {
				return nil, fmt.Errorf("etrade survey: seed range %s: %w", seed.Name, err)
			}
		}
		report.Ranges = append(report.Ranges, seed)
	}

	report.Requests = probed
	return report, nil
}

// refineBoundary bisects between a dense and a sparse anchor and returns the
// last TIN that still measured dense. It records its probes as samples.
func refineBoundary(ctx context.Context, portal Portal, store SurveyStore, cfg SurveyConfig, lo, hi int64, remaining func() int) (int64, int, error) {
	requests := 0
	left := func() int {
		available := remaining() - requests
		if available < 0 {
			return 0
		}
		return available
	}
	for iteration := 0; iteration < 10; iteration++ {
		if left() <= 0 {
			break
		}
		mid := lo + (hi-lo)/2
		if mid == lo || mid == hi {
			break
		}

		samples := cfg.BoundarySamples
		if samples > left() {
			samples = left()
		}
		hits := 0
		for offset := 0; offset < samples; offset++ {
			tin := formatTIN(mid + int64(offset))
			if tin == "" {
				break
			}
			status, hit, calls := probeRegistration(ctx, portal, tin)
			requests += calls
			if err := store.RecordSurveySample(ctx, mid, tin, status, hit); err != nil {
				return lo, requests, fmt.Errorf("etrade survey: record boundary sample %s: %w", tin, err)
			}
			if hit {
				hits++
			}
		}
		if samples == 0 {
			break
		}
		if float64(hits)/float64(samples) >= cfg.MinHitRate {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo, requests, nil
}

// probeRegistration performs one budgeted registration probe. A 417 or 429 is
// retried after the shared fetcher's pause; 204/404 is a miss.
func probeRegistration(ctx context.Context, portal Portal, tin string) (status int, hit bool, requests int) {
	for attempt := 0; attempt < 3; attempt++ {
		_, err := portal.Registration(ctx, tin)
		requests += httpAttempts(portal)
		switch {
		case err == nil:
			return 200, true, requests
		case errors.Is(err, ErrNotFound):
			return 204, false, requests
		case errors.Is(err, ErrRateLimited):
			continue
		default:
			return 0, false, requests
		}
	}
	return 417, false, requests
}

func formatTIN(value int64) string {
	if value < 0 || value > MaxTINValue {
		return ""
	}
	return fmt.Sprintf("%010d", value)
}
