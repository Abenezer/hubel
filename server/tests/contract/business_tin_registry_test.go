package contract

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/api/handlers"
	"hubel/server/internal/business"
)

type stubTINReader struct {
	detail    *business.Detail
	probe     *business.RegistryProbe
	detailErr error
	healthy   bool
	queued    []string
}

func (s *stubTINReader) GetDetail(context.Context, string) (*business.Detail, error) {
	if s.detailErr != nil {
		return nil, s.detailErr
	}
	return s.detail, nil
}

func (s *stubTINReader) GetProbe(context.Context, string) (*business.RegistryProbe, error) {
	return s.probe, nil
}

func (s *stubTINReader) EnqueueFetch(_ context.Context, tin string) (bool, error) {
	s.queued = append(s.queued, tin)
	return true, nil
}

func (s *stubTINReader) WorkerHealthy(context.Context, time.Duration) (bool, error) {
	return s.healthy, nil
}

type stubBusinessRepo struct {
	biz *business.Business
	err error
}

func (s stubBusinessRepo) Create(context.Context, *business.Business) error { return nil }
func (s stubBusinessRepo) GetByID(context.Context, uuid.UUID) (*business.Business, error) {
	return s.biz, s.err
}
func (s stubBusinessRepo) GetByTIN(context.Context, string) (*business.Business, error) {
	return s.biz, s.err
}
func (s stubBusinessRepo) Update(context.Context, *business.Business) error { return nil }
func (s stubBusinessRepo) SoftDelete(context.Context, uuid.UUID) error      { return nil }
func (s stubBusinessRepo) List(context.Context, business.ListOptions) ([]business.Business, int64, error) {
	return nil, 0, nil
}
func (s stubBusinessRepo) BulkCreate(context.Context, []*business.Business) []error { return nil }

func registryDetail() *business.Detail {
	tin := "0036747459"
	nameEN := "ASSEFA DEMISSE"
	renewed := "2026-07-07"
	return &business.Detail{
		Business: business.Business{
			ID:                uuid.New(),
			TIN:               &tin,
			RegisteredName:    "ASSEFA DEMISSE WELDEMARIAM",
			BusinessType:      business.SoleProprietorship,
			OperationalStatus: business.Active,
			DataSource:        "etrade",
			Sources:           []string{"etrade"},
		},
		ClaimState: business.ClaimUnclaimed,
		Licenses: []business.BusinessLicense{{
			LicenseNumber: "AACATB/14/673/43371532/2018",
			Status:        1,
			RenewedTo:     &renewed,
		}},
		Managers: []business.Manager{{NameEN: &nameEN}},
	}
}

func tinApp(handler *handlers.BusinessHandler) *fiber.App {
	app := fiber.New()
	app.Get("/businesses/tin/:tin", handler.GetByTIN)
	return app
}

func TestGetByTINReturnsLicensesAndManagers(t *testing.T) {
	reader := &stubTINReader{detail: registryDetail(), probe: &business.RegistryProbe{Status: "fetched"}}
	handler := handlers.NewBusinessHandler(nil, nil, handlers.WithEtrade(reader, time.Second))

	resp, err := tinApp(handler).Test(httptest.NewRequest("GET", "/businesses/tin/0036747459", nil))
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)

	var body struct {
		Data business.Detail `json:"data"`
		Meta struct {
			Cache string `json:"cache"`
		} `json:"meta"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	require.Len(t, body.Data.Licenses, 1)
	assert.Equal(t, "AACATB/14/673/43371532/2018", body.Data.Licenses[0].LicenseNumber)
	require.Len(t, body.Data.Managers, 1)
	assert.Equal(t, "ASSEFA DEMISSE", *body.Data.Managers[0].NameEN)
	assert.Equal(t, business.ClaimUnclaimed, body.Data.ClaimState)
	assert.Equal(t, "hit", body.Meta.Cache)
}

func TestGetByTINClaimedState(t *testing.T) {
	detail := registryDetail()
	detail.ClaimState = business.ClaimClaimed
	reader := &stubTINReader{detail: detail}
	handler := handlers.NewBusinessHandler(nil, nil, handlers.WithEtrade(reader, time.Second))

	resp, err := tinApp(handler).Test(httptest.NewRequest("GET", "/businesses/tin/0036747459", nil))
	require.NoError(t, err)
	defer resp.Body.Close()

	var body struct {
		Data business.Detail `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, business.ClaimClaimed, body.Data.ClaimState)
}

func TestGetByTINWithoutRegistryKeepsOldShape(t *testing.T) {
	biz := &business.Business{ID: uuid.New(), RegisteredName: "MANUAL BUSINESS", DataSource: "manual"}
	repo := stubBusinessRepo{biz: biz}
	handler := handlers.NewBusinessHandler(repo, nil)

	resp, err := tinApp(handler).Test(httptest.NewRequest("GET", "/businesses/tin/1234567890", nil))
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)

	var body map[string]json.RawMessage
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	_, hasMeta := body["meta"]
	assert.False(t, hasMeta, "the no-registry path keeps the existing response shape")
	assert.Contains(t, string(body["data"]), "MANUAL BUSINESS")
}

func TestGetByTINPartialMarksMissingLicenceDetails(t *testing.T) {
	reader := &stubTINReader{
		detail: registryDetail(),
		probe:  &business.RegistryProbe{Status: "partial"},
	}
	handler := handlers.NewBusinessHandler(nil, nil, handlers.WithEtrade(reader, time.Second))

	resp, err := tinApp(handler).Test(httptest.NewRequest("GET", "/businesses/tin/0036747459", nil))
	require.NoError(t, err)
	defer resp.Body.Close()

	var body struct {
		Meta struct {
			Cache                 string `json:"cache"`
			MissingLicenseDetails bool   `json:"missing_license_details"`
		} `json:"meta"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, "partial", body.Meta.Cache)
	assert.True(t, body.Meta.MissingLicenseDetails)
}
