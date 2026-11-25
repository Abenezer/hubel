package etrade

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeSurveyPortal struct {
	calls int
	hit   func(tin string) bool
}

func (f *fakeSurveyPortal) Registration(_ context.Context, tin string) (*Registration, error) {
	f.calls++
	if f.hit != nil && f.hit(tin) {
		return &Registration{Tin: tin, BusinessName: "TEST"}, nil
	}
	return nil, ErrNotFound
}

func (f *fakeSurveyPortal) License(context.Context, string, string) (*LicenseDetail, error) {
	return nil, ErrNotFound
}

type surveySample struct {
	blockStart int64
	tin        string
	status     int
	hit        bool
}

type fakeSurveyStore struct {
	samples     []surveySample
	ranges      []SurveyRange
	used        int64
	added       int
	anchorStats map[int64][2]int
	locked      bool
}

func (f *fakeSurveyStore) RecordSurveySample(_ context.Context, blockStart int64, tin string, status int, hit bool) error {
	f.samples = append(f.samples, surveySample{blockStart: blockStart, tin: tin, status: status, hit: hit})
	return nil
}

func (f *fakeSurveyStore) SeedRange(_ context.Context, r SurveyRange) error {
	f.ranges = append(f.ranges, r)
	return nil
}

func (f *fakeSurveyStore) Usage(context.Context, time.Time) (int64, error) { return f.used, nil }

func (f *fakeSurveyStore) AddUsage(_ context.Context, requests int) error {
	f.added += requests
	return nil
}

func (f *fakeSurveyStore) AnchorStats(_ context.Context, blockStart int64) (int, int, bool, error) {
	stats, ok := f.anchorStats[blockStart]
	if !ok {
		return 0, 0, false, nil
	}
	return stats[0], stats[1], true, nil
}

func (f *fakeSurveyStore) TryLock(context.Context) (func(), bool, error) {
	f.locked = true
	return func() {}, true, nil
}

func parseTIN(t *testing.T, tin string) int64 {
	t.Helper()
	var n int64
	_, err := fmt.Sscanf(tin, "%d", &n)
	require.NoError(t, err)
	return n
}

func anchorReport(t *testing.T, report *SurveyReport, anchor int64) AnchorReport {
	t.Helper()
	for _, result := range report.Anchors {
		if result.Anchor == anchor {
			return result
		}
	}
	t.Fatalf("anchor %d not in report", anchor)
	return AnchorReport{}
}

func TestSurveySamplesEveryAnchor(t *testing.T) {
	portal := &fakeSurveyPortal{}
	store := &fakeSurveyStore{}
	cfg := SurveyConfig{
		Anchors:            []int64{0, 1000, 2000},
		SamplesPerAnchor:   5,
		MinHitRate:         0.5,
		MaxRangeWidth:      1000,
		DailyRequestBudget: 1000,
	}

	report, err := RunSurvey(context.Background(), portal, store, cfg)
	require.NoError(t, err)

	assert.Equal(t, 15, portal.calls)
	assert.Equal(t, 15, report.Requests)
	require.Len(t, store.samples, 15)
	require.Len(t, report.Anchors, 3)
	for _, result := range report.Anchors {
		assert.Equal(t, 5, result.Samples)
	}
	assert.Equal(t, "0000000000", store.samples[0].tin)
	assert.Equal(t, "0000001000", store.samples[5].tin)
	assert.Equal(t, 15, store.added, "survey requests count against the daily budget")
}

func TestSurveyComputesHitRates(t *testing.T) {
	portal := &fakeSurveyPortal{hit: func(tin string) bool {
		n := parseTIN(t, tin)
		return n < 3 || (n >= 2000 && n < 2005) // 3/5 at anchor 0, 5/5 at anchor 2000
	}}
	store := &fakeSurveyStore{}
	cfg := SurveyConfig{
		Anchors:            []int64{0, 1000, 2000},
		SamplesPerAnchor:   5,
		MinHitRate:         0.5,
		MaxRangeWidth:      1000,
		DailyRequestBudget: 1000,
	}

	report, err := RunSurvey(context.Background(), portal, store, cfg)
	require.NoError(t, err)

	first := anchorReport(t, report, 0)
	assert.Equal(t, 3, first.Hits)
	assert.InDelta(t, 0.6, first.HitRate, 0.001)

	middle := anchorReport(t, report, 1000)
	assert.Equal(t, 0, middle.Hits)
	assert.InDelta(t, 0, middle.HitRate, 0.001)

	last := anchorReport(t, report, 2000)
	assert.Equal(t, 5, last.Hits)
	assert.InDelta(t, 1.0, last.HitRate, 0.001)
}

