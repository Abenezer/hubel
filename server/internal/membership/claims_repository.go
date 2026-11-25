package membership

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"hubel/server/internal/database"
)

// ClaimsRepository defines the interface for claim data access
type ClaimsRepository interface {
	// Create creates a new claim request
	Create(ctx context.Context, claim *Claim) error

	// GetByID retrieves a claim by ID
	GetByID(ctx context.Context, id uuid.UUID) (*Claim, error)

	// GetByBusinessID retrieves the active claim for a business (if any)
	GetByBusinessID(ctx context.Context, businessID uuid.UUID) (*Claim, error)

	// GetByRequester retrieves all claims for a user
	GetByRequester(ctx context.Context, userID string) ([]Claim, error)

	// UpdateStatus updates the status of a claim
	UpdateStatus(ctx context.Context, id uuid.UUID, status string, reviewedByUserID *string, rejectionReason *string) error

	// Revoke revokes a claim
	Revoke(ctx context.Context, id uuid.UUID) error
}

// Claim represents a business claim request
type Claim struct {
	ID               uuid.UUID
	BusinessID       uuid.UUID
	RequesterUserID  string
	Status           string
	RequestedAt      time.Time
	ReviewedAt       *time.Time
	ReviewedByUserID *string
	RejectionReason  *string
	RevokedAt        *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// PostgresClaimsRepository implements ClaimsRepository using PostgreSQL
type PostgresClaimsRepository struct {
	db      database.DBTX
	queries *database.Queries
}

// NewPostgresClaimsRepository creates a new PostgreSQL claims repository
func NewPostgresClaimsRepository(db database.DBTX) *PostgresClaimsRepository {
	return &PostgresClaimsRepository{
		db:      db,
		queries: database.New(db),
	}
}

// Create creates a new claim request
func (r *PostgresClaimsRepository) Create(ctx context.Context, claim *Claim) error {
	// Convert to database model
	params := database.CreateMembershipClaimParams{
		BusinessID:      pgtype.UUID{Bytes: claim.BusinessID, Valid: true},
		RequesterUserID: claim.RequesterUserID,
		Status:          claim.Status,
		RequestedAt:     pgtype.Timestamptz{Time: claim.RequestedAt, Valid: true},
	}

	// Create in database
	dbClaim, err := r.queries.CreateMembershipClaim(ctx, params)
	if err != nil {
		return err
	}

	// Update the claim with database-generated fields
	claim.ID = uuid.MustParse(dbClaim.ID.String())
	claim.CreatedAt = dbClaim.CreatedAt.Time
	claim.UpdatedAt = dbClaim.UpdatedAt.Time

	return nil
}

// GetByID retrieves a claim by ID
func (r *PostgresClaimsRepository) GetByID(ctx context.Context, id uuid.UUID) (*Claim, error) {
	pgUUID := pgtype.UUID{}
	if err := pgUUID.Scan(id.String()); err != nil {
		return nil, err
	}

	dbClaim, err := r.queries.GetMembershipClaimByID(ctx, pgUUID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrClaimNotFound
	}
	if err != nil {
		return nil, err
	}

	return convertFromDBClaim(dbClaim), nil
}

// GetByBusinessID retrieves the active claim for a business (if any)
func (r *PostgresClaimsRepository) GetByBusinessID(ctx context.Context, businessID uuid.UUID) (*Claim, error) {
	pgUUID := pgtype.UUID{}
	if err := pgUUID.Scan(businessID.String()); err != nil {
		return nil, err
	}

	dbClaim, err := r.queries.GetMembershipClaimByBusinessID(ctx, pgUUID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil // No active claim
	}
	if err != nil {
		return nil, err
	}

	return convertFromDBClaim(dbClaim), nil
}

// GetByRequester retrieves all claims for a user
func (r *PostgresClaimsRepository) GetByRequester(ctx context.Context, userID string) ([]Claim, error) {
	dbClaims, err := r.queries.GetMembershipClaimsByRequester(ctx, userID)
	if err != nil {
		return nil, err
	}

	claims := make([]Claim, len(dbClaims))
	for i, dbClaim := range dbClaims {
		claims[i] = *convertFromDBClaim(dbClaim)
	}

	return claims, nil
}

// UpdateStatus updates the status of a claim
func (r *PostgresClaimsRepository) UpdateStatus(ctx context.Context, id uuid.UUID, status string, reviewedByUserID *string, rejectionReason *string) error {
	pgUUID := pgtype.UUID{}
	if err := pgUUID.Scan(id.String()); err != nil {
		return err
	}

	params := database.UpdateMembershipClaimStatusParams{
		ID:               pgUUID,
		Status:           status,
		ReviewedAt:       pgtype.Timestamptz{Time: time.Now(), Valid: true},
		ReviewedByUserID: pgtype.Text{Valid: reviewedByUserID != nil},
		RejectionReason:  pgtype.Text{Valid: rejectionReason != nil},
	}

	if reviewedByUserID != nil {
		params.ReviewedByUserID.String = *reviewedByUserID
	}
	if rejectionReason != nil {
		params.RejectionReason.String = *rejectionReason
	}

	_, err := r.queries.UpdateMembershipClaimStatus(ctx, params)
	return err
}

// Revoke revokes a claim
func (r *PostgresClaimsRepository) Revoke(ctx context.Context, id uuid.UUID) error {
	pgUUID := pgtype.UUID{}
	if err := pgUUID.Scan(id.String()); err != nil {
		return err
	}

	_, err := r.queries.RevokeMembershipClaim(ctx, pgUUID)
	return err
}

// convertFromDBClaim converts database model to domain model
func convertFromDBClaim(dbClaim database.MembershipClaim) *Claim {
	claim := &Claim{
		BusinessID:      uuid.MustParse(dbClaim.BusinessID.String()),
		RequesterUserID: dbClaim.RequesterUserID,
		Status:          dbClaim.Status,
		RequestedAt:     dbClaim.RequestedAt.Time,
		CreatedAt:       dbClaim.CreatedAt.Time,
		UpdatedAt:       dbClaim.UpdatedAt.Time,
	}

	// Convert UUID
	if dbClaim.ID.Valid {
		claim.ID = uuid.MustParse(dbClaim.ID.String())
	}

	// Handle optional fields
	if dbClaim.ReviewedAt.Valid {
		reviewedAt := dbClaim.ReviewedAt.Time
		claim.ReviewedAt = &reviewedAt
	}

	if dbClaim.ReviewedByUserID.Valid {
		claim.ReviewedByUserID = &dbClaim.ReviewedByUserID.String
	}

	if dbClaim.RejectionReason.Valid {
		claim.RejectionReason = &dbClaim.RejectionReason.String
	}

	if dbClaim.RevokedAt.Valid {
		revokedAt := dbClaim.RevokedAt.Time
		claim.RevokedAt = &revokedAt
	}

	return claim
}

// Repository errors
var (
	ErrClaimNotFound = errors.New("claim not found")
)
