package business

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"hubel/server/internal/database"
)

// PostgresRepository implements BusinessRepository using PostgreSQL
type PostgresRepository struct {
	db      database.DBTX
	queries *database.Queries
}

// NewPostgresRepository creates a new PostgreSQL repository
func NewPostgresRepository(db database.DBTX) *PostgresRepository {
	return &PostgresRepository{
		db:      db,
		queries: database.New(db),
	}
}

// Create inserts a new business record
func (r *PostgresRepository) Create(ctx context.Context, business *Business) error {
	// Validate business before creating
	if err := ValidateBusiness(business); err != nil {
		return err
	}

	// Check if TIN already exists
	_, err := r.queries.GetBusinessByTIN(ctx, business.TIN)
	if err == nil {
		return ErrDuplicateTIN
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	// Convert to database model
	params := database.CreateBusinessParams{
		Tin:               business.TIN,
		RegisteredName:    business.RegisteredName,
		BusinessType:      string(business.BusinessType),
		OperationalStatus: string(business.OperationalStatus),
		Address:           business.Address,
	}

	// Handle optional fields
	if business.TradeName != nil {
		params.TradeName = pgtype.Text{String: *business.TradeName, Valid: true}
	}

	params.RegistrationDate = pgtype.Date{Time: business.RegistrationDate, Valid: true}

	if business.ContactPhone != nil {
		params.ContactPhone = pgtype.Text{String: *business.ContactPhone, Valid: true}
	}

	if business.ContactEmail != nil {
		params.ContactEmail = pgtype.Text{String: *business.ContactEmail, Valid: true}
	}

	// Create in database
	dbBusiness, err := r.queries.CreateBusiness(ctx, params)
	if err != nil {
		return err
	}

	// Update the business with database-generated fields
	business.ID = uuid.MustParse(dbBusiness.ID.String())
	business.CreatedAt = dbBusiness.CreatedAt.Time
	business.UpdatedAt = dbBusiness.UpdatedAt.Time

	return nil
}

// GetByID retrieves a business by internal UUID
func (r *PostgresRepository) GetByID(ctx context.Context, id uuid.UUID) (*Business, error) {
	pgUUID := pgtype.UUID{}
	if err := pgUUID.Scan(id.String()); err != nil {
		return nil, err
	}

	dbBusiness, err := r.queries.GetBusinessByID(ctx, pgUUID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	return convertFromDB(dbBusiness), nil
}

// GetByTIN retrieves a business by Tax Identification Number
func (r *PostgresRepository) GetByTIN(ctx context.Context, tin string) (*Business, error) {
	dbBusiness, err := r.queries.GetBusinessByTIN(ctx, tin)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	return convertFromDB(dbBusiness), nil
}

// Update modifies an existing business record
func (r *PostgresRepository) Update(ctx context.Context, business *Business) error {
	// Validate business before updating
	if err := ValidateBusiness(business); err != nil {
		return err
	}

	// Check if business exists
	existing, err := r.GetByID(ctx, business.ID)
	if err != nil {
		return err
	}

	// Check TIN immutability
	if existing.TIN != business.TIN {
		return ErrImmutableField
	}

	// Convert to database model
	pgUUID := pgtype.UUID{}
	if err := pgUUID.Scan(business.ID.String()); err != nil {
		return err
	}

	params := database.UpdateBusinessParams{
		ID:                pgUUID,
		RegisteredName:    business.RegisteredName,
		BusinessType:      string(business.BusinessType),
		OperationalStatus: string(business.OperationalStatus),
		Address:           business.Address,
	}

	// Handle optional fields
	if business.TradeName != nil {
		params.TradeName = pgtype.Text{String: *business.TradeName, Valid: true}
	}

	params.RegistrationDate = pgtype.Date{Time: business.RegistrationDate, Valid: true}

	if business.ContactPhone != nil {
		params.ContactPhone = pgtype.Text{String: *business.ContactPhone, Valid: true}
	}

	if business.ContactEmail != nil {
		params.ContactEmail = pgtype.Text{String: *business.ContactEmail, Valid: true}
	}

	// Set updated_at for optimistic locking
	params.UpdatedAt = pgtype.Timestamptz{Time: business.UpdatedAt, Valid: true}

	// Update in database
	dbBusiness, err := r.queries.UpdateBusiness(ctx, params)
	if errors.Is(err, pgx.ErrNoRows) {
		// Since we already verified the business exists with GetByID,
		// pgx.ErrNoRows here indicates optimistic locking failure
		return ErrConflict
	}
	if err != nil {
		return err
	}

	// Update the business with new timestamps
	business.UpdatedAt = dbBusiness.UpdatedAt.Time

	return nil
}

// SoftDelete marks a business as deleted
func (r *PostgresRepository) SoftDelete(ctx context.Context, id uuid.UUID) error {
	pgUUID := pgtype.UUID{}
	if err := pgUUID.Scan(id.String()); err != nil {
		return err
	}

	err := r.queries.SoftDeleteBusiness(ctx, pgUUID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// List returns paginated business records
func (r *PostgresRepository) List(ctx context.Context, opts ListOptions) ([]Business, int64, error) {
	params := database.ListBusinessesParams{
		Limit:          int32(opts.Limit),  //nolint:gosec // limits are validated at the API handler layer
		Offset:         int32(opts.Offset), //nolint:gosec // offsets are validated at the API handler layer
		IncludeDeleted: opts.IncludeDeleted,
	}

	if opts.OperationalStatus != nil {
		params.OperationalStatus = string(*opts.OperationalStatus)
	}

	dbBusinesses, err := r.queries.ListBusinesses(ctx, params)
	if err != nil {
		return nil, 0, err
	}

	businesses := make([]Business, len(dbBusinesses))
	for i, dbBusiness := range dbBusinesses {
		businesses[i] = *convertFromDB(dbBusiness)
	}

	// Get total count
	countParams := database.CountBusinessesParams{
		IncludeDeleted: opts.IncludeDeleted,
	}
	if opts.OperationalStatus != nil {
		countParams.OperationalStatus = string(*opts.OperationalStatus)
	}

	total, err := r.queries.CountBusinesses(ctx, countParams)
	if err != nil {
		return nil, 0, err
	}

	return businesses, total, nil
}

// BulkCreate inserts multiple businesses in a single transaction
func (r *PostgresRepository) BulkCreate(ctx context.Context, businesses []*Business) []error {
	// Start transaction
	tx, err := r.db.(*pgxpool.Pool).Begin(ctx)
	if err != nil {
		return []error{err}
	}
	defer func() {
		_ = tx.Rollback(ctx) // best-effort rollback
	}()

	txQueries := database.New(tx)

	errors := make([]error, len(businesses))

	for i, business := range businesses {
		// Validate business
		if err := ValidateBusiness(business); err != nil {
			errors[i] = err
			continue
		}

		// Check if TIN already exists
		_, err := txQueries.GetBusinessByTIN(ctx, business.TIN)
		if err == nil {
			errors[i] = ErrDuplicateTIN
			continue
		}
		if err != pgx.ErrNoRows {
			errors[i] = err
			continue
		}

		// Convert to database model
		params := database.CreateBusinessParams{
			Tin:               business.TIN,
			RegisteredName:    business.RegisteredName,
			BusinessType:      string(business.BusinessType),
			OperationalStatus: string(business.OperationalStatus),
			Address:           business.Address,
		}

		// Handle optional fields
		if business.TradeName != nil {
			params.TradeName = pgtype.Text{String: *business.TradeName, Valid: true}
		}

		params.RegistrationDate = pgtype.Date{Time: business.RegistrationDate, Valid: true}

		if business.ContactPhone != nil {
			params.ContactPhone = pgtype.Text{String: *business.ContactPhone, Valid: true}
		}

		if business.ContactEmail != nil {
			params.ContactEmail = pgtype.Text{String: *business.ContactEmail, Valid: true}
		}

		// Create in database
		dbBusiness, err := txQueries.CreateBusiness(ctx, params)
		if err != nil {
			errors[i] = err
			continue
		}

		// Update the business with database-generated fields
		business.ID = uuid.MustParse(dbBusiness.ID.String())
		business.CreatedAt = dbBusiness.CreatedAt.Time
		business.UpdatedAt = dbBusiness.UpdatedAt.Time
	}

	// Commit transaction
	if err := tx.Commit(ctx); err != nil {
		return []error{err}
	}

	return errors
}

// convertFromDB converts database model to domain model
func convertFromDB(dbBusiness database.Business) *Business {
	business := &Business{
		TIN:               dbBusiness.Tin,
		RegisteredName:    dbBusiness.RegisteredName,
		BusinessType:      BusinessType(dbBusiness.BusinessType),
		OperationalStatus: OperationalStatus(dbBusiness.OperationalStatus),
		RegistrationDate:  dbBusiness.RegistrationDate.Time,
		Address:           dbBusiness.Address,
		CreatedAt:         dbBusiness.CreatedAt.Time,
		UpdatedAt:         dbBusiness.UpdatedAt.Time,
	}

	// Convert UUID
	if dbBusiness.ID.Valid {
		business.ID = uuid.MustParse(dbBusiness.ID.String())
	}

	// Handle optional fields
	if dbBusiness.TradeName.Valid {
		business.TradeName = &dbBusiness.TradeName.String
	}

	if dbBusiness.ContactPhone.Valid {
		business.ContactPhone = &dbBusiness.ContactPhone.String
	}

	if dbBusiness.ContactEmail.Valid {
		business.ContactEmail = &dbBusiness.ContactEmail.String
	}

	if dbBusiness.DeletedAt.Valid {
		deletedAt := dbBusiness.DeletedAt.Time
		business.DeletedAt = &deletedAt
	}

	return business
}
