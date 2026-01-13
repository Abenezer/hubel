package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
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

// stringPtr is a helper function to create string pointers
func stringPtr(s string) *string {
	return &s
}

// TestBusinessConcurrentUpdate_Integration validates the concurrent update handling
func TestBusinessConcurrentUpdate_Integration(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	ctx := context.Background()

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

	connStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err, "Failed to get connection string")

	db, err := database.NewDatabase(connStr, database.Config{
		MaxOpenConns:    5,
		MaxIdleConns:    2,
		ConnMaxLifetime: 5 * time.Minute,
	})
	require.NoError(t, err, "Failed to connect to database")
	defer db.Close()

	err = database.RunMigrations(db)
	require.NoError(t, err, "Failed to run migrations")

	repo := business.NewPostgresRepository(db)

	t.Run("should handle concurrent updates with optimistic locking", func(t *testing.T) {
		app := fiber.New()

		_, _ = db.Exec(ctx, "DELETE FROM businesses WHERE tin = $1", "1234567890")

		existingBusiness := &business.Business{
			TIN:               "1234567890",
			RegisteredName:    "Original Business PLC",
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC),
			Address:           "123 Original Street, Addis Ababa",
			ContactEmail:      stringPtr("original@business.et"),
		}

		err = repo.Create(ctx, existingBusiness)
		require.NoError(t, err)
		defer func() {
			_, _ = db.Exec(ctx, "DELETE FROM businesses WHERE tin = $1", existingBusiness.TIN)
		}()

		handler := handlers.NewBusinessHandler(repo, nil)
		app.Put("/businesses/:id", handler.UpdateBusiness)

		currentBusiness, err := repo.GetByID(ctx, existingBusiness.ID)
		require.NoError(t, err)

		results := make(chan struct {
			statusCode int
			error      error
		}, 2)

		var wg sync.WaitGroup
		wg.Add(2)

		go func() {
			defer wg.Done()

			updateRequest := map[string]interface{}{
				"registered_name":    "Updated Business PLC - Request 1",
				"business_type":      "private_limited_company",
				"operational_status": "active",
				"registration_date":  "2020-01-15",
				"address":            "456 Updated Street, Addis Ababa",
				"contact_email":      "updated1@business.et",
				"updated_at":         currentBusiness.UpdatedAt.Format(time.RFC3339),
			}

			bodyBytes, err := json.Marshal(updateRequest)
			require.NoError(t, err)

			req := httptest.NewRequest("PUT", "/businesses/"+existingBusiness.ID.String(), bytes.NewReader(bodyBytes))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			if err != nil {
				results <- struct {
					statusCode int
					error      error
				}{
					statusCode: 0,
					error:      err,
				}
				return
			}
			defer resp.Body.Close()

			results <- struct {
				statusCode int
				error      error
			}{
				statusCode: resp.StatusCode,
				error:      nil,
			}
		}()

		go func() {
			defer wg.Done()

			updateRequest := map[string]interface{}{
				"registered_name":    "Updated Business PLC - Request 2",
				"business_type":      "private_limited_company",
				"operational_status": "active",
				"registration_date":  "2020-01-15",
				"address":            "789 Updated Avenue, Addis Ababa",
				"contact_email":      "updated2@business.et",
				"updated_at":         currentBusiness.UpdatedAt.Add(-1 * time.Hour).Format(time.RFC3339),
			}

			bodyBytes, err := json.Marshal(updateRequest)
			require.NoError(t, err)

			req := httptest.NewRequest("PUT", "/businesses/"+existingBusiness.ID.String(), bytes.NewReader(bodyBytes))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			if err != nil {
				results <- struct {
					statusCode int
					error      error
				}{
					statusCode: 0,
					error:      err,
				}
				return
			}
			defer resp.Body.Close()

			results <- struct {
				statusCode int
				error      error
			}{
				statusCode: resp.StatusCode,
				error:      nil,
			}
		}()

		wg.Wait()
		close(results)

		var statusCodes []int
		for result := range results {
			if result.error != nil {
				t.Logf("Error in concurrent request: %v", result.error)
			}
			if result.statusCode != 0 {
				statusCodes = append(statusCodes, result.statusCode)
			}
		}

		assert.Equal(t, 2, len(statusCodes), "Should have two responses")

		successCount := 0
		conflictCount := 0
		for _, code := range statusCodes {
			if code == http.StatusOK {
				successCount++
			} else if code == http.StatusConflict {
				conflictCount++
			}
		}

		assert.Equal(t, 1, successCount, "One request should succeed")
		assert.Equal(t, 1, conflictCount, "One request should fail with conflict")
	})

	t.Run("should handle multiple concurrent updates with only one succeeding", func(t *testing.T) {
		app := fiber.New()

		_, _ = db.Exec(ctx, "DELETE FROM businesses WHERE tin = $1", "9876543210")

		existingBusiness := &business.Business{
			TIN:               "9876543210",
			RegisteredName:    "Concurrent Test Business PLC",
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  time.Date(2021, 2, 20, 0, 0, 0, 0, time.UTC),
			Address:           "100 Concurrent Street, Addis Ababa",
			ContactEmail:      stringPtr("concurrent@business.et"),
		}

		err = repo.Create(ctx, existingBusiness)
		require.NoError(t, err)
		defer func() {
			_, _ = db.Exec(ctx, "DELETE FROM businesses WHERE tin = $1", existingBusiness.TIN)
		}()

		handler := handlers.NewBusinessHandler(repo, nil)
		app.Put("/businesses/:id", handler.UpdateBusiness)

		currentBusiness, err := repo.GetByID(ctx, existingBusiness.ID)
		require.NoError(t, err)

		results := make(chan struct {
			statusCode int
			error      error
		}, 3)

		var wg sync.WaitGroup
		wg.Add(3)

		for i := 1; i <= 3; i++ {
			go func(requestNum int) {
				defer wg.Done()

				var updatedAt string
				if requestNum == 1 {
					updatedAt = currentBusiness.UpdatedAt.Format(time.RFC3339)
				} else {
					updatedAt = currentBusiness.UpdatedAt.Add(-1 * time.Hour).Format(time.RFC3339)
				}

				updateRequest := map[string]interface{}{
					"registered_name":    "Updated Business PLC - Request " + string(rune(48+requestNum)),
					"business_type":      "private_limited_company",
					"operational_status": "active",
					"registration_date":  "2021-02-20",
					"address":            "Concurrent Address " + string(rune(48+requestNum)) + ", Addis Ababa",
					"contact_email":      "concurrent" + string(rune(48+requestNum)) + "@business.et",
					"updated_at":         updatedAt,
				}

				bodyBytes, err := json.Marshal(updateRequest)
				require.NoError(t, err)

				req := httptest.NewRequest("PUT", "/businesses/"+existingBusiness.ID.String(), bytes.NewReader(bodyBytes))
				req.Header.Set("Content-Type", "application/json")
				resp, err := app.Test(req)
				if err != nil {
					results <- struct {
						statusCode int
						error      error
					}{
						statusCode: 0,
						error:      err,
					}
					return
				}
				defer resp.Body.Close()

				results <- struct {
					statusCode int
					error      error
				}{
					statusCode: resp.StatusCode,
					error:      nil,
				}
			}(i)
		}

		wg.Wait()
		close(results)

		var statusCodes []int
		for result := range results {
			if result.error != nil {
				t.Logf("Error in concurrent request: %v", result.error)
			}
			if result.statusCode != 0 {
				statusCodes = append(statusCodes, result.statusCode)
			}
		}

		assert.Equal(t, 3, len(statusCodes), "Should have three responses")

		successCount := 0
		conflictCount := 0
		for _, code := range statusCodes {
			if code == http.StatusOK {
				successCount++
			} else if code == http.StatusConflict {
				conflictCount++
			}
		}

		assert.Equal(t, 1, successCount, "Only one request should succeed")
		assert.Equal(t, 2, conflictCount, "Two requests should fail with conflict")
	})

	t.Run("should handle concurrent updates with correct timestamp succeeding", func(t *testing.T) {
		app := fiber.New()

		_, _ = db.Exec(ctx, "DELETE FROM businesses WHERE tin = $1", "5555555555")

		existingBusiness := &business.Business{
			TIN:               "5555555555",
			RegisteredName:    "Timestamp Test Business PLC",
			BusinessType:      business.PrivateLimitedCompany,
			OperationalStatus: business.Active,
			RegistrationDate:  time.Date(2022, 3, 25, 0, 0, 0, 0, time.UTC),
			Address:           "555 Timestamp Street, Addis Ababa",
			ContactEmail:      stringPtr("timestamp@business.et"),
		}

		err = repo.Create(ctx, existingBusiness)
		require.NoError(t, err)
		defer func() {
			_, _ = db.Exec(ctx, "DELETE FROM businesses WHERE tin = $1", existingBusiness.TIN)
		}()

		handler := handlers.NewBusinessHandler(repo, nil)
		app.Put("/businesses/:id", handler.UpdateBusiness)

		currentBusiness, err := repo.GetByID(ctx, existingBusiness.ID)
		require.NoError(t, err)

		results := make(chan struct {
			statusCode int
			error      error
		}, 2)

		var wg sync.WaitGroup
		wg.Add(2)

		go func() {
			defer wg.Done()

			updateRequest := map[string]interface{}{
				"registered_name":    "Updated Business PLC - Outdated",
				"business_type":      "private_limited_company",
				"operational_status": "active",
				"registration_date":  "2022-03-25",
				"address":            "Outdated Address, Addis Ababa",
				"contact_email":      "outdated@business.et",
				"updated_at":         currentBusiness.UpdatedAt.Add(-1 * time.Hour).Format(time.RFC3339),
			}

			bodyBytes, err := json.Marshal(updateRequest)
			require.NoError(t, err)

			req := httptest.NewRequest("PUT", "/businesses/"+existingBusiness.ID.String(), bytes.NewReader(bodyBytes))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			if err != nil {
				results <- struct {
					statusCode int
					error      error
				}{
					statusCode: 0,
					error:      err,
				}
				return
			}
			defer resp.Body.Close()

			results <- struct {
				statusCode int
				error      error
			}{
				statusCode: resp.StatusCode,
				error:      nil,
			}
		}()

		go func() {
			defer wg.Done()

			updateRequest := map[string]interface{}{
				"registered_name":    "Updated Business PLC - Correct",
				"business_type":      "private_limited_company",
				"operational_status": "active",
				"registration_date":  "2022-03-25",
				"address":            "Correct Address, Addis Ababa",
				"contact_email":      "correct@business.et",
				"updated_at":         currentBusiness.UpdatedAt.Format(time.RFC3339),
			}

			bodyBytes, err := json.Marshal(updateRequest)
			require.NoError(t, err)

			req := httptest.NewRequest("PUT", "/businesses/"+existingBusiness.ID.String(), bytes.NewReader(bodyBytes))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			if err != nil {
				results <- struct {
					statusCode int
					error      error
				}{
					statusCode: 0,
					error:      err,
				}
				return
			}
			defer resp.Body.Close()

			results <- struct {
				statusCode int
				error      error
			}{
				statusCode: resp.StatusCode,
				error:      nil,
			}
		}()

		wg.Wait()
		close(results)

		var statusCodes []int
		for result := range results {
			if result.error != nil {
				t.Logf("Error in concurrent request: %v", result.error)
			}
			if result.statusCode != 0 {
				statusCodes = append(statusCodes, result.statusCode)
			}
		}

		assert.Equal(t, 2, len(statusCodes), "Should have two responses")

		successCount := 0
		conflictCount := 0
		for _, code := range statusCodes {
			if code == http.StatusOK {
				successCount++
			} else if code == http.StatusConflict {
				conflictCount++
			}
		}

		assert.Equal(t, 1, successCount, "One request should succeed")
		assert.Equal(t, 1, conflictCount, "One request should fail with conflict")
	})
}

