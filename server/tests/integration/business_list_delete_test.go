package integration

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
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"hubel/server/internal/api/handlers"
	"hubel/server/internal/business"
	"hubel/server/internal/database"
	"hubel/server/tests/helpers"
)

// mockBusinessSearcherListDelete implements business.BusinessSearcher for testing
type mockBusinessSearcherListDelete struct {
	searchResults []business.BusinessSearchResult
	searchError   error
	deleteError   error
}

func (m *mockBusinessSearcherListDelete) SearchByName(ctx context.Context, query string, limit int) ([]business.BusinessSearchResult, error) {
	if m.searchError != nil {
		return nil, m.searchError
	}
	return m.searchResults, nil
}

func (m *mockBusinessSearcherListDelete) Index(ctx context.Context, business *business.Business) error {
	return nil
}

func (m *mockBusinessSearcherListDelete) BulkIndex(ctx context.Context, businesses []*business.Business) error {
	return nil
}

func (m *mockBusinessSearcherListDelete) Delete(ctx context.Context, id uuid.UUID) error {
	return m.deleteError
}

// TestBusinessListDeleteJourney tests the complete user journey for business listing and soft deletion
// User Story: Business Listing & Soft Delete
// Acceptance Criteria:
// - List businesses with pagination and filtering
// - Soft delete businesses and verify they are removed from lists
// - Verify deleted businesses are not retrievable by ID
// - Test idempotent delete operations
func TestBusinessListDeleteJourney(t *testing.T) {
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
	mockSearcher := &mockBusinessSearcherListDelete{}

	// Setup Fiber app and routes
	app := fiber.New()
	businessHandler := handlers.NewBusinessHandler(repo, mockSearcher)

	// Register the routes
	api := app.Group("/api/v1")
	api.Get("/businesses", businessHandler.ListBusinesses)
	api.Get("/businesses/:id", businessHandler.GetByID)
	api.Delete("/businesses/:id", businessHandler.DeleteBusiness)

	// Create test businesses with different statuses
	testBusinesses := []*business.Business{
		{
			ID:                uuid.New(),
			TIN:               strPtr("1111111111"),
			RegisteredName:    "Active Business One PLC",
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
			Address:           "123 Active Street, Addis Ababa",
			ContactPhone:      helpers.StringPtr("+251911111111"),
		},
		{
			ID:                uuid.New(),
			TIN:               strPtr("2222222222"),
			RegisteredName:    "Active Business Two PLC",
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  timePtr(time.Date(2020, 2, 15, 0, 0, 0, 0, time.UTC)),
			Address:           "456 Active Avenue, Addis Ababa",
			ContactPhone:      helpers.StringPtr("+251922222222"),
		},
		{
			ID:                uuid.New(),
			TIN:               strPtr("3333333333"),
			RegisteredName:    "Inactive Business PLC",
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Inactive,
			RegistrationDate:  timePtr(time.Date(2020, 3, 15, 0, 0, 0, 0, time.UTC)),
			Address:           "789 Inactive Road, Addis Ababa",
			ContactPhone:      helpers.StringPtr("+251933333333"),
		},
		{
			ID:                uuid.New(),
			TIN:               strPtr("4444444444"),
			RegisteredName:    "Suspended Business PLC",
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Suspended,
			RegistrationDate:  timePtr(time.Date(2020, 4, 15, 0, 0, 0, 0, time.UTC)),
			Address:           "101 Suspended Blvd, Addis Ababa",
			ContactPhone:      helpers.StringPtr("+251944444444"),
		},
	}

	// Insert test businesses
	for _, b := range testBusinesses {
		err := repo.Create(ctx, b)
		require.NoError(t, err, "Failed to create test business")
	}

	// Test Case 1: List all businesses (default pagination)
	t.Run("ListAllBusinesses", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses", nil)

		start := time.Now()
		resp, err := app.Test(req, 200)
		duration := time.Since(start)

		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Expected 200 OK")
		assert.Less(t, duration.Milliseconds(), int64(200), "List should complete within 200ms")

		// Parse response body
		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")

		data, ok := response["data"].([]interface{})
		require.True(t, ok, "Response should contain data array")

		total, ok := response["total"].(float64)
		require.True(t, ok, "Response should contain total count")

		assert.Equal(t, float64(4), total, "Should return all 4 businesses")
		assert.Len(t, data, 4, "Should return all businesses in data array")

		t.Logf("✓ Listed all businesses in %dms", duration.Milliseconds())
	})

	// Test Case 2: List businesses with pagination
	t.Run("ListBusinessesWithPagination", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses?offset=1&limit=2", nil)

		resp, err := app.Test(req, 200)
		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Expected 200 OK")

		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")

		data, ok := response["data"].([]interface{})
		require.True(t, ok, "Response should contain data array")

		total, ok := response["total"].(float64)
		require.True(t, ok, "Response should contain total count")

		offset, ok := response["offset"].(float64)
		require.True(t, ok, "Response should contain offset")

		limit, ok := response["limit"].(float64)
		require.True(t, ok, "Response should contain limit")

		assert.Equal(t, float64(4), total, "Total should be 4")
		assert.Equal(t, float64(1), offset, "Offset should be 1")
		assert.Equal(t, float64(2), limit, "Limit should be 2")
		assert.Len(t, data, 2, "Should return 2 businesses")
	})

	// Test Case 3: List businesses with status filter
	t.Run("ListBusinessesWithStatusFilter", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses?operational_status=active", nil)

		resp, err := app.Test(req, 200)
		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Expected 200 OK")

		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")

		data, ok := response["data"].([]interface{})
		require.True(t, ok, "Response should contain data array")

		total, ok := response["total"].(float64)
		require.True(t, ok, "Response should contain total count")

		assert.Equal(t, float64(2), total, "Should return 2 active businesses")
		assert.Len(t, data, 2, "Should return 2 businesses in data array")

		// Verify all returned businesses are active
		for _, item := range data {
			businessData, ok := item.(map[string]interface{})
			require.True(t, ok, "Each item should be a business object")
			assert.Equal(t, "active", businessData["operational_status"])
		}
	})

	// Test Case 4: Soft delete a business
	t.Run("SoftDeleteBusiness", func(t *testing.T) {
		businessToDelete := testBusinesses[0] // Active Business One

		req := httptest.NewRequest(http.MethodDelete, "/api/v1/businesses/"+businessToDelete.ID.String(), nil)
		req.Header.Set("Authorization", "Bearer test-api-key") // Mock auth

		start := time.Now()
		resp, err := app.Test(req, 200)
		duration := time.Since(start)

		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusNoContent, resp.StatusCode, "Expected 204 No Content")
		assert.Less(t, duration.Milliseconds(), int64(200), "Delete should complete within 200ms")

		// Verify business is no longer retrievable by ID
		getReq := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/"+businessToDelete.ID.String(), nil)
		getResp, err := app.Test(getReq, 200)
		require.NoError(t, err, "Get request failed")
		assert.Equal(t, http.StatusNotFound, getResp.StatusCode, "Deleted business should not be found")

		t.Logf("✓ Soft deleted business in %dms", duration.Milliseconds())
	})

	// Test Case 5: Verify deleted business is not in list
	t.Run("DeletedBusinessNotInList", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses", nil)

		resp, err := app.Test(req, 200)
		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Expected 200 OK")

		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")

		data, ok := response["data"].([]interface{})
		require.True(t, ok, "Response should contain data array")

		total, ok := response["total"].(float64)
		require.True(t, ok, "Response should contain total count")

		assert.Equal(t, float64(3), total, "Should return 3 businesses (one deleted)")
		assert.Len(t, data, 3, "Should return 3 businesses in data array")

		// Verify the deleted business is not in the list
		deletedBusinessID := testBusinesses[0].ID.String()
		for _, item := range data {
			businessData, ok := item.(map[string]interface{})
			require.True(t, ok, "Each item should be a business object")
			assert.NotEqual(t, deletedBusinessID, businessData["id"], "Deleted business should not be in list")
		}
	})

	// Test Case 6: Idempotent delete (delete already deleted business)
	t.Run("IdempotentDelete", func(t *testing.T) {
		businessToDelete := testBusinesses[0] // Already deleted

		req := httptest.NewRequest(http.MethodDelete, "/api/v1/businesses/"+businessToDelete.ID.String(), nil)
		req.Header.Set("Authorization", "Bearer test-api-key")

		resp, err := app.Test(req, 200)
		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, "Expected 404 Not Found for already deleted business")

		// Verify error response
		var errorResp map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResp)
		require.NoError(t, err, "Failed to decode error response")

		assert.Equal(t, "Business Not Found", errorResp["title"])
		assert.Equal(t, float64(http.StatusNotFound), errorResp["status"])
	})

	// Test Case 7: Delete non-existent business
	t.Run("DeleteNonExistentBusiness", func(t *testing.T) {
		nonExistentID := uuid.New()

		req := httptest.NewRequest(http.MethodDelete, "/api/v1/businesses/"+nonExistentID.String(), nil)
		req.Header.Set("Authorization", "Bearer test-api-key")

		resp, err := app.Test(req, 200)
		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, "Expected 404 Not Found")

		var errorResp map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResp)
		require.NoError(t, err, "Failed to decode error response")

		assert.Equal(t, "Business Not Found", errorResp["title"])
		assert.Equal(t, float64(http.StatusNotFound), errorResp["status"])
	})

	// Test Case 8: Delete without authentication (integration test doesn't use auth middleware)
	t.Run("DeleteWithoutAuthentication", func(t *testing.T) {
		activeBusiness := testBusinesses[1] // Still active

		req := httptest.NewRequest(http.MethodDelete, "/api/v1/businesses/"+activeBusiness.ID.String(), nil)
		// No Authorization header - but no auth middleware in integration test

		resp, err := app.Test(req, 200)
		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusNoContent, resp.StatusCode, "Expected 204 No Content (no auth middleware)")

		// No error response for successful delete
	})

	// Test Case 9: End-to-end journey - list, delete, verify gone
	t.Run("EndToEndListDeleteJourney", func(t *testing.T) {
		// List all businesses
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses", nil)
		resp, err := app.Test(req, 200)
		require.NoError(t, err, "List request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "List should succeed")

		var listResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&listResponse)
		require.NoError(t, err, "Failed to decode list response")

		initialTotal := listResponse["total"].(float64)
		assert.Equal(t, float64(2), initialTotal, "Should have 2 businesses initially (one deleted in previous test)")

		// Delete one business (testBusinesses[2] since [1] was deleted in previous test)
		businessToDelete := testBusinesses[2] // Inactive Business
		deleteReq := httptest.NewRequest(http.MethodDelete, "/api/v1/businesses/"+businessToDelete.ID.String(), nil)
		deleteReq.Header.Set("Authorization", "Bearer test-api-key")

		deleteResp, err := app.Test(deleteReq, 200)
		require.NoError(t, err, "Delete request failed")
		assert.Equal(t, http.StatusNoContent, deleteResp.StatusCode, "Delete should succeed")

		// List businesses again
		req = httptest.NewRequest(http.MethodGet, "/api/v1/businesses", nil)
		resp, err = app.Test(req, 200)
		require.NoError(t, err, "Second list request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Second list should succeed")

		var finalListResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&finalListResponse)
		require.NoError(t, err, "Failed to decode final list response")

		finalTotal := finalListResponse["total"].(float64)
		assert.Equal(t, float64(1), finalTotal, "Should have 1 business after delete")

		// Verify the deleted business is not in the final list
		finalData := finalListResponse["data"].([]interface{})
		deletedID := businessToDelete.ID.String()
		for _, item := range finalData {
			businessData := item.(map[string]interface{})
			assert.NotEqual(t, deletedID, businessData["id"], "Deleted business should not be in final list")
		}

		t.Log("✓ End-to-end list-delete journey completed")
	})
}
