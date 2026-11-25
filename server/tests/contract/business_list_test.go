package contract

import (
	"context"
	"encoding/json"
	"fmt"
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
	"hubel/server/internal/database"
	"hubel/server/tests/helpers"
)

// Test database URL
const testDatabaseURLList = "postgres://postgres:postgres@localhost:5432/hubel_testdb?sslmode=disable"

// setupTestDatabaseList creates the test database if it doesn't exist and runs migrations
func setupTestDatabaseList(t *testing.T) *pgxpool.Pool {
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
	db, err := database.NewDatabase(testDatabaseURLList, database.Config{
		MaxOpenConns:    10,
		MaxIdleConns:    5,
		ConnMaxLifetime: time.Minute * 5,
	})
	require.NoError(t, err)

	// Run migrations
	err = database.RunMigrations(db)
	require.NoError(t, err)

	// Clean up any existing data
	_, err = db.Exec(context.Background(), "TRUNCATE TABLE businesses RESTART IDENTITY CASCADE")
	require.NoError(t, err)

	return db
}

// TestListBusinesses_Contract validates the contract for GET /businesses
func TestListBusinesses_Contract(t *testing.T) {
	t.Run("should return 200 OK with paginated business list", func(t *testing.T) {
		// Setup
		app := fiber.New()
		db := setupTestDatabaseList(t)
		defer db.Close()

		// Create repository
		repo := business.NewPostgresRepository(db)

		// Create test businesses
		businesses := []*business.Business{
			{
				ID:                uuid.New(),
				TIN:               strPtr("1234567890"),
				RegisteredName:    "Test Business One PLC",
				BusinessType:      business.PrivateLimitedCompany,
				OperationalStatus: business.Active,
				RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
				Address:           "123 Test Street, Addis Ababa",
				ContactPhone:      helpers.StringPtr("+251911234567"),
				ContactEmail:      helpers.StringPtr("contact1@test.et"),
			},
			{
				ID:                uuid.New(),
				TIN:               strPtr("0987654321"),
				RegisteredName:    "Test Business Two PLC",
				BusinessType:      business.PrivateLimitedCompany,
				OperationalStatus: business.Active,
				RegistrationDate:  timePtr(time.Date(2020, 2, 15, 0, 0, 0, 0, time.UTC)),
				Address:           "456 Test Avenue, Addis Ababa",
				ContactPhone:      helpers.StringPtr("+251922345678"),
				ContactEmail:      helpers.StringPtr("contact2@test.et"),
			},
		}

		for _, b := range businesses {
			err := repo.Create(context.Background(), b)
			require.NoError(t, err, "Failed to create test business")
		}

		// Create handler
		handler := handlers.NewBusinessHandler(repo, nil)

		// Setup route
		app.Get("/businesses", handler.ListBusinesses)

		// Test request with default pagination
		req := httptest.NewRequest("GET", "/businesses", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("List businesses handler not yet implemented")
		}

		// Assertions
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var responseWrapper struct {
			Data   []business.Business `json:"data"`
			Total  int64               `json:"total"`
			Offset int                 `json:"offset"`
			Limit  int                 `json:"limit"`
		}
		err = json.NewDecoder(resp.Body).Decode(&responseWrapper)
		require.NoError(t, err)

		assert.GreaterOrEqual(t, responseWrapper.Total, int64(2))
		assert.Equal(t, 0, responseWrapper.Offset)
		assert.Equal(t, 50, responseWrapper.Limit) // default limit
		assert.Len(t, responseWrapper.Data, 2)
	})

	t.Run("should return 200 OK with custom pagination parameters", func(t *testing.T) {
		// Setup
		app := fiber.New()
		db := setupTestDatabaseList(t)
		defer db.Close()

		// Create repository
		repo := business.NewPostgresRepository(db)

		// Create multiple test businesses
		for i := 0; i < 5; i++ {
			business := &business.Business{
				ID:                uuid.New(),
				TIN:               strPtr(fmt.Sprintf("123456789%d", i)),
				RegisteredName:    fmt.Sprintf("Test Business %d PLC", i),
				BusinessType:      business.PrivateLimitedCompany,
				OperationalStatus: business.Active,
				RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
				Address:           fmt.Sprintf("%d Test Street, Addis Ababa", i),
				ContactPhone:      helpers.StringPtr("+251911234567"),
				ContactEmail:      helpers.StringPtr(fmt.Sprintf("contact%d@test.et", i)),
			}
			err := repo.Create(context.Background(), business)
			require.NoError(t, err)
		}

		// Create handler
		handler := handlers.NewBusinessHandler(repo, nil)

		// Setup route
		app.Get("/businesses", handler.ListBusinesses)

		// Test request with custom pagination
		req := httptest.NewRequest("GET", "/businesses?offset=1&limit=2", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("List businesses handler not yet implemented")
		}

		// Assertions
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var responseWrapper struct {
			Data   []business.Business `json:"data"`
			Total  int64               `json:"total"`
			Offset int                 `json:"offset"`
			Limit  int                 `json:"limit"`
		}
		err = json.NewDecoder(resp.Body).Decode(&responseWrapper)
		require.NoError(t, err)

		assert.GreaterOrEqual(t, responseWrapper.Total, int64(5))
		assert.Equal(t, 1, responseWrapper.Offset)
		assert.Equal(t, 2, responseWrapper.Limit)
		assert.Len(t, responseWrapper.Data, 2)
	})

	t.Run("should return 200 OK with operational status filter", func(t *testing.T) {
		// Setup
		app := fiber.New()
		db := setupTestDatabaseList(t)
		defer db.Close()

		// Create repository
		repo := business.NewPostgresRepository(db)

		// Create businesses with different statuses
		activeBusiness := &business.Business{
			ID:                uuid.New(),
			TIN:               strPtr("1234567890"),
			RegisteredName:    "Active Business PLC",
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
			Address:           "123 Test Street, Addis Ababa",
			ContactPhone:      helpers.StringPtr("+251911234567"),
		}

		inactiveBusiness := &business.Business{
			ID:                uuid.New(),
			TIN:               strPtr("0987654321"),
			RegisteredName:    "Inactive Business PLC",
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Inactive,
			RegistrationDate:  timePtr(time.Date(2020, 2, 15, 0, 0, 0, 0, time.UTC)),
			Address:           "456 Test Avenue, Addis Ababa",
			ContactPhone:      helpers.StringPtr("+251922345678"),
		}

		err := repo.Create(context.Background(), activeBusiness)
		require.NoError(t, err)
		err = repo.Create(context.Background(), inactiveBusiness)
		require.NoError(t, err)

		// Create handler
		handler := handlers.NewBusinessHandler(repo, nil)

		// Setup route
		app.Get("/businesses", handler.ListBusinesses)

		// Test request with status filter
		req := httptest.NewRequest("GET", "/businesses?operational_status=active", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("List businesses handler not yet implemented")
		}

		// Assertions
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var responseWrapper struct {
			Data  []business.Business `json:"data"`
			Total int64               `json:"total"`
		}
		err = json.NewDecoder(resp.Body).Decode(&responseWrapper)
		require.NoError(t, err)

		assert.Equal(t, int64(1), responseWrapper.Total)
		assert.Len(t, responseWrapper.Data, 1)
		assert.Equal(t, business.Active, responseWrapper.Data[0].OperationalStatus)
	})

	t.Run("should return 400 Bad Request for invalid offset parameter", func(t *testing.T) {
		// Setup
		app := fiber.New()
		db := setupTestDatabaseList(t)
		defer db.Close()

		// Create repository
		repo := business.NewPostgresRepository(db)

		// Create handler
		handler := handlers.NewBusinessHandler(repo, nil)

		// Setup route
		app.Get("/businesses", handler.ListBusinesses)

		// Test request with invalid offset
		req := httptest.NewRequest("GET", "/businesses?offset=-1", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("List businesses handler not yet implemented")
		}

		// Assertions
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		var errorResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResponse)
		require.NoError(t, err)

		assert.Equal(t, "Validation Failed", errorResponse["title"])
		assert.Equal(t, float64(http.StatusBadRequest), errorResponse["status"])
	})

	t.Run("should return 400 Bad Request for invalid limit parameter", func(t *testing.T) {
		// Setup
		app := fiber.New()
		db := setupTestDatabaseList(t)
		defer db.Close()

		// Create repository
		repo := business.NewPostgresRepository(db)

		// Create handler
		handler := handlers.NewBusinessHandler(repo, nil)

		// Setup route
		app.Get("/businesses", handler.ListBusinesses)

		// Test request with invalid limit
		req := httptest.NewRequest("GET", "/businesses?limit=101", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("List businesses handler not yet implemented")
		}

		// Assertions
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		var errorResponse map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResponse)
		require.NoError(t, err)

		assert.Equal(t, "Validation Failed", errorResponse["title"])
		assert.Equal(t, float64(http.StatusBadRequest), errorResponse["status"])
	})

	t.Run("should return 400 Bad Request for invalid operational_status parameter", func(t *testing.T) {
		// Setup
		app := fiber.New()
		db := setupTestDatabaseList(t)
		defer db.Close()

		// Create repository
		repo := business.NewPostgresRepository(db)

		// Create handler
		handler := handlers.NewBusinessHandler(repo, nil)

		// Setup route
		app.Get("/businesses", handler.ListBusinesses)

		// Test request with invalid status
		req := httptest.NewRequest("GET", "/businesses?operational_status=invalid", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotImplemented {
			t.Skip("List businesses handler not yet implemented")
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
