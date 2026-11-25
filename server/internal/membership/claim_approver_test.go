package membership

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

func TestApproveClaimLinksOwnerSourceAndPhone(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping unit test in short mode")
	}

	ctx := context.Background()
	pgContainer, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("hubel_claim_test"),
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

	pool, err := database.NewDatabase(connStr, database.Config{
		MaxOpenConns:    5,
		MaxIdleConns:    2,
		ConnMaxLifetime: 5 * time.Minute,
	})
	require.NoError(t, err, "Failed to connect to database")
	defer pool.Close()
	require.NoError(t, database.RunMigrations(pool), "Failed to run migrations")

	var businessID uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `
		INSERT INTO businesses (registered_name, business_type, operational_status, address, contact_phone)
		VALUES ('CLAIMED BUSINESS', 'other', 'unknown', 'Addis Ababa', '+251 911 555 777')
		RETURNING id`).Scan(&businessID))

	claimsRepo := NewPostgresClaimsRepository(pool)
	membershipsRepo := NewPostgresMembershipsRepository(pool)
	claim := &Claim{
		BusinessID:      businessID,
		RequesterUserID: "owner-user",
		Status:          "pending",
		RequestedAt:     time.Now().UTC(),
	}
	require.NoError(t, claimsRepo.Create(ctx, claim))

	service := NewClaimReviewService(claimsRepo, membershipsRepo, NewPostgresClaimApprover(pool))
	response, err := service.ReviewClaim(ctx, &ReviewClaimRequest{
		ClaimID:          claim.ID,
		Decision:         "approve",
		ReviewedByUserID: "admin-user",
	})
	require.NoError(t, err)
	require.NotNil(t, response.Claim)
	assert.Equal(t, "approved", response.Claim.Status)

	var memberRole string
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT role FROM memberships WHERE business_id = $1 AND user_id = 'owner-user'`,
		businessID).Scan(&memberRole))
	assert.Equal(t, "owner", memberRole)

	var rank int
	var method, status string
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT trust_rank_at_link, link_method, status
		FROM business_sources
		WHERE business_id = $1 AND source = 'owner'`, businessID).
		Scan(&rank, &method, &status))
	assert.Equal(t, 10, rank)
	assert.Equal(t, "claim", method)
	assert.Equal(t, "active", status)

	var kind, number, normalized, source string
	var primary bool
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT kind, number, normalized, source, is_primary
		FROM business_phones
		WHERE business_id = $1 AND source = 'owner'`, businessID).
		Scan(&kind, &number, &normalized, &source, &primary))
	assert.Equal(t, "other", kind)
	assert.Equal(t, "+251 911 555 777", number)
	assert.Equal(t, "251911555777", normalized)
	assert.Equal(t, "owner", source)
	assert.True(t, primary)
}