func TestSurveySeedsOnlyDenseRanges(t *testing.T) {
	portal := &fakeSurveyPortal{hit: func(tin string) bool {
		n := parseTIN(t, tin)
		return n < 3 || (n >= 2000 && n < 2005)
	}}
	store := &fakeSurveyStore{}
	cfg := SurveyConfig{
		Anchors:            []int64{0, 1000, 2000},
		SamplesPerAnchor:   5,
		MinHitRate:         0.5,
		MaxRangeWidth:      1000,
		DailyRequestBudget: 1000,
		Seed:               true,
	}

	report, err := RunSurvey(context.Background(), portal, store, cfg)
	require.NoError(t, err)

	require.Len(t, store.ranges, 2)
	assert.Equal(t, int64(0), store.ranges[0].StartTIN)
	assert.Equal(t, int64(999), store.ranges[0].EndTIN)
	assert.Equal(t, 400, store.ranges[0].Priority)
	assert.Equal(t, int64(2000), store.ranges[1].StartTIN)
	assert.Equal(t, int64(2999), store.ranges[1].EndTIN)
	assert.Equal(t, 0, store.ranges[1].Priority)
	assert.Len(t, report.Ranges, 2)
}

func TestSurveyStopsAtBudget(t *testing.T) {
	t.Run("zero usage", func(t *testing.T) {
		portal := &fakeSurveyPortal{}
		store := &fakeSurveyStore{}
		report, err := RunSurvey(context.Background(), portal, store, SurveyConfig{
			Anchors:            []int64{0, 1000, 2000},
			SamplesPerAnchor:   5,
			DailyRequestBudget: 5,
		})
		require.NoError(t, err)
		assert.Equal(t, 5, portal.calls)
		assert.Equal(t, 5, report.Requests)
		assert.Len(t, store.samples, 5)
	})

	t.Run("existing usage counts against the budget", func(t *testing.T) {
		portal := &fakeSurveyPortal{}
		store := &fakeSurveyStore{used: 2}
		report, err := RunSurvey(context.Background(), portal, store, SurveyConfig{
			Anchors:            []int64{0, 1000, 2000},
			SamplesPerAnchor:   5,
			DailyRequestBudget: 5,
		})
		require.NoError(t, err)
		assert.Equal(t, 3, portal.calls)
		assert.Equal(t, 3, report.Requests)
	})
}

func TestSurveyRefinesDenseBoundary(t *testing.T) {
	portal := &fakeSurveyPortal{hit: func(tin string) bool {
		return parseTIN(t, tin) <= 600
	}}
	store := &fakeSurveyStore{}
	cfg := SurveyConfig{
		Anchors:            []int64{0, 1000},
		SamplesPerAnchor:   5,
		MinHitRate:         0.5,
		MaxRangeWidth:      1000,
		DailyRequestBudget: 1000,
		RefineBoundary:     true,
		BoundarySamples:    4,
		Seed:               true,
	}

	report, err := RunSurvey(context.Background(), portal, store, cfg)
	require.NoError(t, err)

	require.Len(t, store.ranges, 1)
	assert.Equal(t, int64(0), store.ranges[0].StartTIN)
	assert.LessOrEqual(t, store.ranges[0].EndTIN, int64(700), "the dense tail is capped at the refined boundary")
	assert.GreaterOrEqual(t, store.ranges[0].EndTIN, int64(550))
	assert.Greater(t, report.Requests, 10, "boundary probes count against the budget")
}

func TestSurveyResumesRecordedAnchors(t *testing.T) {
	portal := &fakeSurveyPortal{}
	store := &fakeSurveyStore{anchorStats: map[int64][2]int{
		0: {3, 2},
	}}
	cfg := SurveyConfig{
		Anchors:            []int64{0, 1000},
		SamplesPerAnchor:   3,
		MinHitRate:         0.5,
		MaxRangeWidth:      1000,
		DailyRequestBudget: 1000,
	}

	report, err := RunSurvey(context.Background(), portal, store, cfg)
	require.NoError(t, err)

	assert.Equal(t, 3, portal.calls, "the recorded anchor is not probed again")
	first := anchorReport(t, report, 0)
	assert.Equal(t, 3, first.Samples)
	assert.Equal(t, 2, first.Hits)
}
