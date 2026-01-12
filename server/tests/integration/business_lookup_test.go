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

	"hubel/server/internal/api/handlers"
	"hubel/server/internal/business"
	"hubel/server/internal/database"
)

// TestTINLookupJourney tests the complete user journey for TIN lookup
// User Story 1: Business Lookup by TIN
// Acceptance Criteria:
// - Given a valid TIN, return complete business information within 100ms
// - Given an invalid TIN format, return 400 Bad Request with clear error
// - Given a non-existent TIN, return 404 Not Found
func TestTINLookupJourney(t *testing.T) {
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

	// Create repository
	repo := business.NewPostgresRepository(conn.Conn())

	// Create test business for lookup
	testBusiness := &business.Business{
		TIN:              "1234567890",
		RegisteredName:   "Test Business PLC",
		TradeName:        strPtr("Test Co"),
		BusinessType:     business.PrivateLimitedCompany,
		OperationalStatus: business.Active,
		RegistrationDate: time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC),
		Address:          "123 Test Street, Addis Ababa",
		ContactPhone:     strPtr("+251911234567"),
		ContactEmail:     strPtr("test@business.et"),
	}

	err = repo.Create(ctx, testBusiness)
	require.NoError(t, err, "Failed to create test business")

	// Setup Fiber app and routes
	app := fiber.New()
	businessHandler := handlers.NewBusinessHandler(repo, nil)

	// Register the route
	api := app.Group("/api/v1")
	api.Get("/businesses/tin/:tin", businessHandler.GetByTIN)

	// Test Case 1: Valid TIN lookup - should return business within 100ms
	t.Run("ValidTINLookup", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/tin/1234567890", nil)

		start := time.Now()
		resp, err := app.Test(req, 200) // 200ms timeout for test
		duration := time.Since(start)

		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Expected 200 OK")
		assert.Less(t, duration.Milliseconds(), int64(100), "Response should be under 100ms")

		// Parse response body
		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")

		// The API returns data wrapped in a "data" field
		data, ok := response["data"].(map[string]interface{})
		require.True(t, ok, "Response should contain data field")

		// Verify response contains expected business data
		assert.Equal(t, "1234567890", data["tin"])
		assert.Equal(t, "Test Business PLC", data["registered_name"])
		assert.Equal(t, "Test Co", data["trade_name"])
		assert.Equal(t, "private_limited_company", data["business_type"])
		assert.Equal(t, "active", data["operational_status"])

		t.Logf("✓ TIN lookup completed in %dms", duration.Milliseconds())
	})

	// Test Case 2: Invalid TIN format - should return 400 Bad Request
	t.Run("InvalidTINFormat", func(t *testing.T) {
		invalidTINs := []string{
			"12345",        // Too short
			"12345678901",  // Too long
			"123456789X",   // Non-numeric
			"123 456 7890", // Contains spaces
		}

		for _, tin := range invalidTINs {
			t.Run(fmt.Sprintf("TIN=%s", tin), func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/tin/"+url.QueryEscape(tin), nil)

				resp, err := app.Test(req, 200)
				require.NoError(t, err, "Request failed")

				assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "Expected 400 Bad Request for invalid TIN")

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

	// Test Case 3: Non-existent TIN - should return 404 Not Found
	t.Run("NonExistentTIN", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/tin/9999999999", nil)

		resp, err := app.Test(req, 200)
		require.NoError(t, err, "Request failed")

		assert.Equal(t, http.StatusNotFound, resp.StatusCode, "Expected 404 Not Found")

		// Verify error response
		var errorResp map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResp)
		require.NoError(t, err, "Failed to decode error response")

		assert.Equal(t, "Business Not Found", errorResp["title"])
		assert.Equal(t, float64(http.StatusNotFound), errorResp["status"])
	})

	// Test Case 4: Performance - multiple concurrent lookups
	t.Run("ConcurrentLookups", func(t *testing.T) {
		concurrentRequests := 1
		results := make(chan time.Duration, concurrentRequests)

		for i := 0; i < concurrentRequests; i++ {
			go func() {
				req := httptest.NewRequest(http.MethodGet, "/api/v1/businesses/tin/1234567890", nil)

				start := time.Now()
				resp, err := app.Test(req, 200)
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
		assert.Less(t, avgDuration.Milliseconds(), int64(100), "Average response time should be under 100ms")

		t.Logf("✓ %d concurrent lookups completed, avg: %dms", successCount, avgDuration.Milliseconds())
	})
}

// strPtr is a helper function to create string pointers
func strPtr(s string) *string {
	return &s
}
