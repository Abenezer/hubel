package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
	ingeststore "hubel/server/internal/ingest/store"
)

func sampleStatus() (uuid.UUID, ingeststore.RunStatus) {
	runID := uuid.New()
	return runID, ingeststore.RunStatus{
		Run: ingest.Run{ID: runID, Source: "addisbiz", Status: "running"},
		Counters: ingest.RunCounters{
			IndexDone:  12,
			DetailDone: 34,
			New:        5,
			Updated:    7,
			Skipped:    2,
			Invalid:    1,
			Requests:   46,
			Errors:     3,
		},
		Queued:              8,
		Running:             1,
		Failed:              2,
		Skipped:             4,
		StartedAt:           testNow.Add(-time.Hour),
		LastHeartbeatAt:     testNow.Add(-30 * time.Second),
		ThroughputPerSecond: 0.5,
		ETA:                 timePtr(testNow.Add(16 * time.Second)),
		Errors:              map[string]int64{"http 500 for https://addisbiz.com/x": 2, "timeout": 1},
	}
}

func timePtr(t time.Time) *time.Time { return &t }

func latestRunFunc(t *testing.T, run ingest.Run) func(context.Context, string) (*ingest.Run, error) {
	t.Helper()
	return func(_ context.Context, source string) (*ingest.Run, error) {
		assert.Equal(t, run.Source, source)
		copied := run
		return &copied, nil
	}
}

func TestStatusUsesReporterCapability(t *testing.T) {
	runID, status := sampleStatus()
	src := &fakeSource{name: "addisbiz", statusResult: status}
	rt := &cliRuntime{
		Sources:   map[string]ingest.Source{"addisbiz": src},
		LatestRun: latestRunFunc(t, status.Run),
	}
	deps, _ := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"status", "--source", "addisbiz"}, deps)

	require.NoError(t, err)
	require.Len(t, src.statusCalls, 1)
	assert.Equal(t, runID, src.statusCalls[0])
	out := outBuffer(deps).String()
	assert.Contains(t, out, "running")
	assert.Contains(t, out, "queued 8")
	assert.Contains(t, out, "http 500")
}

func TestStatusWithoutReporterIsUsageError(t *testing.T) {
	rt := &cliRuntime{
		Sources: map[string]ingest.Source{"addisbiz": &plainSource{name: "addisbiz"}},
	}
	deps, _ := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"status", "--source", "addisbiz", "--run", uuid.NewString()}, deps)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUsage)
	assert.Contains(t, err.Error(), "status")
}

func TestStatusJSONShape(t *testing.T) {
	runID, status := sampleStatus()
	src := &fakeSource{name: "addisbiz", statusResult: status}
	rt := &cliRuntime{
		Sources:   map[string]ingest.Source{"addisbiz": src},
		LatestRun: latestRunFunc(t, status.Run),
	}
	deps, _ := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"status", "--source", "addisbiz", "--run", runID.String(), "--json"}, deps)

	require.NoError(t, err)
	var doc map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(outBuffer(deps).Bytes(), &doc))
	for _, key := range []string{
		"run", "counters", "queued", "running", "failed", "skipped",
		"started_at", "last_heartbeat_at", "throughput_per_second", "errors",
	} {
		assert.Contains(t, doc, key)
	}

	var queued int64
	require.NoError(t, json.Unmarshal(doc["queued"], &queued))
	assert.Equal(t, int64(8), queued)

	var runDoc struct {
		ID     string `json:"id"`
		Source string `json:"source"`
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(doc["run"], &runDoc))
	assert.Equal(t, runID.String(), runDoc.ID)
	assert.Equal(t, "addisbiz", runDoc.Source)
	assert.Equal(t, "running", runDoc.Status)

	var counters struct {
		IndexDone  int64 `json:"index_done"`
		DetailDone int64 `json:"detail_done"`
	}
	require.NoError(t, json.Unmarshal(doc["counters"], &counters))
	assert.Equal(t, int64(12), counters.IndexDone)
	assert.Equal(t, int64(34), counters.DetailDone)

	var reportedErrors map[string]int64
	require.NoError(t, json.Unmarshal(doc["errors"], &reportedErrors))
	assert.Equal(t, int64(2), reportedErrors["http 500 for https://addisbiz.com/x"])
}

func TestStatusUsesLatestRunWhenRunOmitted(t *testing.T) {
	runID, status := sampleStatus()
	src := &fakeSource{name: "addisbiz", statusResult: status}
	called := false
	rt := &cliRuntime{
		Sources: map[string]ingest.Source{"addisbiz": src},
		LatestRun: func(context.Context, string) (*ingest.Run, error) {
			called = true
			return &ingest.Run{ID: runID, Source: "addisbiz", Status: "running"}, nil
		},
	}
	deps, _ := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"status", "--source", "addisbiz", "--json"}, deps)

	require.NoError(t, err)
	assert.True(t, called)
	require.Len(t, src.statusCalls, 1)
	assert.Equal(t, runID, src.statusCalls[0])
}

func TestStatusNoRunIsError(t *testing.T) {
	src := &fakeSource{name: "addisbiz"}
	rt := &cliRuntime{
		Sources:   map[string]ingest.Source{"addisbiz": src},
		LatestRun: func(context.Context, string) (*ingest.Run, error) { return nil, nil },
	}
	deps, _ := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"status", "--source", "addisbiz"}, deps)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "no run")
	assert.Empty(t, src.statusCalls)
}

func TestStatusRequiresSource(t *testing.T) {
	deps, capture := testCLIDeps(t, testConfig(), &cliRuntime{})
	err := run([]string{"status"}, deps)
	require.Error(t, err)
	assert.ErrorIs(t, err, errUsage)
	assert.Equal(t, 0, capture.calls)
}

