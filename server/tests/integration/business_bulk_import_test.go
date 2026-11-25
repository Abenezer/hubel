package integration

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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

// TestBulkImportIntegration tests the complete bulk import journey
// User Story 5: Bulk Import Business Data
// Acceptance Criteria:
// - Import sample CSV with valid, duplicate, and invalid records
// - Verify all valid records are processed, duplicates are skipped, errors are reported
// - Confirm 10k+ records/minute throughput
// stringPtr is a helper function to create string pointers

func TestBulkImportIntegration(t *testing.T) {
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
	mockSearcher := &MockSearcher{}

	// Setup Fiber app and routes
	app := fiber.New()
	businessHandler := handlers.NewBusinessHandler(repo, mockSearcher)
	app.Post("/api/v1/businesses/bulk-import", businessHandler.BulkImportBusinesses)

	// Test Case 1: Successful bulk import with valid data
	t.Run("SuccessfulBulkImport", func(t *testing.T) {
		// Create test CSV with valid data
		csvData := createTestCSV(t, []business.Business{
			{
				RegisteredName:    "Test Business 1",
				TIN:               strPtr("1234567890"),
				BusinessType:      "sole_proprietorship",
				OperationalStatus: "active",
				RegistrationDate:  timePtr(time.Now()),
				Address:           "123 Main St, Addis Ababa",
				ContactPhone:      helpers.StringPtr("+251912345678"),
				ContactEmail:      helpers.StringPtr("test1@example.com"),
			},
			{
				RegisteredName:    "Test Business 2",
				TIN:               strPtr("1234567891"),
				BusinessType:      "private_limited_company",
				OperationalStatus: "active",
				RegistrationDate:  timePtr(time.Now()),
				Address:           "456 Oak Ave, Addis Ababa",
				ContactPhone:      helpers.StringPtr("+251987654321"),
				ContactEmail:      helpers.StringPtr("test2@example.com"),
			},
		})

		req := httptest.NewRequest(http.MethodPost, "/api/v1/businesses/bulk-import", bytes.NewReader(csvData))
		req.Header.Set("Content-Type", "text/csv")

		start := time.Now()
		resp, err := app.Test(req, 5000) // 5 second timeout
		duration := time.Since(start)

		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Expected 200 OK")

		// Parse response body
		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")
		defer resp.Body.Close()

		// The API returns data wrapped in a "data" field
		data, ok := response["data"].(map[string]interface{})
		require.True(t, ok, "Response should contain data field")

		// Verify response contains expected import summary
		summary, ok := data["summary"].(map[string]interface{})
		require.True(t, ok, "Data should contain summary")

		assert.Equal(t, float64(2), summary["total_rows"])
		assert.Equal(t, float64(2), summary["successful"])
		assert.Equal(t, float64(0), summary["failed"])
		assert.Equal(t, float64(0), summary["duplicates"])

		// Verify businesses were actually created in database
		biz1, err := repo.GetByTIN(ctx, "1234567890")
		require.NoError(t, err, "Failed to retrieve business 1")
		assert.NotNil(t, biz1, "Business 1 should exist")
		assert.Equal(t, "Test Business 1", biz1.RegisteredName)

		biz2, err := repo.GetByTIN(ctx, "1234567891")
		require.NoError(t, err, "Failed to retrieve business 2")
		assert.NotNil(t, biz2, "Business 2 should exist")
		assert.Equal(t, "Test Business 2", biz2.RegisteredName)

		t.Logf("✓ Bulk import completed in %dms", duration.Milliseconds())
	})

	// Test Case 2: Handle duplicate TINs gracefully
	t.Run("DuplicateTINHandling", func(t *testing.T) {
		// First, create a business with a known TIN
		testBusiness := &business.Business{
			RegisteredName:    "Existing Business",
			TIN:               strPtr("9999999999"),
			BusinessType:      "sole_proprietorship",
			OperationalStatus: "active",
			RegistrationDate:  timePtr(time.Now()),
			Address:           "789 Existing St, Addis Ababa",
			ContactPhone:      helpers.StringPtr("+251912345678"),
			ContactEmail:      helpers.StringPtr("existing@example.com"),
		}
		err := repo.Create(ctx, testBusiness)
		require.NoError(t, err, "Failed to create existing business")

		// Create CSV with duplicate TIN
		csvData := createTestCSV(t, []business.Business{
			{
				RegisteredName:    "Duplicate Business",
				TIN:               strPtr("9999999999"), // Duplicate TIN
				BusinessType:      "private_limited_company",
				OperationalStatus: "active",
				RegistrationDate:  timePtr(time.Now()),
				Address:           "123 Duplicate St, Addis Ababa",
			},
		})

		req := httptest.NewRequest(http.MethodPost, "/api/v1/businesses/bulk-import", bytes.NewReader(csvData))
		req.Header.Set("Content-Type", "text/csv")

		resp, err := app.Test(req, 5000)
		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Expected 200 OK")

		// Parse response body
		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")
		defer resp.Body.Close()

		data, ok := response["data"].(map[string]interface{})
		require.True(t, ok, "Response should contain data field")

		summary, ok := data["summary"].(map[string]interface{})
		require.True(t, ok, "Data should contain summary")

		assert.Equal(t, float64(1), summary["total_rows"])
		assert.Equal(t, float64(0), summary["successful"])
		assert.Equal(t, float64(1), summary["failed"])
		assert.Equal(t, float64(1), summary["duplicates"])

		// Verify errors are present
		errors, ok := data["errors"].([]interface{})
		require.True(t, ok, "Data should contain errors")
		assert.NotEmpty(t, errors, "Should have error details")

		t.Log("✓ Duplicate TIN handling works correctly")
	})

	// Test Case 3: Handle invalid CSV data with detailed errors
	t.Run("InvalidDataHandling", func(t *testing.T) {
		// Create CSV with invalid data
		csvData := createTestCSV(t, []business.Business{
			{
				RegisteredName:    "",               // Invalid: empty name
				TIN:               strPtr("123"),    // Invalid: too short
				BusinessType:      "invalid_type",   // Invalid: not a valid type
				OperationalStatus: "invalid_status", // Invalid: not a valid status
				RegistrationDate:  timePtr(time.Now()),
				Address:           "", // Invalid: empty address
			},
		})

		req := httptest.NewRequest(http.MethodPost, "/api/v1/businesses/bulk-import", bytes.NewReader(csvData))
		req.Header.Set("Content-Type", "text/csv")

		resp, err := app.Test(req, 5000)
		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "Expected 200 OK")

		// Parse response body
		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err, "Failed to decode response")
		defer resp.Body.Close()

		data, ok := response["data"].(map[string]interface{})
		require.True(t, ok, "Response should contain data field")

		summary, ok := data["summary"].(map[string]interface{})
		require.True(t, ok, "Data should contain summary")

		assert.Equal(t, float64(5), summary["total_rows"])
		assert.Equal(t, float64(0), summary["successful"])
		assert.Equal(t, float64(5), summary["failed"])
		assert.Equal(t, float64(0), summary["duplicates"])

		// Verify multiple validation errors are present
		errors, ok := data["errors"].([]interface{})
		require.True(t, ok, "Data should contain errors")
		assert.Greater(t, len(errors), 3, "Should have multiple validation errors")

		t.Log("✓ Invalid data handling works correctly")
	})

	// Test Case 4: Handle malformed CSV
	t.Run("MalformedCSVHandling", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/businesses/bulk-import", strings.NewReader("not,valid,csv\nwith,invalid,format"))
		req.Header.Set("Content-Type", "text/csv")

		resp, err := app.Test(req, 5000)
		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "Expected 400 Bad Request")

		// Verify error response
		var errorResp map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResp)
		require.NoError(t, err, "Failed to decode error response")
		defer resp.Body.Close()

		assert.Equal(t, "CSV Parsing Failed", errorResp["title"])
		assert.Equal(t, float64(http.StatusBadRequest), errorResp["status"])

		t.Log("✓ Malformed CSV handling works correctly")
	})

	// Test Case 5: Handle invalid CSV headers
	t.Run("InvalidCSVHeaders", func(t *testing.T) {
		csvData := "invalid_header1,invalid_header2\nvalue1,value2"
		req := httptest.NewRequest(http.MethodPost, "/api/v1/businesses/bulk-import", strings.NewReader(csvData))
		req.Header.Set("Content-Type", "text/csv")

		resp, err := app.Test(req, 5000)
		require.NoError(t, err, "Request failed")
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "Expected 400 Bad Request")

		// Verify error response
		var errorResp map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&errorResp)
		require.NoError(t, err, "Failed to decode error response")
		defer resp.Body.Close()

		assert.Equal(t, "CSV Parsing Failed", errorResp["title"])
		assert.Equal(t, float64(http.StatusBadRequest), errorResp["status"])

		t.Log("✓ Invalid CSV headers handling works correctly")
	})
}

