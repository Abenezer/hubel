package contract

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/api/handlers"
	"hubel/server/internal/business"
)

// sequenceTINReader returns one queued detail per GetDetail call; a nil entry
// is a cache miss. It records enqueues so tests can assert queue policy.
type sequenceTINReader struct {
	details    []*business.Detail
	probes     []*business.RegistryProbe
	probe      *business.RegistryProbe
	healthy    bool
	queueFalse bool
	queued     []string
	calls      int
}

func (s *sequenceTINReader) GetDetail(context.Context, string) (*business.Detail, error) {
	index := s.calls
	s.calls++
	if index >= len(s.details) {
		return nil, nil
	}
	return s.details[index], nil
}

func (s *sequenceTINReader) GetProbe(context.Context, string) (*business.RegistryProbe, error) {
	if len(s.probes) > 0 {
		probe := s.probes[0]
		if len(s.probes) > 1 {
			s.probes = s.probes[1:]
		}
		return probe, nil
	}
	return s.probe, nil
}

func (s *sequenceTINReader) EnqueueFetch(_ context.Context, tin string) (bool, error) {
	s.queued = append(s.queued, tin)
	return !s.queueFalse, nil
}

func (s *sequenceTINReader) WorkerHealthy(context.Context, time.Duration) (bool, error) {
	return s.healthy, nil
}

type lookupBody struct {
	Status string `json:"status"`
	TIN    string `json:"tin"`
	Data   struct {
		RegisteredName string `json:"registered_name"`
	} `json:"data"`
	Meta struct {
		Cache         string `json:"cache"`
		FetchQueued   bool   `json:"fetch_queued"`
		NextAttemptAt string `json:"next_attempt_at"`
	} `json:"meta"`
}

func doTINRequest(t *testing.T, handler *handlers.BusinessHandler, tin string, wait bool) (*http.Response, lookupBody) {
	t.Helper()
	path := "/businesses/tin/" + tin
	if wait {
		path += "?wait=true"
	}
	resp, err := tinApp(handler).Test(httptest.NewRequest("GET", path, nil))
	require.NoError(t, err)
	t.Cleanup(func() { resp.Body.Close() })

	var body lookupBody
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp, body
}

func futureTime() *time.Time {
	value := time.Now().UTC().Add(6 * time.Hour)
	return &value
}

func TestDefaultMissReturns404AndQueues(t *testing.T) {
	reader := &sequenceTINReader{healthy: true}
	handler := handlers.NewBusinessHandler(nil, nil, handlers.WithEtrade(reader, time.Second))

	resp, body := doTINRequest(t, handler, "0036747459", false)

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	assert.Equal(t, "miss", body.Meta.Cache)
	assert.True(t, body.Meta.FetchQueued)
	assert.Equal(t, []string{"0036747459"}, reader.queued)
}

func TestDefaultMissWorkerDownDoesNotQueue(t *testing.T) {
	reader := &sequenceTINReader{healthy: false}
	handler := handlers.NewBusinessHandler(nil, nil, handlers.WithEtrade(reader, time.Second))

	resp, body := doTINRequest(t, handler, "0036747459", false)

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	assert.False(t, body.Meta.FetchQueued)
	assert.Empty(t, reader.queued)
}

func TestWaitReturns200WhenFilled(t *testing.T) {
	reader := &sequenceTINReader{
		details: []*business.Detail{nil, nil, registryDetail()},
		healthy: true,
	}
	handler := handlers.NewBusinessHandler(nil, nil, handlers.WithEtrade(reader, 700*time.Millisecond))

	resp, body := doTINRequest(t, handler, "0036747459", true)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "ASSEFA DEMISSE WELDEMARIAM", body.Data.RegisteredName)
}

func TestWaitTimesOutWith202(t *testing.T) {
	reader := &sequenceTINReader{healthy: true}
	handler := handlers.NewBusinessHandler(nil, nil, handlers.WithEtrade(reader, 100*time.Millisecond))

	resp, body := doTINRequest(t, handler, "0036747459", true)

	assert.Equal(t, http.StatusAccepted, resp.StatusCode)
	assert.Equal(t, "2", resp.Header.Get("Retry-After"))
	assert.Equal(t, "fetching", body.Status)
	assert.Equal(t, "0036747459", body.TIN)
}

