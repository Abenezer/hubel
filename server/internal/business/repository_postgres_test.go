package business

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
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
		TIN:               stringPtr("1234567890"),
		RegisteredName:    "Test Business PLC",
		TradeName:         stringPtr("Test Co"),
		BusinessType:      PrivateLimitedCompany,
		OperationalStatus: Active,
		RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
		Address:           "123 Test Street, Addis Ababa",
		ContactPhone:      stringPtr("+251911234567"),
		ContactEmail:      stringPtr("test@business.et"),
	}

	err = repo.Create(ctx, testBusiness)
	require.NoError(t, err, "Failed to create test business")

	t.Run("GetByTIN_ExistingBusiness", func(t *testing.T) {
		// Test retrieving existing business by TIN
		business, err := repo.GetByTIN(ctx, "1234567890")

		require.NoError(t, err, "GetByTIN should not return error for existing TIN")
		require.NotNil(t, business, "Business should not be nil")

		// Verify all fields match
		require.NotNil(t, business.TIN)
		assert.Equal(t, "1234567890", *business.TIN)
		assert.Equal(t, "Test Business PLC", business.RegisteredName)
		assert.Equal(t, "Test Co", *business.TradeName)
		assert.Equal(t, PrivateLimitedCompany, business.BusinessType)
		assert.Equal(t, Active, business.OperationalStatus)
		require.NotNil(t, business.RegistrationDate)
		assert.Equal(t, time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC), *business.RegistrationDate)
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

func TestPostgresRepository_Update(t *testing.T) {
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

	// Create test business for update
	testBusiness := &Business{
		TIN:               stringPtr("1234567890"),
		RegisteredName:    "Original Business PLC",
		TradeName:         stringPtr("Original Co"),
		BusinessType:      PrivateLimitedCompany,
		OperationalStatus: Active,
		RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
		Address:           "123 Original Street, Addis Ababa",
		ContactPhone:      stringPtr("+251911234567"),
		ContactEmail:      stringPtr("original@business.et"),
	}

	err = repo.Create(ctx, testBusiness)
	require.NoError(t, err, "Failed to create test business")

	t.Run("Update_ValidChanges", func(t *testing.T) {
		// Modify the business
		testBusiness.RegisteredName = "Updated Business PLC"
		testBusiness.TradeName = stringPtr("Updated Co")
		testBusiness.BusinessType = PrivateLimitedCompany
		testBusiness.Address = "456 Updated Street, Addis Ababa"
		testBusiness.ContactPhone = stringPtr("+251922345678")
		testBusiness.ContactEmail = stringPtr("updated@business.et")

		// Store original timestamps for verification
		originalCreatedAt := testBusiness.CreatedAt
		originalUpdatedAt := testBusiness.UpdatedAt

		// Update the business
		err := repo.Update(ctx, testBusiness)
		require.NoError(t, err, "Update should not return error for valid changes")

		// Retrieve the updated business
		updatedBusiness, err := repo.GetByID(ctx, testBusiness.ID)
		require.NoError(t, err, "Failed to retrieve updated business")

		// Verify all fields were updated correctly
		require.NotNil(t, updatedBusiness.TIN)
		assert.Equal(t, "1234567890", *updatedBusiness.TIN, "TIN should remain unchanged")
		assert.Equal(t, "Updated Business PLC", updatedBusiness.RegisteredName)
		assert.Equal(t, "Updated Co", *updatedBusiness.TradeName)
		assert.Equal(t, PrivateLimitedCompany, updatedBusiness.BusinessType)
		assert.Equal(t, "456 Updated Street, Addis Ababa", updatedBusiness.Address)
		assert.Equal(t, "+251922345678", *updatedBusiness.ContactPhone)
		assert.Equal(t, "updated@business.et", *updatedBusiness.ContactEmail)

		// Verify timestamps
		assert.Equal(t, originalCreatedAt, updatedBusiness.CreatedAt, "CreatedAt should not change")
		assert.True(t, updatedBusiness.UpdatedAt.After(originalUpdatedAt), "UpdatedAt should be updated")
		assert.True(t, updatedBusiness.UpdatedAt.Before(time.Now().Add(1*time.Minute)), "UpdatedAt should be recent")
	})

	t.Run("Update_TINImmutability", func(t *testing.T) {
		// Try to change the TIN
		testBusiness.TIN = stringPtr("9999999999")

		// Update should fail
		err := repo.Update(ctx, testBusiness)
		assert.Error(t, err, "Update should return error for TIN change")
		assert.Equal(t, ErrImmutableField, err, "Error should be ErrImmutableField")

		// Verify TIN wasn't actually changed in database
		unchangedBusiness, err := repo.GetByID(ctx, testBusiness.ID)
		require.NoError(t, err, "Failed to retrieve business")
		require.NotNil(t, unchangedBusiness.TIN)
		assert.Equal(t, "1234567890", *unchangedBusiness.TIN, "TIN should remain unchanged in database")
	})

	t.Run("Update_NonExistentBusiness", func(t *testing.T) {
		// Try to update a non-existent business
		nonExistentID := uuid.New()
		nonExistentBusiness := &Business{
			ID:                nonExistentID,
			TIN:               stringPtr("9999999999"),
			RegisteredName:    "Non-existent Business",
			BusinessType:      PrivateLimitedCompany,
			OperationalStatus: Active,
			RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
			Address:           "Non-existent Address",
			ContactEmail:      stringPtr("nonexistent@business.et"),
		}

		err := repo.Update(ctx, nonExistentBusiness)
		assert.Error(t, err, "Update should return error for non-existent business")
		assert.Equal(t, ErrNotFound, err, "Error should be ErrNotFound")
	})

	t.Run("Update_OptimisticLocking", func(t *testing.T) {
		// Get the current business to capture its updated_at timestamp
		currentBusiness, err := repo.GetByID(ctx, testBusiness.ID)
		require.NoError(t, err, "Failed to retrieve current business")

		// Create a modified version with outdated timestamp
		outdatedBusiness := &Business{
			ID:                currentBusiness.ID,
			TIN:               currentBusiness.TIN,
			RegisteredName:    "Outdated Update Attempt",
			TradeName:         currentBusiness.TradeName,
			BusinessType:      currentBusiness.BusinessType,
			OperationalStatus: currentBusiness.OperationalStatus,
			RegistrationDate:  currentBusiness.RegistrationDate,
			Address:           currentBusiness.Address,
			ContactPhone:      currentBusiness.ContactPhone,
			ContactEmail:      currentBusiness.ContactEmail,
			CreatedAt:         currentBusiness.CreatedAt,
			UpdatedAt:         currentBusiness.UpdatedAt.Add(-1 * time.Hour), // Outdated timestamp
		}

		// First, make a legitimate update to change the timestamp in database
		currentBusiness.RegisteredName = "Intermediate Update"
		err = repo.Update(ctx, currentBusiness)
		require.NoError(t, err, "Legitimate update should succeed")

		// Now try to update with the outdated timestamp
		err = repo.Update(ctx, outdatedBusiness)
		assert.Error(t, err, "Update should return error for outdated timestamp")
		assert.Equal(t, ErrConflict, err, "Error should be ErrConflict for optimistic locking")
	})

	t.Run("Update_ValidationErrors", func(t *testing.T) {
		// Try to update with invalid data
		invalidBusiness := &Business{
			ID:                testBusiness.ID,
			TIN:               stringPtr("1234567890"),
			RegisteredName:    "", // Empty required field
			BusinessType:      PrivateLimitedCompany,
			OperationalStatus: Active,
			RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
			Address:           "",                         // Empty required field
			ContactEmail:      stringPtr("invalid-email"), // Invalid email
		}

		err := repo.Update(ctx, invalidBusiness)
		assert.Error(t, err, "Update should return error for invalid data")
		assert.Contains(t, err.Error(), "validation", "Error should mention validation")
	})
}

func TestRepositoryRoundTripsDirectoryRow(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping unit test in short mode")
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

	conn, err := db.Acquire(ctx)
	require.NoError(t, err, "Failed to acquire database connection")
	defer conn.Release()

	repo := NewPostgresRepository(conn.Conn())

	directoryID := uuid.New()
	_, err = conn.Conn().Exec(ctx, `
		INSERT INTO businesses (
			id, tin, registered_name, trade_name, business_type, operational_status,
			registration_date, address, website, data_source, quality_flags
		) VALUES ($1, NULL, 'AARAN HOTEL', NULL, 'other', 'unknown', NULL,
			'Bole, Addis Ababa', 'https://example.test/aaran', 'addisbiz',
			'{"phone_missing": true}'::jsonb)
	`, directoryID)
	require.NoError(t, err, "Failed to insert directory row")

	_, err = conn.Conn().Exec(ctx, `
		INSERT INTO business_sources (business_id, source, trust_rank_at_link, link_method, status)
		VALUES ($1, 'addisbiz', 40, 'name', 'active')
	`, directoryID)
	require.NoError(t, err, "Failed to insert business source")

	got, err := repo.GetByID(ctx, directoryID)
	require.NoError(t, err, "GetByID should return the directory row")
	require.NotNil(t, got)

	assert.Equal(t, directoryID, got.ID)
	assert.Nil(t, got.TIN, "directory row should have a nil TIN")
	assert.Nil(t, got.RegistrationDate, "directory row should have a nil registration date")
	assert.Equal(t, "AARAN HOTEL", got.RegisteredName)
	assert.Equal(t, Other, got.BusinessType)
	assert.Equal(t, Unknown, got.OperationalStatus)
	assert.Equal(t, "Bole, Addis Ababa", got.Address)
	require.NotNil(t, got.Website)
	assert.Equal(t, "https://example.test/aaran", *got.Website)
	assert.Equal(t, "addisbiz", got.DataSource)
	assert.Equal(t, []string{"addisbiz"}, got.Sources)
	assert.Equal(t, true, got.QualityFlags["phone_missing"])
	assert.Nil(t, got.PaidUpCapital)
	assert.Nil(t, got.MergedInto)
}

func TestRepositoryCreateWritesManualSourcePhoneAndNormalizedName(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping unit test in short mode")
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

	require.NoError(t, database.RunMigrations(db), "Failed to run migrations")

	repo := NewPostgresRepository(db)

	created := &Business{
		TIN:               stringPtr("1111111111"),
		RegisteredName:    "Manual Hotel",
		BusinessType:      PrivateLimitedCompany,
		OperationalStatus: Active,
		RegistrationDate:  timePtr(time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)),
		Address:           "Bole, Addis Ababa",
		ContactPhone:      stringPtr("+251 911 222 333"),
	}
	require.NoError(t, repo.Create(ctx, created))

	bulk := []*Business{{
		TIN:               stringPtr("2222222222"),
		RegisteredName:    "Bulk Trading",
		BusinessType:      SoleProprietorship,
		OperationalStatus: Active,
		RegistrationDate:  timePtr(time.Date(2021, 2, 20, 0, 0, 0, 0, time.UTC)),
		Address:           "Kirkos, Addis Ababa",
		ContactPhone:      stringPtr("0911-444-555"),
	}}
	errs := repo.BulkCreate(ctx, bulk)
	require.Len(t, errs, 1)
	require.NoError(t, errs[0])

	for _, tc := range []struct {
		id         uuid.UUID
		normalized string
		number     string
		digits     string
	}{
		{id: created.ID, normalized: "manual hotel", number: "+251 911 222 333", digits: "251911222333"},
		{id: bulk[0].ID, normalized: "bulk trading", number: "0911-444-555", digits: "0911444555"},
	} {
		var rank int
		var method string
		require.NoError(t, db.QueryRow(ctx, `
			SELECT trust_rank_at_link, link_method
			FROM business_sources
			WHERE business_id = $1 AND source = 'manual'`, tc.id).Scan(&rank, &method))
		assert.Equal(t, 30, rank)
		assert.Equal(t, "manual", method)

		var kind, source, number, normalized string
		var primary bool
		require.NoError(t, db.QueryRow(ctx, `
			SELECT kind, source, number, normalized, is_primary
			FROM business_phones
			WHERE business_id = $1`, tc.id).Scan(&kind, &source, &number, &normalized, &primary))
		assert.Equal(t, "other", kind)
		assert.Equal(t, "manual", source)
		assert.Equal(t, tc.number, number)
		assert.Equal(t, tc.digits, normalized)
		assert.True(t, primary)

		var storedNormalized string
		require.NoError(t, db.QueryRow(ctx,
			`SELECT normalized_name FROM businesses WHERE id = $1`, tc.id).Scan(&storedNormalized))
		assert.Equal(t, tc.normalized, storedNormalized)
	}
}

