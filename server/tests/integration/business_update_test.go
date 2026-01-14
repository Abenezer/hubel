package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"hubel/server/internal/api/handlers"
	"hubel/server/internal/business"
	"hubel/server/internal/database"
)

// TestBusinessUpdateJourney tests the complete user journey for business updates
// User Story 4: Update Business Information
// Acceptance Criteria:
// - Modify existing business fields and verify changes persist
// - Test TIN immutability enforcement (422 error)
// - Test concurrent modification detection (409 error)
// - Verify updates reflect in TIN lookup and search
func TestBusinessUpdateJourney(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	ctx := context.Background()

	// Start PostgreSQL test container
	pgContainer, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("hubel_test"),
		postgres.WithUsername("test"),
		postgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(200*time.Second),
		),
	)
	require.NoError(t, err, "Failed to start PostgreSQL container")
	defer func() {
		if err := pgContainer.Terminate(ctx); err != nil {
			t.Logf("Failed to terminate PostgreSQL container: %v", err)
		}
	}()

	// Get connection string
	connStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err, "Failed to get connection string")

	// Initialize database connection
	db, err := database.NewDatabase(connStr, database.Config{
		MaxOpenConns:    5,
		MaxIdleConns:    2,
		ConnMaxLifetime: 5 * time.Minute,
	})
	require.NoError(t, err, "Failed to connect to database")
	defer db.Close()

	// Run migrations to create tables
	err = database.RunMigrations(db)
	require.NoError(t, err, "Failed to run migrations")

	// Create repository and mock searcher
	repo := business.NewPostgresRepository(db)
	mockSearcher := &mockBusinessSearcher{}

	// Setup Fiber app and routes
	app := fiber.New()
	businessHandler := handlers.NewBusinessHandler(repo, mockSearcher)

	// Register the routes
	api := app.Group("/api/v1")
	api.Get("/businesses/:id", businessHandler.GetByID)
	api.Get("/businesses/tin/:tin", businessHandler.GetByTIN)
	api.Get("/businesses/search", businessHandler.SearchByName)
	api.Post("/businesses", businessHandler.CreateBusiness)
	api.Put("/businesses/:id", businessHandler.UpdateBusiness)

	// Test Case 1: Create a business to update
	t.Run("CreateBusinessForUpdate", func(t *testing.T) {
		// Create request body with valid business data
		requestBody := map[string]interface{}{
			"tin":                "5857311295",
			"registered_name":    "Hubel Business Solutions PLC",
			"trade_name":         "Hubel Biz",
			"business_type":      "private_limited_company",
			"operational_status": "active",
			"registration_date":  "2020-06-15",
			"address":            "Bole Road, Addis Ababa, Ethiopia",
			"contact_phone":      "+251911234567",
			"contact_email":      "contact@hubel.et",
		}

		bodyBytes, err := json.Marshal(requestBody)
		require.NoError(t, err, "Failed to marshal request body")

		req := httptest.NewRequest(http.MethodPost, "/api/v1/businesses", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")

		start := time.Now()
		resp, err := app.Test(req, 1000) // 1 second timeout
		duration := time.Since(start)

		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusCreated, resp.StatusCode, "Expected 201 Created")
		assert.Less(t, duration.Milliseconds(), int64(500), "Registration should complete within 500ms")

		// Parse response body
		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")

		// The API returns data wrapped in a "data" field
		data, ok := response["data"].(map[string]interface{})
		require.True(t, ok, "Response should contain data field")

		// Verify response contains expected business data
		assert.NotEmpty(t, data["id"], "ID should be assigned")
		assert.Equal(t, "5857311295", data["tin"])
		assert.Equal(t, "Hubel Business Solutions PLC", data["registered_name"])

		t.Logf("✓ Business created for update testing in %dms", duration.Milliseconds())
	})

	// Test Case 2: Successful business update
	t.Run("SuccessfulBusinessUpdate", func(t *testing.T) {
		// First, get the business ID by TIN
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/tin/5857311295", nil)
		resp, err := app.Test(req, 200)
		require.NoError(t, err, "TIN lookup request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "TIN lookup should succeed")

		var lookupResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&lookupResponse)
		require.NoError(t, err, "Failed to decode lookup response")

		data, ok := lookupResponse["data"].(map[string]interface{})
		require.True(t, ok, "Lookup response should contain data field")

		businessIDStr, ok := data["id"].(string)
		require.True(t, ok, "Business ID should be a string")
		businessID, err := uuid.Parse(businessIDStr)
		require.NoError(t, err, "Failed to parse business ID")

		// Create update request body
		updateRequest := map[string]interface{}{
			"registered_name":    "Hubel Business Solutions Updated PLC",
			"trade_name":         "Hubel Biz Updated",
			"business_type":      "private_limited_company",
			"operational_status": "active",
			"registration_date":  "2020-06-15",
			"address":            "Bole Road, Updated Address, Addis Ababa, Ethiopia",
			"contact_phone":      "+251922345678",
			"contact_email":      "updated@hubel.et",
		}

		bodyBytes, err := json.Marshal(updateRequest)
		require.NoError(t, err, "Failed to marshal update request body")

		req = httptest.NewRequest(http.MethodPut, "/api/v1/businesses/"+businessID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")

		start := time.Now()
		resp, err = app.Test(req, 1000) // 1 second timeout
		duration := time.Since(start)

		require.NoError(t, err, "Update request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Expected 200 OK")
		assert.Less(t, duration.Milliseconds(), int64(500), "Update should complete within 500ms")

		// Parse response body
		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")

		// The API returns data wrapped in a "data" field
		updatedData, ok := response["data"].(map[string]interface{})
		require.True(t, ok, "Response should contain data field")

		// Verify updated business data
		assert.Equal(t, businessID.String(), updatedData["id"].(string))
		assert.Equal(t, "5857311295", updatedData["tin"]) // TIN should remain unchanged
		assert.Equal(t, "Hubel Business Solutions Updated PLC", updatedData["registered_name"])
		assert.Equal(t, "Hubel Biz Updated", updatedData["trade_name"])
		assert.Equal(t, "private_limited_company", updatedData["business_type"])
		assert.Equal(t, "Bole Road, Updated Address, Addis Ababa, Ethiopia", updatedData["address"])
		assert.Equal(t, "+251922345678", updatedData["contact_phone"])
		assert.Equal(t, "updated@hubel.et", updatedData["contact_email"])

		t.Logf("✓ Business update completed in %dms", duration.Milliseconds())
	})

	// Test Case 3: Verify updated business can be retrieved by TIN
	t.Run("UpdatedBusinessRetrievableByTIN", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/tin/5857311295", nil)

		start := time.Now()
		resp, err := app.Test(req, 200)
		duration := time.Since(start)

		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Expected 200 OK")
		assert.Less(t, duration.Milliseconds(), int64(100), "TIN lookup should be under 100ms")

		// Parse response body
		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")

		data, ok := response["data"].(map[string]interface{})
		require.True(t, ok, "Response should contain data field")

		// Verify the retrieved business has the updated information
		assert.Equal(t, "5857311295", data["tin"])
		assert.Equal(t, "Hubel Business Solutions Updated PLC", data["registered_name"])
		assert.Equal(t, "Hubel Biz Updated", data["trade_name"])
		assert.Equal(t, "private_limited_company", data["business_type"])

		t.Logf("✓ TIN lookup for updated business completed in %dms", duration.Milliseconds())
	})

	// Test Case 4: TIN immutability enforcement
	t.Run("TINImmutabilityEnforcement", func(t *testing.T) {
		// First, get the business ID by TIN
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/tin/5857311295", nil)
		resp, err := app.Test(req, 200)
		require.NoError(t, err, "TIN lookup request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "TIN lookup should succeed")

		var lookupResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&lookupResponse)
		require.NoError(t, err, "Failed to decode lookup response")

		data, ok := lookupResponse["data"].(map[string]interface{})
		require.True(t, ok, "Lookup response should contain data field")

		businessIDStr, ok := data["id"].(string)
		require.True(t, ok, "Business ID should be a string")
		businessID, err := uuid.Parse(businessIDStr)
		require.NoError(t, err, "Failed to parse business ID")

		// Try to update with a different TIN
		updateRequest := map[string]interface{}{
			"tin":                "9999999999", // Different TIN
			"registered_name":    "Attempted TIN Change",
			"business_type":      "private_limited_company",
			"operational_status": "active",
			"registration_date":  "2020-06-15",
			"address":            "Bole Road, Addis Ababa, Ethiopia",
			"contact_email":      "contact@hubel.et",
		}

		bodyBytes, err := json.Marshal(updateRequest)
		require.NoError(t, err, "Failed to marshal update request body")

		req = httptest.NewRequest(http.MethodPut, "/api/v1/businesses/"+businessID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")

		resp, err = app.Test(req, 1000)
		require.NoError(t, err, "Request failed")

		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, "Expected 422 Unprocessable Entity for TIN change attempt")

		// Verify error response
		var errorResp map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResp)
		require.NoError(t, err, "Failed to decode error response")

		assert.Equal(t, "Unprocessable Entity", errorResp["title"])
		assert.Equal(t, float64(http.StatusUnprocessableEntity), errorResp["status"])
		assert.Contains(t, errorResp["detail"], "TIN")
		assert.Contains(t, errorResp["detail"], "immutable")
	})

	// Test Case 5: Concurrent modification detection (optimistic locking)
	t.Run("ConcurrentModificationDetection", func(t *testing.T) {
		// First, get the business ID by TIN
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/tin/5857311295", nil)
		resp, err := app.Test(req, 200)
		require.NoError(t, err, "TIN lookup request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "TIN lookup should succeed")

		var lookupResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&lookupResponse)
		require.NoError(t, err, "Failed to decode lookup response")

		data, ok := lookupResponse["data"].(map[string]interface{})
		require.True(t, ok, "Lookup response should contain data field")

		businessIDStr, ok := data["id"].(string)
		require.True(t, ok, "Business ID should be a string")
		businessID, err := uuid.Parse(businessIDStr)
		require.NoError(t, err, "Failed to parse business ID")

		// Get the current updated_at timestamp
		updatedAtStr, ok := data["updated_at"].(string)
		require.True(t, ok, "Updated at should be a string")
		updatedAt, err := time.Parse(time.RFC3339, updatedAtStr)
		require.NoError(t, err, "Failed to parse updated_at")

		// First, make a legitimate update to change the timestamp
		updateRequest := map[string]interface{}{
			"registered_name":    "Intermediate Update",
			"business_type":      "private_limited_company",
			"operational_status": "active",
			"registration_date":  "2020-06-15",
			"address":            "Bole Road, Addis Ababa, Ethiopia",
			"contact_email":      "contact@hubel.et",
		}

		bodyBytes, err := json.Marshal(updateRequest)
		require.NoError(t, err, "Failed to marshal update request body")

		req = httptest.NewRequest(http.MethodPut, "/api/v1/businesses/"+businessID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")

		resp, err = app.Test(req, 1000)
		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "First update should succeed")

		// Now try to update with the old timestamp (simulating concurrent modification)
		conflictUpdateRequest := map[string]interface{}{
			"registered_name":    "Conflict Update Attempt",
			"business_type":      "private_limited_company",
			"operational_status": "active",
			"registration_date":  "2020-06-15",
			"address":            "Bole Road, Addis Ababa, Ethiopia",
			"contact_email":      "contact@hubel.et",
			"updated_at":         updatedAt.Add(-10 * time.Second).Format(time.RFC3339), // Clearly old timestamp
		}

		bodyBytes, err = json.Marshal(conflictUpdateRequest)
		require.NoError(t, err, "Failed to marshal conflict update request body")

		req = httptest.NewRequest(http.MethodPut, "/api/v1/businesses/"+businessID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")

		resp, err = app.Test(req, 1000)
		require.NoError(t, err, "Request failed")

		assert.Equal(t, http.StatusConflict, resp.StatusCode, "Expected 409 Conflict for concurrent modification")

		// Verify error response
		var errorResp map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResp)
		require.NoError(t, err, "Failed to decode error response")

		assert.Equal(t, "Conflict", errorResp["title"])
		assert.Equal(t, float64(http.StatusConflict), errorResp["status"])
		assert.Contains(t, errorResp["detail"], "concurrent")
		assert.Contains(t, errorResp["detail"], "modification")
	})

	// Test Case 6: Field validation errors for updates
	t.Run("FieldValidationErrorsForUpdates", func(t *testing.T) {
		// First, get the business ID by TIN
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/tin/5857311295", nil)
		resp, err := app.Test(req, 200)
		require.NoError(t, err, "TIN lookup request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "TIN lookup should succeed")

		var lookupResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&lookupResponse)
		require.NoError(t, err, "Failed to decode lookup response")

		data, ok := lookupResponse["data"].(map[string]interface{})
		require.True(t, ok, "Lookup response should contain data field")

		businessIDStr, ok := data["id"].(string)
		require.True(t, ok, "Business ID should be a string")
		businessID, err := uuid.Parse(businessIDStr)
		require.NoError(t, err, "Failed to parse business ID")

		// Test various validation scenarios
		invalidRequests := []struct {
			name         string
			requestBody  map[string]interface{}
			expectedCode int
		}{
			{
				name: "EmptyRequiredFields",
				requestBody: map[string]interface{}{
					"registered_name": "",
					"address":         "",
				},
				expectedCode: http.StatusBadRequest,
			},
			{
				name: "InvalidBusinessType",
				requestBody: map[string]interface{}{
					"registered_name":    "Test Business",
					"business_type":      "invalid_type",
					"operational_status": "active",
					"registration_date":  "2020-01-15",
					"address":            "Test Address",
					"contact_email":      "test@example.com",
				},
				expectedCode: http.StatusBadRequest,
			},
			{
				name: "FutureRegistrationDate",
				requestBody: map[string]interface{}{
					"registered_name":   "Test Business",
					"business_type":     "private_limited_company",
					"registration_date": "2030-01-15", // Future date
					"address":           "Test Address",
					"contact_email":     "test@example.com",
				},
				expectedCode: http.StatusBadRequest,
			},
			{
				name: "InvalidEmailFormat",
				requestBody: map[string]interface{}{
					"registered_name":   "Test Business",
					"business_type":     "private_limited_company",
					"registration_date": "2020-01-15",
					"address":           "Test Address",
					"contact_email":     "invalid-email",
				},
				expectedCode: http.StatusBadRequest,
			},
		}

		for _, testCase := range invalidRequests {
			t.Run(testCase.name, func(t *testing.T) {
				bodyBytes, err := json.Marshal(testCase.requestBody)
				require.NoError(t, err, "Failed to marshal request body")

				req := httptest.NewRequest(http.MethodPut, "/api/v1/businesses/"+businessID.String(), bytes.NewReader(bodyBytes))
				req.Header.Set("Content-Type", "application/json")

				resp, err := app.Test(req, 1000)
				require.NoError(t, err, "Request failed")

				assert.Equal(t, testCase.expectedCode, resp.StatusCode, fmt.Sprintf("Expected %d for %s", testCase.expectedCode, testCase.name))

				// For validation errors, verify RFC 7807 structure
				if testCase.expectedCode == http.StatusBadRequest {
					var errorResp map[string]interface{}
					err = json.NewDecoder(resp.Body).Decode(&errorResp)
					require.NoError(t, err, "Failed to decode error response")

					assert.NotEmpty(t, errorResp["title"], "Error title should be present")
					assert.NotEmpty(t, errorResp["detail"], "Error detail should be present")
					assert.Equal(t, float64(http.StatusBadRequest), errorResp["status"], "Status code should match")
				}
			})
		}
	})

	// Test Case 7: Non-existent business update
	t.Run("NonExistentBusinessUpdate", func(t *testing.T) {
		nonExistentID := uuid.New()

		// Create update request body
		updateRequest := map[string]interface{}{
			"registered_name":    "Updated Business PLC",
			"business_type":      "private_limited_company",
			"operational_status": "active",
			"registration_date":  "2020-01-15",
			"address":            "456 Updated Street, Addis Ababa",
			"contact_email":      "updated@business.et",
		}

		bodyBytes, err := json.Marshal(updateRequest)
		require.NoError(t, err, "Failed to marshal update request body")

		req := httptest.NewRequest(http.MethodPut, "/api/v1/businesses/"+nonExistentID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")

		resp, err := app.Test(req, 1000)
		require.NoError(t, err, "Request failed")

		assert.Equal(t, http.StatusNotFound, resp.StatusCode, "Expected 404 Not Found for non-existent business")

		// Verify error response
		var errorResp map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResp)
		require.NoError(t, err, "Failed to decode error response")

		assert.Equal(t, "Business Not Found", errorResp["title"])
		assert.Equal(t, float64(http.StatusNotFound), errorResp["status"])
	})
}
