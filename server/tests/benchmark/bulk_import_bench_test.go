package benchmark

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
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
)

// BenchmarkBulkImportThroughput benchmarks the bulk import throughput
// Tests the requirement of 10k+ records/minute throughput
func BenchmarkBulkImportThroughput(b *testing.B) {
	// Setup test dependencies
	repo := &MockRepository{}
	searcher := &MockSearcher{}
	businessHandler := handlers.NewBusinessHandler(repo, searcher)

	// Create Fiber app
	app := fiber.New()
	app.Post("/businesses/bulk-import", businessHandler.BulkImportBusinesses)

	// Test different batch sizes
	batchSizes := []int{100, 250, 500, 1000}

	for _, batchSize := range batchSizes {
		b.Run(fmt.Sprintf("BatchSize_%d", batchSize), func(b *testing.B) {
			// Generate test data
			csvData := generateTestCSV(batchSize)

			// Reset timer and start benchmark
			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				req := httptest.NewRequest(http.MethodPost, "/businesses/bulk-import", bytes.NewReader(csvData))
				req.Header.Set("Content-Type", "text/csv")

				resp, err := app.Test(req)
				require.NoError(b, err)
				assert.Equal(b, http.StatusOK, resp.StatusCode)
				if resp.Body != nil {
					_ = resp.Body.Close()
				}
			}

			// Calculate throughput
			recordsPerSecond := float64(batchSize*b.N) / b.Elapsed().Seconds()
			recordsPerMinute := recordsPerSecond * 60

			b.ReportMetric(recordsPerMinute, "records/minute")
			b.ReportMetric(b.Elapsed().Seconds()/float64(b.N), "seconds/op")
		})
	}
}

// BenchmarkBulkImportLargeDataset benchmarks import of 10k+ records
// Verifies the throughput requirement of ≥10k records/minute
func BenchmarkBulkImportLargeDataset(b *testing.B) {
	// Setup test dependencies
	repo := &MockRepository{}
	searcher := &MockSearcher{}
	businessHandler := handlers.NewBusinessHandler(repo, searcher)

	// Create Fiber app
	app := fiber.New()
	app.Post("/businesses/bulk-import", businessHandler.BulkImportBusinesses)

	// Generate 10k records
	const recordCount = 10000
	csvData := generateTestCSV(recordCount)

	b.ResetTimer()
	b.StartTimer()

	// Run the benchmark once (b.N = 1 for large dataset)
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodPost, "/businesses/bulk-import", bytes.NewReader(csvData))
		req.Header.Set("Content-Type", "text/csv")

		start := time.Now()
		resp, err := app.Test(req)
		duration := time.Since(start)

		require.NoError(b, err)
		assert.Equal(b, http.StatusOK, resp.StatusCode)
		if resp.Body != nil {
			_ = resp.Body.Close()
		}

		// Calculate throughput
		recordsPerMinute := float64(recordCount) / duration.Minutes()

		b.Logf("Imported %d records in %v", recordCount, duration)
		b.Logf("Throughput: %.0f records/minute", recordsPerMinute)

		// Verify throughput requirement
		if recordsPerMinute < 10000 {
			b.Errorf("Throughput requirement not met: %.0f records/minute < 10000 records/minute", recordsPerMinute)
		}
	}

	b.StopTimer()
}

// generateTestCSV generates CSV data with the specified number of records
func generateTestCSV(recordCount int) []byte {
	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)

	// Write header
	header := []string{"registered_name", "tin", "business_type", "operational_status", "registration_date", "address", "contact_phone", "contact_email"} //nolint:lll // header mirrors CSV contract
	if err := writer.Write(header); err != nil {
		panic(err)
	}

	// Generate test records
	for i := 0; i < recordCount; i++ {
		tin := fmt.Sprintf("%010d", i+1) // 10-digit TIN
		row := []string{
			fmt.Sprintf("Test Business %d", i+1),
			tin,
			"sole_proprietorship",
			"active",
			"2020-01-15",
			fmt.Sprintf("%d Main St, Addis Ababa", i+1),
			fmt.Sprintf("+2519123456%d", i%10),
			fmt.Sprintf("test%d@example.com", i+1),
		}
		if err := writer.Write(row); err != nil {
			panic(err)
		}
	}

	writer.Flush()
	return buf.Bytes()
}

// MockRepository is a mock business repository for benchmarking
type MockRepository struct{}

func (m *MockRepository) BulkCreate(ctx context.Context, businesses []*business.Business) []error {
	// Simulate successful bulk create with minimal overhead
	results := make([]error, len(businesses))
	for i := range businesses {
		results[i] = nil
	}
	return results
}

func (m *MockRepository) GetByTIN(ctx context.Context, tin string) (*business.Business, error) {
	// Return nil to simulate no duplicates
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

// MockSearcher is a mock business searcher for benchmarking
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
