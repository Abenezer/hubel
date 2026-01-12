package business

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"hubel/server/internal/database"
)

func TestPostgresRepository_GetByTIN(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping unit test in short mode")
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
	repo := NewPostgresRepository(conn.Conn())

	// Create test business for lookup
	testBusiness := &Business{
		TIN:              "1234567890",
		RegisteredName:   "Test Business PLC",
		TradeName:        stringPtr("Test Co"),
		BusinessType:     PrivateLimitedCompany,
		OperationalStatus: Active,
		RegistrationDate: time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC),
		Address:          "123 Test Street, Addis Ababa",
		ContactPhone:     stringPtr("+251911234567"),
		ContactEmail:     stringPtr("test@business.et"),
	}

	err = repo.Create(ctx, testBusiness)
	require.NoError(t, err, "Failed to create test business")

	t.Run("GetByTIN_ExistingBusiness", func(t *testing.T) {
		// Test retrieving existing business by TIN
		business, err := repo.GetByTIN(ctx, "1234567890")

		require.NoError(t, err, "GetByTIN should not return error for existing TIN")
		require.NotNil(t, business, "Business should not be nil")

		// Verify all fields match
		assert.Equal(t, "1234567890", business.TIN)
		assert.Equal(t, "Test Business PLC", business.RegisteredName)
		assert.Equal(t, "Test Co", *business.TradeName)
		assert.Equal(t, PrivateLimitedCompany, business.BusinessType)
		assert.Equal(t, Active, business.OperationalStatus)
		assert.Equal(t, time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC), business.RegistrationDate)
		assert.Equal(t, "123 Test Street, Addis Ababa", business.Address)
		assert.Equal(t, "+251911234567", *business.ContactPhone)
		assert.Equal(t, "test@business.et", *business.ContactEmail)

		// Verify timestamps are set
		assert.NotZero(t, business.CreatedAt)
		assert.NotZero(t, business.UpdatedAt)
		assert.Nil(t, business.DeletedAt)
	})

	t.Run("GetByTIN_NonExistentTIN", func(t *testing.T) {
		// Test retrieving non-existent TIN
		business, err := repo.GetByTIN(ctx, "9999999999")

		assert.Error(t, err, "GetByTIN should return error for non-existent TIN")
		assert.Equal(t, ErrNotFound, err, "Error should be ErrNotFound")
		assert.Nil(t, business, "Business should be nil for non-existent TIN")
	})

	t.Run("GetByTIN_SoftDeletedBusiness", func(t *testing.T) {
		// Soft delete the test business
		err := repo.SoftDelete(ctx, testBusiness.ID)
		require.NoError(t, err, "Failed to soft delete business")

		// Try to retrieve the soft-deleted business
		business, err := repo.GetByTIN(ctx, "1234567890")

		assert.Error(t, err, "GetByTIN should return error for soft-deleted business")
		assert.Equal(t, ErrNotFound, err, "Error should be ErrNotFound")
		assert.Nil(t, business, "Business should be nil for soft-deleted business")
	})
}

// stringPtr is a helper function to create string pointers
func stringPtr(s string) *string {
	return &s
}