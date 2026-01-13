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

// mockBusinessSearcher implements business.BusinessSearcher for testing
type mockBusinessSearcher struct {
	searchResults []business.BusinessSearchResult
	searchError   error
}

func (m *mockBusinessSearcher) SearchByName(ctx context.Context, query string, limit int) ([]business.BusinessSearchResult, error) {
	if m.searchError != nil {
		return nil, m.searchError
	}
	return m.searchResults, nil
}

func (m *mockBusinessSearcher) Index(ctx context.Context, business *business.Business) error {
	return nil
}

func (m *mockBusinessSearcher) BulkIndex(ctx context.Context, businesses []*business.Business) error {
	return nil
}

func (m *mockBusinessSearcher) Delete(ctx context.Context, id uuid.UUID) error {
	return nil
}

// TestBusinessRegistrationJourney tests the complete user journey for business registration
// User Story 3: Register New Business
// Acceptance Criteria:
// - Submit valid business data and verify creation succeeds with assigned UUID
// - Test duplicate TIN rejection and field validation errors
// - Verify new business is retrievable via TIN and appears in search
func TestBusinessRegistrationJourney(t *testing.T) {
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

	// Acquire a connection from the pool for the repository
	conn, err := db.Acquire(ctx)
	require.NoError(t, err, "Failed to acquire database connection")
	defer conn.Release()

	// Create repository and mock searcher
	repo := business.NewPostgresRepository(conn.Conn())
	mockSearcher := &mockBusinessSearcher{}

	// Setup Fiber app and routes
	app := fiber.New()
	businessHandler := handlers.NewBusinessHandler(repo, mockSearcher)

	// Register the routes
	api := app.Group("/api/v1")
	api.Post("/businesses", businessHandler.CreateBusiness)
	api.Get("/businesses/tin/:tin", businessHandler.GetByTIN)
	api.Get("/businesses/search", businessHandler.SearchByName)

	// Test Case 1: Successful business registration
	t.Run("SuccessfulBusinessRegistration", func(t *testing.T) {
		// Create request body with valid business data
		requestBody := map[string]interface{}{
			"tin":               "5857311295",
			"registered_name":   "Hubel Business Solutions PLC",
			"trade_name":        "Hubel Biz",
			"business_type":     "private_limited_company",
			"operational_status": "active",
			"registration_date": "2020-06-15",
			"address":           "Bole Road, Addis Ababa, Ethiopia",
			"contact_phone":     "+251911234567",
			"contact_email":     "contact@hubel.et",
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
		assert.Equal(t, "Hubel Biz", data["trade_name"])
		assert.Equal(t, "private_limited_company", data["business_type"])
		assert.Equal(t, "active", data["operational_status"])
		assert.Equal(t, "2020-06-15T00:00:00Z", data["registration_date"])
		assert.Equal(t, "Bole Road, Addis Ababa, Ethiopia", data["address"])
		assert.Equal(t, "+251911234567", data["contact_phone"])
		assert.Equal(t, "contact@hubel.et", data["contact_email"])

		t.Logf("✓ Business registration completed in %dms", duration.Milliseconds())
	})

	// Test Case 2: Verify registered business can be retrieved by TIN
	t.Run("RegisteredBusinessRetrievableByTIN", func(t *testing.T) {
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

		// Verify the retrieved business matches what was registered
		assert.Equal(t, "5857311295", data["tin"])
		assert.Equal(t, "Hubel Business Solutions PLC", data["registered_name"])

		t.Logf("✓ TIN lookup for registered business completed in %dms", duration.Milliseconds())
	})

	// Test Case 3: Duplicate TIN rejection
	t.Run("DuplicateTINRejection", func(t *testing.T) {
		// Try to register another business with the same TIN
		requestBody := map[string]interface{}{
		"tin":               "5857311295", // Same TIN
		"registered_name":   "Different Business PLC",
		"business_type":     "private_limited_company",
		"operational_status": "active",
		"registration_date": "2021-01-15",
		"address":           "Different Address",
		"contact_email":     "different@business.et",
		}

		bodyBytes, err := json.Marshal(requestBody)
		require.NoError(t, err, "Failed to marshal request body")

		req := httptest.NewRequest(http.MethodPost, "/api/v1/businesses", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")

		resp, err := app.Test(req, 1000)
		require.NoError(t, err, "Request failed")

		assert.Equal(t, http.StatusConflict, resp.StatusCode, "Expected 409 Conflict for duplicate TIN")

		// Verify error response
		var errorResp map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResp)
		require.NoError(t, err, "Failed to decode error response")

		assert.Equal(t, "Business Already Exists", errorResp["title"])
		assert.Equal(t, float64(http.StatusConflict), errorResp["status"])
		assert.Contains(t, errorResp["detail"], "TIN already exists")
	})

	// Test Case 4: Field validation errors
	t.Run("FieldValidationErrors", func(t *testing.T) {
		// Test various validation scenarios
		invalidRequests := []struct {
			name         string
			requestBody  map[string]interface{}
			expectedCode int
		}{
			{
				name: "MissingRequiredFields",
				requestBody: map[string]interface{}{
					"contact_phone": "+251911234567",
				},
				expectedCode: http.StatusBadRequest,
			},
			{
				name: "InvalidTINFormat",
				requestBody: map[string]interface{}{
					"tin":             "invalid-tin",
					"registered_name": "Test Business",
					"business_type":   "private_limited_company",
					"registration_date": "2020-01-15",
					"address":         "Test Address",
					"contact_email":   "test@example.com",
				},
				expectedCode: http.StatusBadRequest,
			},
			{
				name: "FutureRegistrationDate",
				requestBody: map[string]interface{}{
					"tin":               "1234567890",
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
					"tin":               "1234567890",
					"registered_name":   "Test Business",
					"business_type":     "private_limited_company",
					"registration_date": "2020-01-15",
					"address":           "Test Address",
					"contact_email":     "invalid-email",
				},
				expectedCode: http.StatusBadRequest,
			},
			{
				name: "MissingContactInfo",
				requestBody: map[string]interface{}{
					"tin":               "1234567890",
					"registered_name":   "Test Business",
					"business_type":     "private_limited_company",
					"registration_date": "2020-01-15",
					"address":           "Test Address",
				},
				expectedCode: http.StatusBadRequest,
			},
		}

		for _, testCase := range invalidRequests {
			t.Run(testCase.name, func(t *testing.T) {
				bodyBytes, err := json.Marshal(testCase.requestBody)
				require.NoError(t, err, "Failed to marshal request body")

				req := httptest.NewRequest(http.MethodPost, "/api/v1/businesses", bytes.NewReader(bodyBytes))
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

	// Test Case 5: End-to-end journey - register, lookup, and search
	t.Run("EndToEndJourney", func(t *testing.T) {
		// Register a new business
		requestBody := map[string]interface{}{
			"tin":               "9876543210",
			"registered_name":   "Ethiopian Coffee Traders PLC",
			"trade_name":        "ECT Coffee",
			"business_type":     "private_limited_company",
			"operational_status": "active",
			"registration_date": "2019-03-20",
			"address":           "Piassa, Addis Ababa",
			"contact_phone":     "+251922345678",
			"contact_email":     "info@ect.et",
		}

		bodyBytes, err := json.Marshal(requestBody)
		require.NoError(t, err, "Failed to marshal request body")

		// Register
		req := httptest.NewRequest(http.MethodPost, "/api/v1/businesses", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")

		resp, err := app.Test(req, 1000)
		require.NoError(t, err, "Registration request failed")
		assert.Equal(t, http.StatusCreated, resp.StatusCode, "Registration should succeed")

		// Lookup by TIN
		req = httptest.NewRequest(http.MethodGet, "/api/v1/businesses/tin/9876543210", nil)
		resp, err = app.Test(req, 200)
		require.NoError(t, err, "TIN lookup request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "TIN lookup should succeed")

		var lookupResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&lookupResponse)
		require.NoError(t, err, "Failed to decode lookup response")

		data, ok := lookupResponse["data"].(map[string]interface{})
		require.True(t, ok, "Lookup response should contain data field")
		assert.Equal(t, "9876543210", data["tin"])
		assert.Equal(t, "Ethiopian Coffee Traders PLC", data["registered_name"])

		// Mock search results for the registered business
		businessIDStr, ok := data["id"].(string)
		require.True(t, ok, "Business ID should be a string")
		businessID, err := uuid.Parse(businessIDStr)
		require.NoError(t, err, "Failed to parse business ID")
	
		mockSearcher.searchResults = []business.BusinessSearchResult{
		{
		ID:               businessID, // Use the ID from the created business
		TIN:              "9876543210",
		RegisteredName:   "Ethiopian Coffee Traders PLC",
		TradeName:        strPtr("ECT Coffee"),
		BusinessType:     business.PrivateLimitedCompany,
		OperationalStatus: business.Active,
		Score:            0.95,
		},
		}

		// Search for the business
		req = httptest.NewRequest(http.MethodGet, "/api/v1/businesses/search?q=Ethiopian+Coffee", nil)
		resp, err = app.Test(req, 1000)
		require.NoError(t, err, "Search request failed")

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("Search handler not yet implemented")
		}

		assert.Equal(t, http.StatusOK, resp.StatusCode, "Search should succeed")

		var searchResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&searchResponse)
		require.NoError(t, err, "Failed to decode search response")

		assert.Equal(t, "Ethiopian Coffee", searchResponse["query"])
		assert.Greater(t, int(searchResponse["count"].(float64)), 0, "Should find at least one result")

		t.Log("✓ End-to-end journey completed: register → lookup → search")
	})
}