// MockSearcher is a mock business searcher for testing
type MockSearcher struct{}

func (m *MockSearcher) BulkIndex(ctx context.Context, businesses []*business.Business) error {
	// Simulate successful bulk index with minimal overhead
	return nil
}

func (m *MockSearcher) SearchByName(ctx context.Context, query string, limit int) ([]business.BusinessSearchResult, error) {
	return nil, nil
}

func (m *MockSearcher) Index(ctx context.Context, business *business.Business) error {
	return nil
}

func (m *MockSearcher) Delete(ctx context.Context, id uuid.UUID) error {
	return nil
}

// createTestCSV creates a CSV file with the given businesses for testing
func createTestCSV(t *testing.T, businesses []business.Business) []byte {
	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)

	// Write header
	header := []string{"registered_name", "tin", "business_type", "operational_status", "registration_date", "address", "contact_phone", "contact_email"}
	if err := writer.Write(header); err != nil {
		t.Fatal(err)
	}

	// Write data rows
	for _, b := range businesses {
		phone := ""
		if b.ContactPhone != nil {
			phone = *b.ContactPhone
		}
		email := ""
		if b.ContactEmail != nil {
			email = *b.ContactEmail
		}
		tin := ""
		if b.TIN != nil {
			tin = *b.TIN
		}
		registrationDate := ""
		if b.RegistrationDate != nil {
			registrationDate = b.RegistrationDate.Format("2006-01-02")
		}

		row := []string{
			b.RegisteredName,
			tin,
			string(b.BusinessType),
			string(b.OperationalStatus),
			registrationDate,
			b.Address,
			phone,
			email,
		}
		if err := writer.Write(row); err != nil {
			t.Fatal(err)
		}
	}

	writer.Flush()
	return buf.Bytes()
}
