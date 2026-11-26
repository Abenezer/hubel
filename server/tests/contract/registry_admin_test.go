package contract

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/api/handlers"
	"hubel/server/internal/business"
	"hubel/server/internal/ingest/sources/etrade"
)

type stubRegistryReader struct {
	status  *etrade.Status
	records []etrade.SourceRecord
}

func (s *stubRegistryReader) GetDetail(context.Context, string) (*business.Detail, error) {
	return nil, business.ErrNotFound
}
func (s *stubRegistryReader) GetProbe(context.Context, string) (*etrade.Probe, error) {
	return nil, etrade.ErrNotFound
}
func (s *stubRegistryReader) EnqueueFetch(context.Context, string) (bool, error) {
	return true, nil
}
func (s *stubRegistryReader) WorkerHealthy(context.Context, time.Duration) (bool, error) {
	return true, nil
}
func (s *stubRegistryReader) SourceRecords(context.Context, string) ([]etrade.SourceRecord, error) {
	return s.records, nil
}
func (s *stubRegistryReader) Status(context.Context) (*etrade.Status, error) {
	return s.status, nil
}

func registryApp(reader etrade.Reader) *fiber.App {
	app := fiber.New()
	handler := handlers.NewRegistryHandler(reader)
	app.Get("/api/v1/admin/registry/status", handler.Status)
	app.Get("/api/v1/admin/registry/tin/:tin/source", handler.Source)
	return app
}

func TestRegistryStatusReturnsCounts(t *testing.T) {
	reader := &stubRegistryReader{status: &etrade.Status{
		Worker: etrade.State{Mode: "run"},
		Today:  etrade.Usage{HTTPRequests: 12},
		Totals: map[etrade.ProbeStatus]int64{etrade.ProbeFetched: 3, etrade.ProbeAbsent: 1},
		Ranges: []etrade.Range{{Name: "survey-0", Status: "active"}},
	}}

	resp, err := registryApp(reader).Test(httptest.NewRequest("GET", "/api/v1/admin/registry/status", nil))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var body etrade.Status
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.EqualValues(t, 3, body.Totals[etrade.ProbeFetched])
	assert.Equal(t, 12, body.Today.HTTPRequests)
	require.Len(t, body.Ranges, 1)
}

func TestRegistrySourceReturnsPayloads(t *testing.T) {
	reader := &stubRegistryReader{records: []etrade.SourceRecord{
		{ID: 1, Source: "etrade", Kind: "registration", ExternalKey: "AA/BO/01/1/0003563/2012"},
		{ID: 2, Source: "etrade", Kind: "license", ExternalKey: "AACATB/14/673/43371532/2018"},
	}}

	resp, err := registryApp(reader).Test(httptest.NewRequest("GET", "/api/v1/admin/registry/tin/0036747459/source", nil))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var body struct {
		Data []etrade.SourceRecord `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	require.Len(t, body.Data, 2)
	assert.Equal(t, "registration", body.Data[0].Kind)
	assert.Equal(t, "license", body.Data[1].Kind)
}

func TestRegistrySourceRejectsInvalidTIN(t *testing.T) {
	resp, err := registryApp(&stubRegistryReader{}).Test(httptest.NewRequest("GET", "/api/v1/admin/registry/tin/abc/source", nil))
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}
