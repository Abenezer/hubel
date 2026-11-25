package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/business"
)

// captureRepository is a BusinessRepository that returns a fixed existing row
// and records the model handed to Update.
type captureRepository struct {
	existing *business.Business
	updated  *business.Business
}

func (r *captureRepository) Create(context.Context, *business.Business) error {
	return nil
}

func (r *captureRepository) GetByID(_ context.Context, _ uuid.UUID) (*business.Business, error) {
	return r.existing, nil
}

func (r *captureRepository) GetByTIN(_ context.Context, _ string) (*business.Business, error) {
	return nil, business.ErrNotFound
}

func (r *captureRepository) Update(_ context.Context, updated *business.Business) error {
	r.updated = updated
	return nil
}

func (r *captureRepository) SoftDelete(context.Context, uuid.UUID) error {
	return nil
}

func (r *captureRepository) List(context.Context, business.ListOptions) ([]business.Business, int64, error) {
	return nil, 0, nil
}

func (r *captureRepository) BulkCreate(context.Context, []*business.Business) []error {
	return nil
}

func TestUpdateBusinessPreservesIngestionFields(t *testing.T) {
	tin := "1234567890"
	website := "https://aaran.example.et"
	registeredNameAm := "አራን ሆቴል"
	sourceRegNo := "REG-0001"
	paidUpCapital := 1250000.0
	sourceSyncedAt := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	registrationDate := time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)

	existing := &business.Business{
		ID:                uuid.New(),
		TIN:               &tin,
		RegisteredName:    "Old Name PLC",
		BusinessType:      business.PrivateLimitedCompany,
		OperationalStatus: business.Active,
		RegistrationDate:  &registrationDate,
		Address:           "Old Address",
		ContactEmail:      stringPtr("old@example.com"),
		Website:           &website,
		DataSource:        "addisbiz",
		Sources:           []string{"addisbiz", "owner"},
		QualityFlags:      map[string]any{"phone_missing": true},
		SourceSyncedAt:    &sourceSyncedAt,
		RegisteredNameAm:  &registeredNameAm,
		SourceRegNo:       &sourceRegNo,
		PaidUpCapital:     &paidUpCapital,
		CreatedAt:         time.Now().Add(-time.Hour),
		UpdatedAt:         time.Now(),
	}

	repo := &captureRepository{existing: existing}
	handler := NewBusinessHandler(repo, nil)

	app := fiber.New()
	app.Put("/businesses/:id", handler.UpdateBusiness)

	body := `{
		"registered_name": "New Name PLC",
		"business_type": "private_limited_company",
		"operational_status": "active",
		"registration_date": "2020-01-15",
		"address": "New Address",
		"contact_email": "new@example.com"
	}`

	req := httptest.NewRequest(http.MethodPut, "/businesses/"+existing.ID.String(), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var payload struct {
		Data business.Business `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&payload))
	data := payload.Data

	assert.Equal(t, "addisbiz", data.DataSource)
	assert.Equal(t, []string{"addisbiz", "owner"}, data.Sources)
	require.NotNil(t, data.Website)
	assert.Equal(t, website, *data.Website)
	assert.Equal(t, true, data.QualityFlags["phone_missing"])
	require.NotNil(t, data.SourceSyncedAt)
	assert.True(t, sourceSyncedAt.Equal(*data.SourceSyncedAt))
	require.NotNil(t, data.RegisteredNameAm)
	assert.Equal(t, registeredNameAm, *data.RegisteredNameAm)
	require.NotNil(t, data.SourceRegNo)
	assert.Equal(t, sourceRegNo, *data.SourceRegNo)
	require.NotNil(t, data.PaidUpCapital)
	assert.Equal(t, paidUpCapital, *data.PaidUpCapital)
	assert.Nil(t, data.MergedInto)

	// The same model is handed to async re-indexing.
	require.NotNil(t, repo.updated)
	assert.Equal(t, "addisbiz", repo.updated.DataSource)
	assert.Equal(t, []string{"addisbiz", "owner"}, repo.updated.Sources)
	require.NotNil(t, repo.updated.Website)
	assert.Equal(t, website, *repo.updated.Website)
}

func stringPtr(s string) *string {
	return &s
}