func TestRetryUsesRetryerCapability(t *testing.T) {
	runID := uuid.New()
	src := &fakeSource{name: "addisbiz", retryCount: 3}
	rt := &cliRuntime{Sources: map[string]ingest.Source{"addisbiz": src}}
	deps, _ := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"retry", "--source", "addisbiz", "--run", runID.String()}, deps)

	require.NoError(t, err)
	require.Len(t, src.retryCalls, 1)
	assert.Equal(t, runID, src.retryCalls[0])
	assert.Contains(t, outBuffer(deps).String(), "3")
}

func TestRetryWithoutRetryerIsUsageError(t *testing.T) {
	rt := &cliRuntime{
		Sources: map[string]ingest.Source{"addisbiz": &plainSource{name: "addisbiz"}},
	}
	deps, _ := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"retry", "--source", "addisbiz", "--run", uuid.NewString()}, deps)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUsage)
	assert.Contains(t, err.Error(), "retry")
}

// memWorkStore is a tiny in-memory model of ResetFailed: only failed rows move
// back to queued. It pins the retry contract the CLI relies on.
type memWorkStore struct {
	mu     sync.Mutex
	status map[string]string
}

func newMemWorkStore() *memWorkStore {
	return &memWorkStore{status: map[string]string{
		"failed":  "failed",
		"done":    "done",
		"skipped": "skipped",
		"queued":  "queued",
	}}
}

func (s *memWorkStore) ResetFailed(context.Context, uuid.UUID) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var reset int64
	for key, status := range s.status {
		if status == "failed" {
			s.status[key] = "queued"
			reset++
		}
	}
	return reset, nil
}

type storeBackedSource struct {
	plainSource
	store *memWorkStore
}

func (s *storeBackedSource) Retry(ctx context.Context, runID uuid.UUID) (int64, error) {
	return s.store.ResetFailed(ctx, runID)
}

func TestRetryResetsOnlyFailedItems(t *testing.T) {
	store := newMemWorkStore()
	src := &storeBackedSource{plainSource: plainSource{name: "addisbiz"}, store: store}
	rt := &cliRuntime{Sources: map[string]ingest.Source{"addisbiz": src}}
	deps, _ := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"retry", "--source", "addisbiz", "--run", uuid.NewString()}, deps)

	require.NoError(t, err)
	assert.Equal(t, "queued", store.status["failed"], "failed work is requeued")
	assert.Equal(t, "done", store.status["done"], "done work is untouched")
	assert.Equal(t, "skipped", store.status["skipped"], "skipped work is never retried")
	assert.Equal(t, "queued", store.status["queued"], "queued work stays queued")
	assert.Contains(t, outBuffer(deps).String(), "1")
}

func TestRetryUsesLatestRunWhenRunOmitted(t *testing.T) {
	runID := uuid.New()
	src := &fakeSource{name: "addisbiz", retryCount: 2}
	called := false
	rt := &cliRuntime{
		Sources: map[string]ingest.Source{"addisbiz": src},
		LatestRun: func(context.Context, string) (*ingest.Run, error) {
			called = true
			return &ingest.Run{ID: runID, Source: "addisbiz", Status: "paused"}, nil
		},
	}
	deps, _ := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"retry", "--source", "addisbiz"}, deps)

	require.NoError(t, err)
	assert.True(t, called)
	require.Len(t, src.retryCalls, 1)
	assert.Equal(t, runID, src.retryCalls[0])
}

func TestStatusReporterErrorIsRuntimeError(t *testing.T) {
	runID := uuid.New()
	src := &fakeSource{name: "addisbiz", statusErr: errors.New("database down")}
	rt := &cliRuntime{Sources: map[string]ingest.Source{"addisbiz": src}}
	deps, _ := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"status", "--source", "addisbiz", "--run", runID.String()}, deps)

	require.Error(t, err)
	assert.NotErrorIs(t, err, errUsage)
	assert.Contains(t, err.Error(), "database down")
}

func TestRetryCompletedRunIsUsageError(t *testing.T) {
	runID := uuid.New()
	notRetryable := fmt.Errorf("run is completed: %w", ingest.ErrRunNotRetryable)
	src := &fakeSource{name: "addisbiz", retryErr: notRetryable}
	rt := &cliRuntime{Sources: map[string]ingest.Source{"addisbiz": src}}
	deps, _ := testCLIDeps(t, testConfig(), rt)

	err := run([]string{"retry", "--source", "addisbiz", "--run", runID.String()}, deps)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUsage, "a completed run cannot be reopened")
	assert.Contains(t, err.Error(), "completed")
}

func TestForeignRunIsUsageError(t *testing.T) {
	runID := uuid.New()
	mismatch := fmt.Errorf("run belongs to etrade: %w", ingest.ErrRunSourceMismatch)

	t.Run("status", func(t *testing.T) {
		src := &fakeSource{name: "addisbiz", statusErr: mismatch}
		rt := &cliRuntime{Sources: map[string]ingest.Source{"addisbiz": src}}
		deps, _ := testCLIDeps(t, testConfig(), rt)

		err := run([]string{"status", "--source", "addisbiz", "--run", runID.String()}, deps)

		require.Error(t, err)
		assert.ErrorIs(t, err, errUsage)
	})

	t.Run("retry", func(t *testing.T) {
		src := &fakeSource{name: "addisbiz", retryErr: mismatch}
		rt := &cliRuntime{Sources: map[string]ingest.Source{"addisbiz": src}}
		deps, _ := testCLIDeps(t, testConfig(), rt)

		err := run([]string{"retry", "--source", "addisbiz", "--run", runID.String()}, deps)

		require.Error(t, err)
		assert.ErrorIs(t, err, errUsage)
	})
}
