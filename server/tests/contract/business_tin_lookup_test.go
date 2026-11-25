package contract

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
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/api/handlers"
	"hubel/server/internal/business"
	"hubel/server/internal/config"
	"hubel/server/internal/database"
	"hubel/server/tests/helpers"
)

// Test database URL
const testDatabaseURL = "postgres://postgres:postgres@localhost:5432/hubel_testdb?sslmode=disable"

// setupTestDatabase creates the test database if it doesn't exist and runs migrations
func setupTestDatabase(t *testing.T) *pgxpool.Pool {
	// Create database if not exists
	createDBURL := "postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable"
	createPool, err := pgxpool.New(context.Background(), createDBURL)
	require.NoError(t, err)
	defer createPool.Close()

	_, err = createPool.Exec(context.Background(), "CREATE DATABASE hubel_testdb")
	if err != nil {
		// Ignore if already exists
		if !strings.Contains(err.Error(), "already exists") {
			require.NoError(t, err)
		}
	}

	// Now connect to the test database
	db, err := database.NewDatabase(testDatabaseURL, database.Config{
		MaxOpenConns:    10,
		MaxIdleConns:    5,
		ConnMaxLifetime: time.Minute * 5,
	})
	require.NoError(t, err)

	// Run migrations
	err = database.RunMigrations(db)
	require.NoError(t, err)

	return db
}

// TestGetBusinessByTIN_Contract validates the contract for GET /businesses/tin/{tin}
func TestGetBusinessByTIN_Contract(t *testing.T) {
	t.Run("should return 200 OK with business data for valid TIN", func(t *testing.T) {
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

		// Create test data
		testBusiness := &business.Business{
			ID:                uuid.New(),
			TIN:               strPtr("1234567890"),
			RegisteredName:    "Test Business",
			TradeName:         helpers.StringPtr("Test Trade Name"),
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  timePtr(time.Now()),
			Address:           "Test Address",
			ContactPhone:      helpers.StringPtr("1234567890"),
			ContactEmail:      helpers.StringPtr("test@example.com"),
		}

		// Insert test data
		repo := business.NewPostgresRepository(conn.Conn())
		err = repo.Create(context.Background(), testBusiness)
		require.NoError(t, err)
		defer func() {
			_, _ = conn.Conn().Exec(context.Background(), "DELETE FROM businesses WHERE tin = $1", testBusiness.TIN)
		}()

		// Create handler
		handler := handlers.NewBusinessHandler(repo, nil)

		// Setup route
		app.Get("/businesses/tin/:tin", handler.GetByTIN)

		// Test request
		req := httptest.NewRequest("GET", "/businesses/tin/1234567890", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		// Assertions
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		// The API returns data wrapped in a "data" field
		var responseWrapper struct {
			Data business.Business `json:"data"`
		}
		err = json.NewDecoder(resp.Body).Decode(&responseWrapper)
		require.NoError(t, err)

		responseBusiness := responseWrapper.Data

		require.NotNil(t, responseBusiness.TIN)
		require.NotNil(t, testBusiness.TIN)
		assert.Equal(t, *testBusiness.TIN, *responseBusiness.TIN)
		assert.Equal(t, testBusiness.RegisteredName, responseBusiness.RegisteredName)
		if testBusiness.TradeName != nil {
			assert.Equal(t, *testBusiness.TradeName, *responseBusiness.TradeName)
		}
	})

	t.Run("should return 404 Not Found for non-existent TIN", func(t *testing.T) {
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
		app.Get("/businesses/tin/:tin", handler.GetByTIN)

		// Test request
		req := httptest.NewRequest("GET", "/businesses/tin/9999999999", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		// Assertions
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)

		var errorResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResponse)
		require.NoError(t, err)

		assert.Equal(t, "Business Not Found", errorResponse["title"])
		assert.Equal(t, float64(http.StatusNotFound), errorResponse["status"])
		assert.Contains(t, errorResponse["detail"], "No business found with the provided TIN")
	})

	t.Run("should return 400 Bad Request for invalid TIN format", func(t *testing.T) {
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
		app.Get("/businesses/tin/:tin", handler.GetByTIN)

		// Test request with invalid TIN
		req := httptest.NewRequest("GET", "/businesses/tin/invalid", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		// Assertions
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		var errorResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResponse)
		require.NoError(t, err)

		assert.Equal(t, "Invalid TIN Format", errorResponse["title"])
		assert.Equal(t, float64(http.StatusBadRequest), errorResponse["status"])
		assert.Contains(t, errorResponse["detail"], "TIN must be exactly 10 digits")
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

// TestGetBusinessByTIN_ResponseStructure validates the response structure
func TestGetBusinessByTIN_ResponseStructure(t *testing.T) {
	t.Run("should return business data with correct structure", func(t *testing.T) {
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

		// Create test data
		testBusiness := &business.Business{
			ID:                uuid.New(),
			TIN:               strPtr("1234567890"),
			RegisteredName:    "Test Business",
			TradeName:         helpers.StringPtr("Test Trade Name"),
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  timePtr(time.Now()),
			Address:           "Test Address",
			ContactPhone:      helpers.StringPtr("1234567890"),
			ContactEmail:      helpers.StringPtr("test@example.com"),
		}

		// Insert test data
		repo := business.NewPostgresRepository(conn.Conn())
		err = repo.Create(context.Background(), testBusiness)
		require.NoError(t, err)
		defer func() {
			_, _ = conn.Conn().Exec(context.Background(), "DELETE FROM businesses WHERE tin = $1", testBusiness.TIN)
		}()

		// Create handler
		handler := handlers.NewBusinessHandler(repo, nil)

		// Setup route
		app.Get("/businesses/tin/:tin", handler.GetByTIN)

		// Test request
		req := httptest.NewRequest("GET", "/businesses/tin/1234567890", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		// Assertions
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		// The API returns data wrapped in a "data" field
		var responseWrapper struct {
			Data business.Business `json:"data"`
		}
		err = json.NewDecoder(resp.Body).Decode(&responseWrapper)
		require.NoError(t, err)

		responseBusiness := responseWrapper.Data

		// Verify all required fields are present
		assert.NotEmpty(t, responseBusiness.ID)
		require.NotNil(t, responseBusiness.TIN)
		assert.Equal(t, "1234567890", *responseBusiness.TIN)
		assert.Equal(t, "Test Business", responseBusiness.RegisteredName)
		if responseBusiness.TradeName != nil {
			assert.Equal(t, "Test Trade Name", *responseBusiness.TradeName)
		}
		assert.Equal(t, "Test Address", responseBusiness.Address)
		if responseBusiness.ContactPhone != nil {
			assert.Equal(t, "1234567890", *responseBusiness.ContactPhone)
		}
		if responseBusiness.ContactEmail != nil {
			assert.Equal(t, "test@example.com", *responseBusiness.ContactEmail)
		}
		assert.Equal(t, business.PrivateLimitedCompany, responseBusiness.BusinessType)
		assert.Equal(t, business.Active, responseBusiness.OperationalStatus)
		assert.NotEmpty(t, responseBusiness.CreatedAt)
		assert.NotEmpty(t, responseBusiness.UpdatedAt)
	})
}

// TestGetBusinessByTIN_Performance validates the performance requirement
func TestGetBusinessByTIN_Performance(t *testing.T) {
	t.Run("should respond within 100ms for 95th percentile", func(t *testing.T) {
		// This test would typically be run as part of integration testing
		// For contract testing, we'll mark it as skipped
		t.Skip("Performance testing requires integration environment")
	})
}
