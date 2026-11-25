package membership

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"hubel/server/internal/database"
)

// MembershipsRepository defines the interface for membership data access
type MembershipsRepository interface {
	// Create creates a new membership
	Create(ctx context.Context, membership *Membership) error

	// GetByID retrieves a membership by ID
	GetByID(ctx context.Context, id uuid.UUID) (*Membership, error)

	// GetByBusinessAndUser retrieves a membership by business and user
	GetByBusinessAndUser(ctx context.Context, businessID uuid.UUID, userID string) (*Membership, error)

	// GetByBusiness retrieves all memberships for a business
	GetByBusiness(ctx context.Context, businessID uuid.UUID) ([]Membership, error)

	// GetByBusinessAndRole retrieves memberships for a business with a specific role
	GetByBusinessAndRole(ctx context.Context, businessID uuid.UUID, role Role) ([]Membership, error)

	// GetByUser retrieves all memberships for a user
	GetByUser(ctx context.Context, userID string) ([]Membership, error)

	// UpdateRole updates the role of a membership
	UpdateRole(ctx context.Context, id uuid.UUID, role Role) error

	// Delete removes a membership
	Delete(ctx context.Context, id uuid.UUID) error

	// DeleteByBusiness removes all memberships for a business
	DeleteByBusiness(ctx context.Context, businessID uuid.UUID) error
}

// PostgresMembershipsRepository implements MembershipsRepository using PostgreSQL
type PostgresMembershipsRepository struct {
	db      database.DBTX
	queries *database.Queries
}

// NewPostgresMembershipsRepository creates a new PostgreSQL memberships repository
func NewPostgresMembershipsRepository(db database.DBTX) *PostgresMembershipsRepository {
	return &PostgresMembershipsRepository{
		db:      db,
		queries: database.New(db),
	}
}

// Create creates a new membership
func (r *PostgresMembershipsRepository) Create(ctx context.Context, membership *Membership) error {
	// Convert to database model
	params := database.CreateMembershipParams{
		BusinessID: pgtype.UUID{Bytes: membership.BusinessID, Valid: true},
		UserID:     membership.UserID,
		Role:       string(membership.Role),
	}

	// Create in database
	dbMembership, err := r.queries.CreateMembership(ctx, params)
	if err != nil {
		return err
	}

	// Update the membership with database-generated fields
	membership.ID = uuid.MustParse(dbMembership.ID.String())
	membership.CreatedAt = dbMembership.CreatedAt.Time

	return nil
}

// GetByID retrieves a membership by ID
func (r *PostgresMembershipsRepository) GetByID(ctx context.Context, id uuid.UUID) (*Membership, error) {
	pgUUID := pgtype.UUID{}
	if err := pgUUID.Scan(id.String()); err != nil {
		return nil, err
	}

	dbMembership, err := r.queries.GetMembershipByID(ctx, pgUUID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrMembershipNotFound
	}
	if err != nil {
		return nil, err
	}

	return convertFromDBMembership(dbMembership), nil
}

// GetByBusinessAndUser retrieves a membership by business and user
func (r *PostgresMembershipsRepository) GetByBusinessAndUser(ctx context.Context, businessID uuid.UUID, userID string) (*Membership, error) {
	params := database.GetMembershipByBusinessAndUserParams{
		BusinessID: pgtype.UUID{Bytes: businessID, Valid: true},
		UserID:     userID,
	}

	dbMembership, err := r.queries.GetMembershipByBusinessAndUser(ctx, params)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil // No membership found
	}
	if err != nil {
		return nil, err
	}

	return convertFromDBMembership(dbMembership), nil
}

// GetByBusiness retrieves all memberships for a business
func (r *PostgresMembershipsRepository) GetByBusiness(ctx context.Context, businessID uuid.UUID) ([]Membership, error) {
	pgUUID := pgtype.UUID{}
	if err := pgUUID.Scan(businessID.String()); err != nil {
		return nil, err
	}

	dbMemberships, err := r.queries.GetMembershipsByBusiness(ctx, pgUUID)
	if err != nil {
		return nil, err
	}

	memberships := make([]Membership, len(dbMemberships))
	for i, dbMembership := range dbMemberships {
		memberships[i] = *convertFromDBMembership(dbMembership)
	}

	return memberships, nil
}

// GetByBusinessAndRole retrieves memberships for a business with a specific role
func (r *PostgresMembershipsRepository) GetByBusinessAndRole(ctx context.Context, businessID uuid.UUID, role Role) ([]Membership, error) {
	params := database.GetMembershipsByBusinessAndRoleParams{
		BusinessID: pgtype.UUID{Bytes: businessID, Valid: true},
		Role:       string(role),
	}

	dbMemberships, err := r.queries.GetMembershipsByBusinessAndRole(ctx, params)
	if err != nil {
		return nil, err
	}

	memberships := make([]Membership, len(dbMemberships))
	for i, dbMembership := range dbMemberships {
		memberships[i] = *convertFromDBMembership(dbMembership)
	}

	return memberships, nil
}

// GetByUser retrieves all memberships for a user
func (r *PostgresMembershipsRepository) GetByUser(ctx context.Context, userID string) ([]Membership, error) {
	dbMemberships, err := r.queries.GetMembershipsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}

	memberships := make([]Membership, len(dbMemberships))
	for i, dbMembership := range dbMemberships {
		memberships[i] = *convertFromDBMembership(dbMembership)
	}

	return memberships, nil
}

// UpdateRole updates the role of a membership
func (r *PostgresMembershipsRepository) UpdateRole(ctx context.Context, id uuid.UUID, role Role) error {
	pgUUID := pgtype.UUID{}
	if err := pgUUID.Scan(id.String()); err != nil {
		return err
	}

	params := database.UpdateMembershipRoleParams{
		ID:   pgUUID,
		Role: string(role),
	}

	_, err := r.queries.UpdateMembershipRole(ctx, params)
	return err
}

// Delete removes a membership
func (r *PostgresMembershipsRepository) Delete(ctx context.Context, id uuid.UUID) error {
	pgUUID := pgtype.UUID{}
	if err := pgUUID.Scan(id.String()); err != nil {
		return err
	}

	return r.queries.DeleteMembership(ctx, pgUUID)
}

// DeleteByBusiness removes all memberships for a business
func (r *PostgresMembershipsRepository) DeleteByBusiness(ctx context.Context, businessID uuid.UUID) error {
	pgUUID := pgtype.UUID{}
	if err := pgUUID.Scan(businessID.String()); err != nil {
		return err
	}

	return r.queries.DeleteMembershipsByBusiness(ctx, pgUUID)
}

// convertFromDBMembership converts database model to domain model
func convertFromDBMembership(dbMembership database.Membership) *Membership {
	return &Membership{
		ID:         uuid.MustParse(dbMembership.ID.String()),
		BusinessID: uuid.MustParse(dbMembership.BusinessID.String()),
		UserID:     dbMembership.UserID,
		Role:       Role(dbMembership.Role),
		CreatedAt:  dbMembership.CreatedAt.Time,
	}
}

// Repository errors
var (
	ErrMembershipNotFound = errors.New("membership not found")
)