func TestRepositoryFollowsMergedInto(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping unit test in short mode")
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

	conn, err := db.Acquire(ctx)
	require.NoError(t, err, "Failed to acquire database connection")
	defer conn.Release()

	repo := NewPostgresRepository(conn.Conn())

	survivorID := uuid.New()
	loserID := uuid.New()

	_, err = conn.Conn().Exec(ctx, `
		INSERT INTO businesses (
			id, tin, registered_name, business_type, operational_status,
			registration_date, address, data_source
		) VALUES ($1, '1234567890', 'Survivor PLC', 'private_limited_company', 'active',
			'2020-01-15', 'Survivor Address', 'manual')
	`, survivorID)
	require.NoError(t, err, "Failed to insert survivor")

	_, err = conn.Conn().Exec(ctx, `
		INSERT INTO businesses (
			id, tin, registered_name, business_type, operational_status,
			registration_date, address, data_source, merged_into
		) VALUES ($1, '2222222222', 'Loser PLC', 'private_limited_company', 'active',
			'2020-01-15', 'Loser Address', 'manual', $2)
	`, loserID, survivorID)
	require.NoError(t, err, "Failed to insert merged loser")

	byID, err := repo.GetByID(ctx, loserID)
	require.NoError(t, err, "GetByID should follow merged_into")
	require.NotNil(t, byID)
	assert.Equal(t, survivorID, byID.ID)

	byTIN, err := repo.GetByTIN(ctx, "2222222222")
	require.NoError(t, err, "GetByTIN should follow merged_into")
	require.NotNil(t, byTIN)
	assert.Equal(t, survivorID, byTIN.ID)
}

// stringPtr is a helper function to create string pointers
func stringPtr(s string) *string {
	return &s
}
