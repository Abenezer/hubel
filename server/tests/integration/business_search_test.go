package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
	"github.com/typesense/typesense-go/typesense"
	"github.com/typesense/typesense-go/typesense/api"

	"hubel/server/internal/api/handlers"
	"hubel/server/internal/business"
	"hubel/server/internal/database"
)

// TestSearchJourney tests the complete user journey for business search by name
// User Story 2: Business Search by Name
// Acceptance Criteria:
// - Given a valid search query, return up to 50 relevant results within 200ms
// - Given partial names or typos, return fuzzy-matched results
// - Given queries with no matches, return empty results
// - Results should be ranked by relevance score
func TestSearchJourney(t *testing.T) {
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

	// Start Typesense test container
	tsContainer, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "typesense/typesense:26.0",
			ExposedPorts: []string{"8108/tcp"},
			Env: map[string]string{
				"TYPESENSE_API_KEY":  "test-api-key",
				"TYPESENSE_DATA_DIR": "/tmp",
			},
			WaitingFor: wait.ForLog("Typesense has started listening on port 8108").
				WithStartupTimeout(200 * time.Second),
		},
		Started: true,
	})
	require.NoError(t, err, "Failed to start Typesense container")
	defer func() {
		if err := tsContainer.Terminate(ctx); err != nil {
			t.Logf("Failed to terminate Typesense container: %v", err)
		}
	}()

	// Get Typesense URL
	tsHost, err := tsContainer.Host(ctx)
	require.NoError(t, err, "Failed to get Typesense host")
	tsPort, err := tsContainer.MappedPort(ctx, "8108")
	require.NoError(t, err, "Failed to get Typesense port")
	tsURL := "http://" + tsHost + ":" + tsPort.Port()

	// Create Typesense client
	tsClient := typesense.NewClient(
		typesense.WithServer(tsURL),
		typesense.WithAPIKey("test-api-key"),
	)

	// Create collection schema with retry logic
	optional := true
	schema := &api.CollectionSchema{
		Name: "businesses",
		Fields: []api.Field{
			{Name: "id", Type: "string"},
			{Name: "tin", Type: "string", Optional: &optional},
			{Name: "registered_name", Type: "string"},
			{Name: "trade_name", Type: "string", Optional: &optional},
			{Name: "business_type", Type: "string"},
			{Name: "operational_status", Type: "string"},
			{Name: "data_source", Type: "string"},
			{Name: "sources", Type: "string[]", Optional: &optional},
		},
	}

	// Retry collection creation until Typesense is ready
	maxRetries := 10
	for i := 0; i < maxRetries; i++ {
		_, err = tsClient.Collections().Create(ctx, schema)
		if err == nil {
			break
		}
		if i == maxRetries-1 {
			require.NoError(t, err, "Failed to create Typesense collection after retries")
		}
		time.Sleep(1 * time.Second)
	}

	// Create searcher
	searcher := business.NewTypesenseSearcher(tsClient, "businesses")

	// Create repository
	repo := business.NewPostgresRepository(db)

	// Create test businesses for search
	testBusinesses := []*business.Business{
		{
			TIN:               strPtr("1234567890"),
			RegisteredName:    "Addis Ababa Coffee Export PLC",
			TradeName:         strPtr("AA Coffee"),
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
			Address:           "Bole Road, Addis Ababa",
			ContactPhone:      strPtr("+251911234567"),
			ContactEmail:      strPtr("contact@aacoffee.et"),
		},
		{
			TIN:               strPtr("0987654321"),
			RegisteredName:    "Ethiopian Coffee Traders Ltd",
			TradeName:         strPtr("ECT Coffee"), //nolint:misspell
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  timePtr(time.Date(2019, 6, 10, 0, 0, 0, 0, time.UTC)),
			Address:           "Piassa, Addis Ababa",
			ContactPhone:      strPtr("+251922345678"),
			ContactEmail:      strPtr("info@ect.et"),
		},
		{
			TIN:               strPtr("1111111111"),
			RegisteredName:    "Dire Dawa Textile Manufacturing Company",
			TradeName:         strPtr("DD Textile"),
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  timePtr(time.Date(2018, 3, 20, 0, 0, 0, 0, time.UTC)),
			Address:           "Dire Dawa Industrial Zone",
			ContactPhone:      strPtr("+251933456789"),
			ContactEmail:      strPtr("contact@ddtextile.et"),
		},
		{
			TIN:               strPtr("2222222222"),
			RegisteredName:    "Awash International Bank SC",
			TradeName:         strPtr("Awash Bank"),
			BusinessType:      business.Cooperative,
			OperationalStatus: business.Active,
			RegistrationDate:  timePtr(time.Date(1994, 11, 15, 0, 0, 0, 0, time.UTC)),
			Address:           "Kazanchis, Addis Ababa",
			ContactPhone:      strPtr("+251944567890"),
			ContactEmail:      strPtr("info@awashbank.et"),
		},
	}

	for _, b := range testBusinesses {
		err = repo.Create(ctx, b)
		require.NoError(t, err, "Failed to create test business")
	}

	// Index businesses in Typesense
	err = searcher.BulkIndex(ctx, testBusinesses)
	require.NoError(t, err, "Failed to index test businesses in Typesense")

	// Setup Fiber app and routes
	app := fiber.New()
	businessHandler := handlers.NewBusinessHandler(repo, searcher)

	// Register the route
	api := app.Group("/api/v1")
	api.Get("/businesses/search", businessHandler.SearchByName)

	// Test Case 1: Valid search query - should return relevant results within 200ms
	t.Run("ValidSearchQuery", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/search?q=coffee", nil)

		start := time.Now()
		resp, err := app.Test(req, 300) // 300ms timeout for test
		duration := time.Since(start)

		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Expected 200 OK")
		assert.Less(t, duration.Milliseconds(), int64(200), "Response should be under 200ms")

		// Parse response body
		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")

		// Verify response structure
		data, ok := response["data"].([]interface{})
		require.True(t, ok, "Response should contain data array")

		query, ok := response["query"].(string)
		require.True(t, ok, "Response should contain query field")
		assert.Equal(t, "coffee", query)

		count, ok := response["count"].(float64)
		require.True(t, ok, "Response should contain count field")
		assert.Equal(t, float64(len(data)), count)

		// Should return coffee-related businesses
		assert.Greater(t, len(data), 0, "Should return at least one result for 'coffee'")

		// Verify result structure and relevance
		for _, item := range data {
			result, ok := item.(map[string]interface{})
			require.True(t, ok, "Each result should be an object")

			assert.NotEmpty(t, result["ID"])
			assert.NotEmpty(t, result["TIN"])
			assert.NotEmpty(t, result["RegisteredName"])
			assert.NotEmpty(t, result["BusinessType"])
			assert.NotEmpty(t, result["OperationalStatus"])
			assert.Contains(t, result, "Score")

			// Score should be a number
			var score float64
			switch s := result["Score"].(type) {
			case float64:
				score = s
			case int:
				score = float64(s)
			default:
				t.Errorf("Score should be a number, got %T", result["Score"])
				return
			}
			assert.Greater(t, score, float64(0), "Score should be positive")
		}

		t.Logf("✓ Search for 'coffee' completed in %dms, returned %d results", duration.Milliseconds(), len(data))
	})

	// Test Case 2: Partial name search - should return fuzzy matches
	t.Run("PartialNameSearch", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/search?q=addis", nil)

		resp, err := app.Test(req, 300)
		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Expected 200 OK")

		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")

		data, ok := response["data"].([]interface{})
		require.True(t, ok, "Response should contain data array")

		// Should return Addis Ababa related businesses
		assert.Greater(t, len(data), 0, "Should return results for 'addis'")
	})

	// Test Case 3: Trade name search - should find businesses by trade name
	t.Run("TradeNameSearch", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/search?q=AA%20Coffee", nil)

		resp, err := app.Test(req, 300)
		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Expected 200 OK")

		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")

		data, ok := response["data"].([]interface{})
		require.True(t, ok, "Response should contain data array")

		// Should find the business with trade name "AA Coffee"
		assert.Greater(t, len(data), 0, "Should return results for trade name search")
	})

	// Test Case 4: No matches - should return empty results
	t.Run("NoMatchesSearch", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/search?q=nonexistentcompany", nil)

		resp, err := app.Test(req, 300)
		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Expected 200 OK")

		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")

		data, ok := response["data"].([]interface{})
		require.True(t, ok, "Response should contain data array")

		count, ok := response["count"].(float64)
		require.True(t, ok, "Response should contain count field")

		assert.Equal(t, float64(0), count, "Should return 0 results for non-existent query")
		assert.Len(t, data, 0, "Data array should be empty")
	})

	// Test Case 5: Limit parameter - should respect limit
	t.Run("LimitParameter", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/search?q=company&limit=2", nil)

		resp, err := app.Test(req, 300)
		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Expected 200 OK")

		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")

		data, ok := response["data"].([]interface{})
		require.True(t, ok, "Response should contain data array")

		count, ok := response["count"].(float64)
		require.True(t, ok, "Response should contain count field")

		assert.LessOrEqual(t, len(data), 2, "Should return at most 2 results when limit=2")
		assert.Equal(t, float64(len(data)), count)
	})

	// Test Case 6: Invalid query parameters - should return 400
	t.Run("InvalidQueryParameters", func(t *testing.T) {
		invalidQueries := []string{
			"",   // Empty query
			"a",  // Too short
			"ab", // Still too short (minimum 3 chars)
		}

		for _, query := range invalidQueries {
			t.Run(fmt.Sprintf("Query=%s", query), func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/search?q="+url.QueryEscape(query), nil)

				resp, err := app.Test(req, 300)
				require.NoError(t, err, "Request failed")

				assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "Expected 400 Bad Request for invalid query")

				// Verify error response structure (RFC 7807)
				var errorResp map[string]interface{}
				err = json.NewDecoder(resp.Body).Decode(&errorResp)
				require.NoError(t, err, "Failed to decode error response")

				assert.NotEmpty(t, errorResp["title"], "Error title should be present")
				assert.NotEmpty(t, errorResp["detail"], "Error detail should be present")
				assert.Equal(t, float64(http.StatusBadRequest), errorResp["status"], "Status code should match")
			})
		}
	})

	// Test Case 7: Invalid limit parameter - should return 400
	t.Run("InvalidLimitParameter", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/search?q=coffee&limit=150", nil)

		resp, err := app.Test(req, 300)
		require.NoError(t, err, "Request failed")

		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "Expected 400 Bad Request for limit > 100")

		var errorResp map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResp)
		require.NoError(t, err, "Failed to decode error response")

		assert.Equal(t, "Invalid Search Parameters", errorResp["title"])
		assert.Equal(t, float64(http.StatusBadRequest), errorResp["status"])
	})

	// Test Case 8: Performance - concurrent searches
	t.Run("ConcurrentSearches", func(t *testing.T) {
		concurrentRequests := 3
		results := make(chan time.Duration, concurrentRequests)

		for i := 0; i < concurrentRequests; i++ {
			go func() {
				req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/search?q=coffee", nil)

				start := time.Now()
				resp, err := app.Test(req, 300)
				duration := time.Since(start)

				if err == nil && resp.StatusCode == http.StatusOK {
					results <- duration
				} else {
					results <- -1 // Error indicator
				}
			}()
		}

		// Collect results
		var successCount int
		var totalDuration time.Duration

		for i := 0; i < concurrentRequests; i++ {
			duration := <-results
			if duration > 0 {
				successCount++
				totalDuration += duration
			}
		}

		assert.Equal(t, concurrentRequests, successCount, "All concurrent requests should succeed")

		avgDuration := totalDuration / time.Duration(successCount)
		assert.Less(t, avgDuration.Milliseconds(), int64(200), "Average response time should be under 200ms")

		t.Logf("✓ %d concurrent searches completed, avg: %dms", successCount, avgDuration.Milliseconds())
	})
}
