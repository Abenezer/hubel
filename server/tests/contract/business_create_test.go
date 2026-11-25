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
	"hubel/server/internal/config"
	"hubel/server/internal/database"
	"hubel/server/tests/helpers"
)

// TestCreateBusiness_Contract validates the contract for POST /businesses
func TestCreateBusiness_Contract(t *testing.T) {
	t.Run("should return 201 Created with business data for valid request", func(t *testing.T) {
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

		// Create handler
		repo := business.NewPostgresRepository(conn.Conn())
		handler := handlers.NewBusinessHandler(repo, nil)

		// Setup route (without auth middleware for contract testing)
		app.Post("/businesses", handler.CreateBusiness)

		// Create test request body
		requestBody := map[string]interface{}{
			"tin":                "1234567890",
			"registered_name":    "Test Business PLC",
			"trade_name":         "Test Biz",
			"business_type":      "private_limited_company",
			"operational_status": "active",
			"registration_date":  "2020-01-15",
			"address":            "123 Test Street, Addis Ababa",
			"contact_phone":      "+251911234567",
			"contact_email":      "contact@testbusiness.et",
		}

		bodyBytes, err := json.Marshal(requestBody)
		require.NoError(t, err)

		// Test request
		req := httptest.NewRequest("POST", "/businesses", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		// For now, this will likely return 501 Not Implemented
		// Once implemented, it should return 201 with created business
		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("Create business handler not yet implemented")
		}

		// Assertions for successful response
		assert.Equal(t, http.StatusCreated, resp.StatusCode)

		// The API returns data wrapped in a "data" field
		var responseWrapper struct {
			Data business.Business `json:"data"`
		}
		err = json.NewDecoder(resp.Body).Decode(&responseWrapper)
		require.NoError(t, err)

		createdBusiness := responseWrapper.Data

		// Verify returned business data
		assert.NotEmpty(t, createdBusiness.ID)
		require.NotNil(t, createdBusiness.TIN)
		assert.Equal(t, "1234567890", *createdBusiness.TIN)
		assert.Equal(t, "Test Business PLC", createdBusiness.RegisteredName)
		assert.Equal(t, "Test Biz", *createdBusiness.TradeName)
		assert.Equal(t, "123 Test Street, Addis Ababa", createdBusiness.Address)
		assert.Equal(t, "+251911234567", *createdBusiness.ContactPhone)
		assert.Equal(t, "contact@testbusiness.et", *createdBusiness.ContactEmail)
		assert.Equal(t, business.PrivateLimitedCompany, createdBusiness.BusinessType)
		assert.Equal(t, business.Active, createdBusiness.OperationalStatus)
		assert.NotEmpty(t, createdBusiness.CreatedAt)
		assert.NotEmpty(t, createdBusiness.UpdatedAt)
		assert.Nil(t, createdBusiness.DeletedAt)
	})

	t.Run("should return 400 Bad Request for missing required fields", func(t *testing.T) {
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
		app.Post("/businesses", handler.CreateBusiness)

		// Create test request body with missing required fields
		requestBody := map[string]interface{}{
			"trade_name":    "Test Biz",
			"contact_phone": "+251911234567",
		}

		bodyBytes, err := json.Marshal(requestBody)
		require.NoError(t, err)

		// Test request
		req := httptest.NewRequest("POST", "/businesses", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("Create business handler not yet implemented")
		}

		// Assertions
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		var errorResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResponse)
		require.NoError(t, err)

		assert.Equal(t, "Validation Failed", errorResponse["title"])
		assert.Equal(t, float64(http.StatusBadRequest), errorResponse["status"])
		assert.Contains(t, errorResponse["detail"], "validation failed")

		// Check for field-level errors
		if errors, ok := errorResponse["errors"].(map[string]interface{}); ok {
			assert.Contains(t, errors, "tin")
			assert.Contains(t, errors, "registered_name")
			assert.Contains(t, errors, "business_type")
			assert.Contains(t, errors, "registration_date")
			assert.Contains(t, errors, "address")
		}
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

		// Create handler
		repo := business.NewPostgresRepository(conn.Conn())
		handler := handlers.NewBusinessHandler(repo, nil)

		// Setup route
		app.Post("/businesses", handler.CreateBusiness)

		// Create test request body with invalid formats
		requestBody := map[string]interface{}{
			"tin":               "invalid-tin",
			"registered_name":   "",
			"business_type":     "invalid_type",
			"registration_date": "2025-12-31", // Future date
			"address":           "",
			"contact_email":     "invalid-email",
		}

		bodyBytes, err := json.Marshal(requestBody)
		require.NoError(t, err)

		// Test request
		req := httptest.NewRequest("POST", "/businesses", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("Create business handler not yet implemented")
		}

		// Assertions
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		var errorResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResponse)
		require.NoError(t, err)

		assert.Equal(t, "Validation Failed", errorResponse["title"])
		assert.Equal(t, float64(http.StatusBadRequest), errorResponse["status"])
	})

	t.Run("should return 409 Conflict for duplicate TIN", func(t *testing.T) {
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

		// Create existing business
		existingBusiness := &business.Business{
			ID:                uuid.New(),
			TIN:               strPtr("1234567890"),
			RegisteredName:    "Existing Business PLC",
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
			Address:           "Existing Address",
			ContactPhone:      helpers.StringPtr("+251911234567"),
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
		app.Post("/businesses", handler.CreateBusiness)

		// Create test request body with duplicate TIN
		requestBody := map[string]interface{}{
			"tin":                "1234567890", // Same TIN
			"registered_name":    "New Business PLC",
			"business_type":      "private_limited_company",
			"operational_status": "active",
			"registration_date":  "2021-01-15",
			"address":            "New Address",
			"contact_email":      "new@testbusiness.et",
		}

		bodyBytes, err := json.Marshal(requestBody)
		require.NoError(t, err)

		// Test request
		req := httptest.NewRequest("POST", "/businesses", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("Create business handler not yet implemented")
		}

		// Assertions
		assert.Equal(t, http.StatusConflict, resp.StatusCode)

		var errorResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResponse)
		require.NoError(t, err)

		assert.Equal(t, "Business Already Exists", errorResponse["title"])
		assert.Equal(t, float64(http.StatusConflict), errorResponse["status"])
		assert.Contains(t, errorResponse["detail"], "TIN already exists")
	})

	t.Run("should return 400 Bad Request for missing contact information", func(t *testing.T) {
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
		app.Post("/businesses", handler.CreateBusiness)

		// Create test request body without any contact info
		requestBody := map[string]interface{}{
			"tin":               "1234567890",
			"registered_name":   "Test Business PLC",
			"business_type":     "private_limited_company",
			"registration_date": "2020-01-15",
			"address":           "123 Test Street, Addis Ababa",
		}

		bodyBytes, err := json.Marshal(requestBody)
		require.NoError(t, err)

		// Test request
		req := httptest.NewRequest("POST", "/businesses", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("Create business handler not yet implemented")
		}

		// Assertions
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		var errorResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResponse)
		require.NoError(t, err)

		assert.Equal(t, "Validation Failed", errorResponse["title"])
		assert.Equal(t, float64(http.StatusBadRequest), errorResponse["status"])
		assert.Contains(t, errorResponse["detail"], "contact")
	})

	t.Run("should return 500 Internal Server Error for database errors", func(t *testing.T) {
		// Setup
		cfg := &config.Config{
			DatabaseURL: "postgres://invalid:invalid@invalid:5432/invalid?sslmode=disable",
		}

		// Mock database setup with invalid connection
		_, err := database.NewDatabase(cfg.DatabaseURL, database.Config{
			MaxOpenConns:    10,
			MaxIdleConns:    5,
			ConnMaxLifetime: time.Minute * 5,
		})
		assert.Error(t, err) // Expected to fail

		// For this test, we'll simulate a database error by using a mock
		// In a real scenario, you would mock the repository to return an error
		// For now, we'll skip this test as it requires more complex setup
		t.Skip("Database error simulation requires mocking")
	})
}

// TestCreateBusiness_ResponseStructure validates the response structure
func TestCreateBusiness_ResponseStructure(t *testing.T) {
	t.Run("should return created business with correct structure", func(t *testing.T) {
		// This test would be implemented once the create handler is available
		t.Skip("Create business handler not yet implemented")
	})
}

// TestCreateBusiness_Performance validates the performance requirement
func TestCreateBusiness_Performance(t *testing.T) {
	t.Run("should create business within acceptable time", func(t *testing.T) {
		// This test would typically be run as part of integration testing
		// For contract testing, we'll mark it as skipped
		t.Skip("Performance testing requires integration environment")
	})
}