func TestWaitWorkerDownReturns503(t *testing.T) {
	reader := &sequenceTINReader{healthy: false}
	handler := handlers.NewBusinessHandler(nil, nil, handlers.WithEtrade(reader, time.Second))

	resp, _ := doTINRequest(t, handler, "0036747459", true)

	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	assert.Equal(t, "2", resp.Header.Get("Retry-After"))
	assert.Empty(t, reader.queued)
}

func TestWaitFailedReturns422(t *testing.T) {
	next := futureTime()
	reader := &sequenceTINReader{
		healthy: true,
		probe:   &business.RegistryProbe{Status: "failed", NextAttemptAt: next},
	}
	handler := handlers.NewBusinessHandler(nil, nil, handlers.WithEtrade(reader, time.Second))

	resp, body := doTINRequest(t, handler, "0036747459", true)

	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.NotEmpty(t, body.Meta.NextAttemptAt)
	assert.Empty(t, reader.queued)
}

func TestAbsentFreshReturns404WithoutQueue(t *testing.T) {
	next := futureTime()
	reader := &sequenceTINReader{
		healthy: true,
		probe:   &business.RegistryProbe{Status: "absent", NextAttemptAt: next},
	}
	handler := handlers.NewBusinessHandler(nil, nil, handlers.WithEtrade(reader, time.Second))

	resp, body := doTINRequest(t, handler, "0036747459", false)

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	assert.Equal(t, "absent", body.Meta.Cache)
	assert.False(t, body.Meta.FetchQueued)
	assert.Empty(t, reader.queued)
}

func TestAbsentFreshWaitStays404(t *testing.T) {
	reader := &sequenceTINReader{
		healthy: true,
		probe:   &business.RegistryProbe{Status: "absent", NextAttemptAt: futureTime()},
	}
	handler := handlers.NewBusinessHandler(nil, nil, handlers.WithEtrade(reader, 100*time.Millisecond))

	resp, body := doTINRequest(t, handler, "0036747459", true)

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	assert.Equal(t, "absent", body.Meta.Cache)
	assert.Empty(t, reader.queued)
}

func TestPartialReturns200WithMeta(t *testing.T) {
	reader := &sequenceTINReader{
		details: []*business.Detail{registryDetail()},
		probe:   &business.RegistryProbe{Status: "partial"},
		healthy: true,
	}
	handler := handlers.NewBusinessHandler(nil, nil, handlers.WithEtrade(reader, time.Second))

	resp, body := doTINRequest(t, handler, "0036747459", false)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "partial", body.Meta.Cache)
}

func TestDefaultMissFailedFreshDoesNotQueue(t *testing.T) {
	reader := &sequenceTINReader{
		healthy: true,
		probe:   &business.RegistryProbe{Status: "failed", NextAttemptAt: futureTime()},
	}
	handler := handlers.NewBusinessHandler(nil, nil, handlers.WithEtrade(reader, time.Second))

	resp, body := doTINRequest(t, handler, "0036747459", false)

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	assert.False(t, body.Meta.FetchQueued)
	assert.NotEmpty(t, body.Meta.NextAttemptAt)
	assert.Empty(t, reader.queued)
}

func TestDefaultMissDoneJobDoesNotClaimQueue(t *testing.T) {
	reader := &sequenceTINReader{healthy: true, queueFalse: true}
	handler := handlers.NewBusinessHandler(nil, nil, handlers.WithEtrade(reader, time.Second))

	resp, body := doTINRequest(t, handler, "0036747459", false)

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	assert.False(t, body.Meta.FetchQueued, "an already-done job must not be reported as queued")
}

func TestWaitObservesFailureDuringWait(t *testing.T) {
	next := futureTime()
	reader := &sequenceTINReader{
		healthy: true,
		probes: []*business.RegistryProbe{
			nil, // first probe in registryMiss: no prior attempt
			{Status: "failed", NextAttemptAt: next},
		},
	}
	handler := handlers.NewBusinessHandler(nil, nil, handlers.WithEtrade(reader, 700*time.Millisecond))

	resp, body := doTINRequest(t, handler, "0036747459", true)

	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.NotEmpty(t, body.Meta.NextAttemptAt)
}
