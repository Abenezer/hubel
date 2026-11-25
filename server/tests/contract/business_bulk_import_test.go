package contract

import (
	"bytes"
	"context"
	"encoding/csv"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"hubel/server/internal/business"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/api/handlers"
)

// strPtr returns a pointer to the string value
func strPtr(s string) *string {
	return &s
}

// timePtr returns a pointer to the time value
func timePtr(t time.Time) *time.Time {
	return &t
}

// MockRepository is a mock business repository for testing
type MockRepository struct{}

func (m *MockRepository) BulkCreate(ctx context.Context, businesses []*business.Business) []error {
	results := make([]error, len(businesses))
	for i, b := range businesses {
		if b.TIN != nil && *b.TIN == "1234567890" {
			results[i] = business.ErrDuplicateTIN
		} else {
			results[i] = nil
		}
	}
	return results
}

func (m *MockRepository) GetByTIN(ctx context.Context, tin string) (*business.Business, error) {
	if tin == "1234567890" {
		return &business.Business{TIN: strPtr(tin)}, nil
	}
	return nil, business.ErrNotFound
}

func (m *MockRepository) Create(ctx context.Context, business *business.Business) error {
	return nil
}

func (m *MockRepository) GetByID(ctx context.Context, id uuid.UUID) (*business.Business, error) {
	return nil, business.ErrNotFound
}

func (m *MockRepository) Update(ctx context.Context, business *business.Business) error {
	return nil
}

func (m *MockRepository) SoftDelete(ctx context.Context, id uuid.UUID) error {
	return nil
}

func (m *MockRepository) List(ctx context.Context, opts business.ListOptions) ([]business.Business, int64, error) {
	return nil, 0, nil
}

// MockSearcher is a mock business searcher
type MockSearcher struct{}

func (m *MockSearcher) BulkIndex(ctx context.Context, businesses []*business.Business) error {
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

// TestBulkImportContract tests the bulk import contract
func TestBulkImportContract(t *testing.T) {
	// Create handler with mock dependencies
	repo := &MockRepository{}
	searcher := &MockSearcher{}
	businessHandler := handlers.NewBusinessHandler(repo, searcher)

	// Create Fiber app
	app := fiber.New()
	app.Post("/businesses/bulk-import", businessHandler.BulkImportBusinesses)

	t.Run("should return 400 when CSV is malformed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/businesses/bulk-import", strings.NewReader("invalid csv data"))
		req.Header.Set("Content-Type", "text/csv")

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
		defer resp.Body.Close()
	})

	t.Run("should return 400 when CSV headers are invalid", func(t *testing.T) {
		csvData := "invalid_header1,invalid_header2\nvalue1,value2"
		req := httptest.NewRequest(http.MethodPost, "/businesses/bulk-import", strings.NewReader(csvData))
		req.Header.Set("Content-Type", "text/csv")

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
		defer resp.Body.Close()
	})

	t.Run("should return 200 and process valid CSV data", func(t *testing.T) {
		// Create CSV with valid data including all required fields
		csvData := createTestCSV(t, []business.Business{
			{
				RegisteredName:    "Test Business 1",
				TIN:               strPtr("1234567890"),
				BusinessType:      "sole_proprietorship",
				OperationalStatus: "active",
				RegistrationDate:  timePtr(time.Now()),
				Address:           "123 Main St, Addis Ababa",
				ContactPhone:      strPtr("+251912345678"),
				ContactEmail:      strPtr("test1@example.com"),
			},
			{
				RegisteredName:    "Test Business 2",
				TIN:               strPtr("1234567891"),
				BusinessType:      "private_limited_company",
				OperationalStatus: "active",
				RegistrationDate:  timePtr(time.Now()),
				Address:           "456 Oak Ave, Addis Ababa",
				ContactPhone:      strPtr("+251987654321"),
				ContactEmail:      strPtr("test2@example.com"),
			},
		})

		req := httptest.NewRequest(http.MethodPost, "/businesses/bulk-import", bytes.NewReader(csvData))
		req.Header.Set("Content-Type", "text/csv")

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		// Verify response contains import summary
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Contains(t, string(body), "total_rows")
		assert.Contains(t, string(body), "successful")
		assert.Contains(t, string(body), "failed")
		assert.Contains(t, string(body), "duplicates")
	})

	t.Run("should return 200 and handle duplicate TINs gracefully", func(t *testing.T) {
		// Create CSV with duplicate TIN
		csvData := createTestCSV(t, []business.Business{
			{RegisteredName: "Test Business 1", TIN: strPtr("1234567890"), BusinessType: "sole_proprietorship", OperationalStatus: "active"},
			{RegisteredName: "Test Business 2", TIN: strPtr("1234567890"), BusinessType: "private_limited_company", OperationalStatus: "active"}, // Duplicate TIN
		})

		req := httptest.NewRequest(http.MethodPost, "/businesses/bulk-import", bytes.NewReader(csvData))
		req.Header.Set("Content-Type", "text/csv")

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		// Verify response contains error details for duplicates
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Contains(t, string(body), "duplicates")
	})

	t.Run("should return 200 and handle invalid rows with detailed errors", func(t *testing.T) {
		// Create CSV with some invalid data
		csvData := createTestCSV(t, []business.Business{
			{RegisteredName: "Test Business 1", TIN: strPtr("1234567890"), BusinessType: "sole_proprietorship", OperationalStatus: "active"},
			{RegisteredName: "", TIN: strPtr("invalid-tin"), BusinessType: "INVALID", OperationalStatus: "INVALID"}, // Invalid data
		})

		req := httptest.NewRequest(http.MethodPost, "/businesses/bulk-import", bytes.NewReader(csvData))
		req.Header.Set("Content-Type", "text/csv")

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		// Verify response contains error details
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Contains(t, string(body), "errors")
		assert.Contains(t, string(body), "row")
	})
}

// createTestCSV creates a CSV file with the given businesses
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
		if b.ContactPhone != nil && *b.ContactPhone != "" {
			phone = *b.ContactPhone
		}
		email := ""
		if b.ContactEmail != nil && *b.ContactEmail != "" {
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
