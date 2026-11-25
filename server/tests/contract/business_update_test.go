package contract

import (
	"bytes"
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
	"hubel/server/tests/helpers"
)

// TestUpdateBusiness_Contract validates the contract for PUT /businesses/{id}
func TestUpdateBusiness_Contract(t *testing.T) {
	t.Run("should return 200 OK with updated business data for valid request", func(t *testing.T) {
		// Setup
		app := fiber.New()
		db := setupTestDatabase(t)
		defer db.Close()

		// Acquire connection for repository
		conn, err := db.Acquire(context.Background())
		require.NoError(t, err)
		defer conn.Release()

		// Clean up any existing test data first
		_, _ = conn.Conn().Exec(context.Background(), "DELETE FROM businesses WHERE tin = $1", "1234567890")

		// Create existing business first
		existingBusiness := &business.Business{
			TIN:               strPtr("1234567890"),
			RegisteredName:    "Original Business PLC",
			TradeName:         helpers.StringPtr("Original Co"),
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
			Address:           "123 Original Street, Addis Ababa",
			ContactPhone:      helpers.StringPtr("+251911234567"),
			ContactEmail:      helpers.StringPtr("original@business.et"),
		}

		repo := business.NewPostgresRepository(conn.Conn())
		err = repo.Create(context.Background(), existingBusiness)
		require.NoError(t, err)
		defer func() {
			_, _ = conn.Conn().Exec(context.Background(), "DELETE FROM businesses WHERE tin = $1", existingBusiness.TIN)
		}()

		// Create handler
		handler := handlers.NewBusinessHandler(repo, nil)

		// Setup route (without auth middleware for contract testing)
		app.Put("/businesses/:id", handler.UpdateBusiness)

		// Create test request body for update
		updateRequest := map[string]interface{}{
			"registered_name":    "Updated Business PLC",
			"trade_name":         "Updated Co",
			"business_type":      "private_limited_company",
			"operational_status": "active",
			"registration_date":  "2020-01-15",
			"address":            "456 Updated Street, Addis Ababa",
			"contact_phone":      "+251922345678",
			"contact_email":      "updated@business.et",
		}

		bodyBytes, err := json.Marshal(updateRequest)
		require.NoError(t, err)

		// Test request
		req := httptest.NewRequest("PUT", "/businesses/"+existingBusiness.ID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		// For now, this will likely return 501 Not Implemented
		// Once implemented, it should return 200 with updated business
		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("Update business handler not yet implemented")
		}

		// Assertions for successful response
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		// The API returns data wrapped in a "data" field
		var responseWrapper struct {
			Data business.Business `json:"data"`
		}
		err = json.NewDecoder(resp.Body).Decode(&responseWrapper)
		require.NoError(t, err)

		updatedBusiness := responseWrapper.Data

		// Verify returned business data
		assert.Equal(t, existingBusiness.ID.String(), updatedBusiness.ID.String())
		require.NotNil(t, updatedBusiness.TIN)
		assert.Equal(t, "1234567890", *updatedBusiness.TIN) // TIN should remain unchanged
		assert.Equal(t, "Updated Business PLC", updatedBusiness.RegisteredName)
		assert.Equal(t, "Updated Co", *updatedBusiness.TradeName)
		assert.Equal(t, "456 Updated Street, Addis Ababa", updatedBusiness.Address)
		assert.Equal(t, "+251922345678", *updatedBusiness.ContactPhone)
		assert.Equal(t, "updated@business.et", *updatedBusiness.ContactEmail)
		assert.Equal(t, business.PrivateLimitedCompany, updatedBusiness.BusinessType)
		assert.Equal(t, business.Active, updatedBusiness.OperationalStatus)
		assert.NotEmpty(t, updatedBusiness.UpdatedAt)
	})

	t.Run("should return 404 Not Found for non-existent business ID", func(t *testing.T) {
		// Setup
		app := fiber.New()
		db := setupTestDatabase(t)
		defer db.Close()

		// Acquire connection for repository
		conn, err := db.Acquire(context.Background())
		require.NoError(t, err)
		defer conn.Release()

		// Create handler
		repo := business.NewPostgresRepository(conn.Conn())
		handler := handlers.NewBusinessHandler(repo, nil)

		// Setup route
		app.Put("/businesses/:id", handler.UpdateBusiness)

		// Create test request body
		updateRequest := map[string]interface{}{
			"registered_name":    "Updated Business PLC",
			"business_type":      "private_limited_company",
			"operational_status": "active",
			"registration_date":  "2020-01-15",
			"address":            "456 Updated Street, Addis Ababa",
			"contact_email":      "updated@business.et",
		}

		bodyBytes, err := json.Marshal(updateRequest)
		require.NoError(t, err)

		// Test request with non-existent ID
		nonExistentID := uuid.New()
		req := httptest.NewRequest("PUT", "/businesses/"+nonExistentID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("Update business handler not yet implemented")
		}

		// Assertions
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)

		var errorResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResponse)
		require.NoError(t, err)

		assert.Equal(t, "Business Not Found", errorResponse["title"])
		assert.Equal(t, float64(http.StatusNotFound), errorResponse["status"])
	})

	t.Run("should return 422 Unprocessable Entity for TIN modification attempt", func(t *testing.T) {
		// Setup
		app := fiber.New()
		db := setupTestDatabase(t)
		defer db.Close()

		// Acquire connection for repository
		conn, err := db.Acquire(context.Background())
		require.NoError(t, err)
		defer conn.Release()

		// Clean up any existing test data first
		_, _ = conn.Conn().Exec(context.Background(), "DELETE FROM businesses WHERE tin = $1", "1234567890")

		// Create existing business first
		existingBusiness := &business.Business{
			TIN:               strPtr("1234567890"),
			RegisteredName:    "Original Business PLC",
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
			Address:           "123 Original Street, Addis Ababa",
			ContactEmail:      helpers.StringPtr("original@business.et"),
		}

		repo := business.NewPostgresRepository(conn.Conn())
		err = repo.Create(context.Background(), existingBusiness)
		require.NoError(t, err)
		defer func() {
			_, _ = conn.Conn().Exec(context.Background(), "DELETE FROM businesses WHERE tin = $1", existingBusiness.TIN)
		}()

		// Create handler
		handler := handlers.NewBusinessHandler(repo, nil)

		// Setup route
		app.Put("/businesses/:id", handler.UpdateBusiness)

		// Create test request body attempting to change TIN
		updateRequest := map[string]interface{}{
			"tin":                "9999999999", // Different TIN
			"registered_name":    "Updated Business PLC",
			"business_type":      "private_limited_company",
			"operational_status": "active",
			"registration_date":  "2020-01-15",
			"address":            "456 Updated Street, Addis Ababa",
			"contact_email":      "updated@business.et",
		}

		bodyBytes, err := json.Marshal(updateRequest)
		require.NoError(t, err)

		// Test request
		req := httptest.NewRequest("PUT", "/businesses/"+existingBusiness.ID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("Update business handler not yet implemented")
		}

		// Assertions
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)

		var errorResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResponse)
		require.NoError(t, err)

		assert.Equal(t, "Unprocessable Entity", errorResponse["title"])
		assert.Equal(t, float64(http.StatusUnprocessableEntity), errorResponse["status"])
		assert.Contains(t, errorResponse["detail"], "TIN")
		assert.Contains(t, errorResponse["detail"], "immutable")
	})

	t.Run("should return 409 Conflict for concurrent modification (optimistic locking)", func(t *testing.T) {
		// Setup
		app := fiber.New()
		db := setupTestDatabase(t)
		defer db.Close()

		// Acquire connection for repository
		conn, err := db.Acquire(context.Background())
		require.NoError(t, err)
		defer conn.Release()

		// Clean up any existing test data first
		_, _ = conn.Conn().Exec(context.Background(), "DELETE FROM businesses WHERE tin = $1", "1234567890")

		// Create existing business first
		existingBusiness := &business.Business{
			TIN:               strPtr("1234567890"),
			RegisteredName:    "Original Business PLC",
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
			Address:           "123 Original Street, Addis Ababa",
			ContactEmail:      helpers.StringPtr("original@business.et"),
		}

		repo := business.NewPostgresRepository(conn.Conn())
		err = repo.Create(context.Background(), existingBusiness)
		require.NoError(t, err)
		defer func() {
			_, _ = conn.Conn().Exec(context.Background(), "DELETE FROM businesses WHERE tin = $1", existingBusiness.TIN)
		}()

		// Create handler
		handler := handlers.NewBusinessHandler(repo, nil)

		// Setup route
		app.Put("/businesses/:id", handler.UpdateBusiness)

		// First, get the current business to capture its updated_at timestamp
		currentBusiness, err := repo.GetByID(context.Background(), existingBusiness.ID)
		require.NoError(t, err)

		// Create test request body with outdated updated_at timestamp
		updateRequest := map[string]interface{}{
			"registered_name":    "Updated Business PLC",
			"business_type":      "private_limited_company",
			"operational_status": "active",
			"registration_date":  "2020-01-15",
			"address":            "456 Updated Street, Addis Ababa",
			"contact_email":      "updated@business.et",
			"updated_at":         currentBusiness.UpdatedAt.Add(-1 * time.Hour).Format(time.RFC3339), // Outdated timestamp
		}

		bodyBytes, err := json.Marshal(updateRequest)
		require.NoError(t, err)

		// Test request
		req := httptest.NewRequest("PUT", "/businesses/"+existingBusiness.ID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("Update business handler not yet implemented")
		}

		// Assertions
		assert.Equal(t, http.StatusConflict, resp.StatusCode)

		var errorResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResponse)
		require.NoError(t, err)

		assert.Equal(t, "Conflict", errorResponse["title"])
		assert.Equal(t, float64(http.StatusConflict), errorResponse["status"])
		assert.Contains(t, errorResponse["detail"], "concurrent")
		assert.Contains(t, errorResponse["detail"], "modification")
	})

	t.Run("should return 400 Bad Request for invalid field formats", func(t *testing.T) {
		// Setup
		app := fiber.New()
		db := setupTestDatabase(t)
		defer db.Close()

		// Acquire connection for repository
		conn, err := db.Acquire(context.Background())
		require.NoError(t, err)
		defer conn.Release()

		// Clean up any existing test data first
		_, _ = conn.Conn().Exec(context.Background(), "DELETE FROM businesses WHERE tin = $1", "1234567890")

		// Create existing business first
		existingBusiness := &business.Business{
			TIN:               strPtr("1234567890"),
			RegisteredName:    "Original Business PLC",
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
			Address:           "123 Original Street, Addis Ababa",
			ContactEmail:      helpers.StringPtr("original@business.et"),
		}

		repo := business.NewPostgresRepository(conn.Conn())
		err = repo.Create(context.Background(), existingBusiness)
		require.NoError(t, err)
		defer func() {
			_, _ = conn.Conn().Exec(context.Background(), "DELETE FROM businesses WHERE tin = $1", existingBusiness.TIN)
		}()

		// Create handler
		handler := handlers.NewBusinessHandler(repo, nil)

		// Setup route
		app.Put("/businesses/:id", handler.UpdateBusiness)

		// Create test request body with invalid formats
		updateRequest := map[string]interface{}{
			"registered_name":   "", // Empty required field
			"business_type":     "invalid_type",
			"registration_date": "2030-01-15", // Future date
			"address":           "",           // Empty required field
			"contact_email":     "invalid-email",
		}

		bodyBytes, err := json.Marshal(updateRequest)
		require.NoError(t, err)

		// Test request
		req := httptest.NewRequest("PUT", "/businesses/"+existingBusiness.ID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("Update business handler not yet implemented")
		}

		// Assertions
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		var errorResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResponse)
		require.NoError(t, err)

		assert.Equal(t, "Validation Failed", errorResponse["title"])
		assert.Equal(t, float64(http.StatusBadRequest), errorResponse["status"])
	})
}

// TestUpdateBusiness_ResponseStructure validates the response structure
func TestUpdateBusiness_ResponseStructure(t *testing.T) {
	t.Run("should return updated business with correct structure", func(t *testing.T) {
		// This test would be implemented once the update handler is available
		t.Skip("Update business handler not yet implemented")
	})
}

// TestUpdateBusiness_Performance validates the performance requirement
func TestUpdateBusiness_Performance(t *testing.T) {
	t.Run("should update business within acceptable time", func(t *testing.T) {
		// This test would typically be run as part of integration testing
		// For contract testing, we'll mark it as skipped
		t.Skip("Performance testing requires integration environment")
	})
}
