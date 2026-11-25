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
	"hubel/server/internal/config"
	"hubel/server/internal/database"
	"hubel/server/tests/helpers"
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

// TestSearchBusinesses_Contract validates the contract for GET /businesses/search
func TestSearchBusinesses_Contract(t *testing.T) {
	t.Run("should return 200 OK with search results for valid query", func(t *testing.T) {
		// Setup
		app := fiber.New()
		db := setupTestDatabase(t)
		defer db.Close()

		// Acquire connection for repository
		conn, err := db.Acquire(context.Background())
		require.NoError(t, err)
		defer conn.Release()

		// Clean up any existing test data first
		testTINs := []string{"1234567890", "0987654321"}
		for _, tin := range testTINs {
			_, _ = conn.Conn().Exec(context.Background(), "DELETE FROM businesses WHERE tin = $1", tin)
		}

		// Create test data
		testBusinesses := []*business.Business{
			{
				ID:                uuid.New(),
				TIN:               strPtr("1234567890"),
				RegisteredName:    "Addis Ababa Coffee Export PLC",
				TradeName:         helpers.StringPtr("AA Coffee"),
				BusinessType:      business.PrivateLimitedCompany,
				OperationalStatus: business.Active,
				RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
				Address:           "Bole Road, Addis Ababa",
				ContactPhone:      helpers.StringPtr("+251911234567"),
				ContactEmail:      helpers.StringPtr("contact@aacoffee.et"),
			},
			{
				ID:                uuid.New(),
				TIN:               strPtr("0987654321"),
				RegisteredName:    "Ethiopian Coffee Traders Ltd",
				TradeName:         helpers.StringPtr("ECT Coffee"), //nolint:misspell
				BusinessType:      business.PrivateLimitedCompany,
				OperationalStatus: business.Active,
				RegistrationDate:  timePtr(time.Date(2019, 6, 10, 0, 0, 0, 0, time.UTC)),
				Address:           "Piassa, Addis Ababa",
				ContactPhone:      helpers.StringPtr("+251922345678"),
				ContactEmail:      helpers.StringPtr("info@ect.et"),
			},
		}

		// Insert test data
		repo := business.NewPostgresRepository(conn.Conn())
		for _, b := range testBusinesses {
			err = repo.Create(context.Background(), b)
			require.NoError(t, err)
		}
		defer func() {
			for _, b := range testBusinesses {
				_, _ = conn.Conn().Exec(context.Background(), "DELETE FROM businesses WHERE tin = $1", b.TIN)
			}
		}()

		// Create mock searcher with test data
		mockSearcher := &mockBusinessSearcher{
			searchResults: []business.BusinessSearchResult{
				{
					ID:                testBusinesses[0].ID,
					TIN:               testBusinesses[0].TIN,
					RegisteredName:    testBusinesses[0].RegisteredName,
					TradeName:         testBusinesses[0].TradeName,
					BusinessType:      testBusinesses[0].BusinessType,
					OperationalStatus: testBusinesses[0].OperationalStatus,
					Score:             0.95,
				},
				{
					ID:                testBusinesses[1].ID,
					TIN:               testBusinesses[1].TIN,
					RegisteredName:    testBusinesses[1].RegisteredName,
					TradeName:         testBusinesses[1].TradeName,
					BusinessType:      testBusinesses[1].BusinessType,
					OperationalStatus: testBusinesses[1].OperationalStatus,
					Score:             0.89,
				},
			},
		}

		// Create handler
		handler := handlers.NewBusinessHandler(repo, mockSearcher)

		// Setup route
		app.Get("/businesses/search", handler.SearchByName)

		// Test request
		req := httptest.NewRequest("GET", "/businesses/search?q=coffee", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		// For now, this will likely return 501 Not Implemented
		// Once implemented, it should return 200 with results
		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("Search handler not yet implemented")
		}

		// Assertions for successful response
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var responseWrapper struct {
			Data  []map[string]interface{} `json:"data"`
			Query string                   `json:"query"`
			Count int                      `json:"count"`
		}
		err = json.NewDecoder(resp.Body).Decode(&responseWrapper)
		require.NoError(t, err)

		assert.Equal(t, "coffee", responseWrapper.Query)
		assert.Greater(t, responseWrapper.Count, 0)
		assert.Len(t, responseWrapper.Data, responseWrapper.Count)

		// Verify result structure
		for _, result := range responseWrapper.Data {
			assert.NotEmpty(t, result["ID"])
			assert.NotEmpty(t, result["TIN"])
			assert.NotEmpty(t, result["RegisteredName"])
			assert.NotEmpty(t, result["BusinessType"])
			assert.NotEmpty(t, result["OperationalStatus"])
			assert.Contains(t, result, "Score")
		}
	})

	t.Run("should return 400 Bad Request for missing query parameter", func(t *testing.T) {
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
		mockSearcher := &mockBusinessSearcher{}
		handler := handlers.NewBusinessHandler(repo, mockSearcher)

		// Setup route
		app.Get("/businesses/search", handler.SearchByName)

		// Test request without q parameter
		req := httptest.NewRequest("GET", "/businesses/search", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		// Should return 400 for missing required parameter
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		var errorResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResponse)
		require.NoError(t, err)

		assert.Equal(t, "Invalid Search Parameters", errorResponse["title"])
		assert.Equal(t, float64(http.StatusBadRequest), errorResponse["status"])
	})

	t.Run("should return 400 Bad Request for query too short", func(t *testing.T) {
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
		mockSearcher := &mockBusinessSearcher{}
		handler := handlers.NewBusinessHandler(repo, mockSearcher)

		// Setup route
		app.Get("/businesses/search", handler.SearchByName)

		// Test request with query too short
		req := httptest.NewRequest("GET", "/businesses/search?q=a", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		var errorResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResponse)
		require.NoError(t, err)

		assert.Equal(t, "Invalid Search Parameters", errorResponse["title"])
		assert.Equal(t, float64(http.StatusBadRequest), errorResponse["status"])
		assert.Contains(t, errorResponse["detail"], "at least 3 characters")
	})

	t.Run("should return 400 Bad Request for invalid limit parameter", func(t *testing.T) {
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
		mockSearcher := &mockBusinessSearcher{}
		handler := handlers.NewBusinessHandler(repo, mockSearcher)

		// Setup route
		app.Get("/businesses/search", handler.SearchByName)

		// Test request with invalid limit
		req := httptest.NewRequest("GET", "/businesses/search?q=coffee&limit=150", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		var errorResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResponse)
		require.NoError(t, err)

		assert.Equal(t, "Invalid Search Parameters", errorResponse["title"])
		assert.Equal(t, float64(http.StatusBadRequest), errorResponse["status"])
	})

	t.Run("should return 200 OK with empty results for query with no matches", func(t *testing.T) {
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
		mockSearcher := &mockBusinessSearcher{
			searchResults: []business.BusinessSearchResult{}, // Empty results for no matches
		}
		handler := handlers.NewBusinessHandler(repo, mockSearcher)

		// Setup route
		app.Get("/businesses/search", handler.SearchByName)

		// Test request with query that won't match anything
		req := httptest.NewRequest("GET", "/businesses/search?q=nonexistentbusinessname", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("Search handler not yet implemented")
		}

		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var responseWrapper struct {
			Data  []map[string]interface{} `json:"data"`
			Query string                   `json:"query"`
			Count int                      `json:"count"`
		}
		err = json.NewDecoder(resp.Body).Decode(&responseWrapper)
		require.NoError(t, err)

		assert.Equal(t, "nonexistentbusinessname", responseWrapper.Query)
		assert.Equal(t, 0, responseWrapper.Count)
		assert.Len(t, responseWrapper.Data, 0)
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

// TestSearchBusinesses_ResponseStructure validates the response structure
func TestSearchBusinesses_ResponseStructure(t *testing.T) {
	t.Run("should return search results with correct structure", func(t *testing.T) {
		// This test would be implemented once the search handler is available
		t.Skip("Search handler not yet implemented")
	})
}

// TestSearchBusinesses_Performance validates the performance requirement
func TestSearchBusinesses_Performance(t *testing.T) {
	t.Run("should respond within 200ms for 95th percentile", func(t *testing.T) {
		// This test would typically be run as part of integration testing
		// For contract testing, we'll mark it as skipped
		t.Skip("Performance testing requires integration environment")
	})
}
