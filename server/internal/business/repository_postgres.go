package business

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"hubel/server/internal/database"
	"hubel/server/internal/ingest/identity"
)

// maxMergeHops bounds how many merged_into redirects a read will follow.
const maxMergeHops = 3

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

// Create inserts a new business record. The row, its manual source link, its
// contact phone, and its normalized name commit atomically: a manual business
// that the rest of the spine cannot see is not a valid registry entry.
func (r *PostgresRepository) Create(ctx context.Context, business *Business) error {
	// Validate business before creating
	if err := ValidateBusiness(business); err != nil {
		return err
	}

	var created database.Business
	err := r.withTx(ctx, func(db database.DBTX) error {
		q := database.New(db)

		tin := toPGText(business.TIN)

		// Check if TIN already exists
		_, err := q.GetBusinessByTIN(ctx, tin)
		if err == nil {
			return ErrDuplicateTIN
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		// Convert to database model
		params := database.CreateBusinessParams{
			Tin:               tin,
			RegisteredName:    business.RegisteredName,
			TradeName:         toPGText(business.TradeName),
			BusinessType:      string(business.BusinessType),
			OperationalStatus: string(business.OperationalStatus),
			RegistrationDate:  toPGDate(business.RegistrationDate),
			Address:           business.Address,
			ContactPhone:      toPGText(business.ContactPhone),
			ContactEmail:      toPGText(business.ContactEmail),
		}

		// Create in database
		dbBusiness, err := q.CreateBusiness(ctx, params)
		if err != nil {
			return err
		}
		if err := attachManualDerived(ctx, q, dbBusiness.ID, business); err != nil {
			return err
		}
		// Derived writes update the businesses row (normalized_name), so the
		// caller's optimistic-locking timestamp must reflect the final row.
		refreshed, err := q.GetBusinessByID(ctx, dbBusiness.ID)
		if err != nil {
			return err
		}
		created = refreshed
		return nil
	})
	if err != nil {
		return err
	}

	// Update the business with database-generated fields
	business.ID = fromPGUUID(created.ID)
	business.DataSource = created.DataSource
	business.CreatedAt = created.CreatedAt.Time
	business.UpdatedAt = created.UpdatedAt.Time
	if len(business.Sources) == 0 && business.DataSource != "" {
		business.Sources = []string{business.DataSource}
	}

	return nil
}

// withTx runs fn in a transaction. A repository already constructed over a
// transaction reuses it; a pool or single connection starts one.
func (r *PostgresRepository) withTx(ctx context.Context, fn func(database.DBTX) error) error {
	if tx, ok := r.db.(pgx.Tx); ok {
		return fn(tx)
	}
	if beginner, ok := r.db.(interface {
		Begin(context.Context) (pgx.Tx, error)
	}); ok {
		tx, err := beginner.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() {
			_ = tx.Rollback(ctx) // best-effort rollback
		}()

		if err := fn(tx); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	return fn(r.db)
}

// attachManualDerived writes the rows every manual business needs to be
// visible to ingestion: a manual source link at the registry rank, a primary
// business_phones row derived from contact_phone, and the normalized_name used
// for blocking.
func attachManualDerived(ctx context.Context, q *database.Queries, businessID pgtype.UUID, business *Business) error {
	normalized := identity.NormalizeName(business.RegisteredName)
	if normalized != "" {
		if err := q.SetBusinessNormalizedName(ctx, database.SetBusinessNormalizedNameParams{
			ID:             businessID,
			NormalizedName: normalized,
		}); err != nil {
			return err
		}
	}

	source, err := q.ResolveSource(ctx, "manual")
	if err != nil {
		return err
	}
	if err := q.UpsertBusinessSource(ctx, database.UpsertBusinessSourceParams{
		BusinessID: businessID,
		Source:     source.Source,
		TrustRank:  source.TrustRank,
		LinkMethod: "manual",
		Confidence: 1,
	}); err != nil {
		return err
	}

	if business.ContactPhone == nil {
		return nil
	}
	number := strings.TrimSpace(*business.ContactPhone)
	if number == "" {
		return nil
	}
	digits := digitsOnly(number)
	if digits == "" {
		return nil
	}

	if err := q.InsertBusinessPhone(ctx, database.InsertBusinessPhoneParams{
		BusinessID: businessID,
		Source:     "manual",
		Kind:       pgtype.Text{String: "other", Valid: true},
		Number:     number,
		Normalized: digits,
	}); err != nil {
		return err
	}

	primary, err := q.SelectPrimaryPhone(ctx, businessID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return q.SetPrimaryPhone(ctx, primary.ID)
}

func digitsOnly(value string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, value)
}

// GetByID retrieves a business by internal UUID, following merged_into redirects
func (r *PostgresRepository) GetByID(ctx context.Context, id uuid.UUID) (*Business, error) {
	row, err := r.queries.GetBusinessByID(ctx, toPGUUID(id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	row, err = r.followMerged(ctx, row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	business, err := convertFromDB(row)
	if err != nil {
		return nil, err
	}

	if err := r.fillSources(ctx, []*Business{business}); err != nil {
		return nil, err
	}

	return business, nil
}

// GetByTIN retrieves a business by Tax Identification Number, following
// merged_into redirects. Directory rows (tin IS NULL) are never returned.
func (r *PostgresRepository) GetByTIN(ctx context.Context, tin string) (*Business, error) {
	row, err := r.queries.GetBusinessByTIN(ctx, toPGText(&tin))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	row, err = r.followMerged(ctx, row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	business, err := convertFromDB(row)
	if err != nil {
		return nil, err
	}

	if err := r.fillSources(ctx, []*Business{business}); err != nil {
		return nil, err
	}

	return business, nil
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
	if !sameTIN(existing.TIN, business.TIN) {
		return ErrImmutableField
	}

	// Convert to database model
	params := database.UpdateBusinessParams{
		ID:                toPGUUID(business.ID),
		RegisteredName:    business.RegisteredName,
		TradeName:         toPGText(business.TradeName),
		BusinessType:      string(business.BusinessType),
		OperationalStatus: string(business.OperationalStatus),
		RegistrationDate:  toPGDate(business.RegistrationDate),
		Address:           business.Address,
		ContactPhone:      toPGText(business.ContactPhone),
		ContactEmail:      toPGText(business.ContactEmail),
		// Set updated_at for optimistic locking
		UpdatedAt: pgtype.Timestamptz{Time: business.UpdatedAt, Valid: true},
	}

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

	// Replace the caller's model with the persisted row so the API response
	// and async re-index carry every field, including provenance and sources.
	updated, err := convertFromDB(dbBusiness)
	if err != nil {
		return err
	}
	if err := r.fillSources(ctx, []*Business{updated}); err != nil {
		return err
	}
	*business = *updated

	return nil
}

// SoftDelete marks a business as deleted
func (r *PostgresRepository) SoftDelete(ctx context.Context, id uuid.UUID) error {
	err := r.queries.SoftDeleteBusiness(ctx, toPGUUID(id))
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
	businessPtrs := make([]*Business, len(dbBusinesses))
	for i := range dbBusinesses {
		converted, convErr := convertFromDB(dbBusinesses[i])
		if convErr != nil {
			return nil, 0, convErr
		}
		businesses[i] = *converted
		businessPtrs[i] = &businesses[i]
	}

	if err := r.fillSources(ctx, businessPtrs); err != nil {
		return nil, 0, err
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
	errs := make([]error, len(businesses))

	err := r.withTx(ctx, func(db database.DBTX) error {
		txQueries := database.New(db)

		for i, business := range businesses {
			// Validate business
			if err := ValidateBusiness(business); err != nil {
				errs[i] = err
				continue
			}

			tin := toPGText(business.TIN)

			// Check if TIN already exists
			_, err := txQueries.GetBusinessByTIN(ctx, tin)
			if err == nil {
				errs[i] = ErrDuplicateTIN
				continue
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				errs[i] = err
				continue
			}

			// Convert to database model
			params := database.CreateBusinessParams{
				Tin:               tin,
				RegisteredName:    business.RegisteredName,
				TradeName:         toPGText(business.TradeName),
				BusinessType:      string(business.BusinessType),
				OperationalStatus: string(business.OperationalStatus),
				RegistrationDate:  toPGDate(business.RegistrationDate),
				Address:           business.Address,
				ContactPhone:      toPGText(business.ContactPhone),
				ContactEmail:      toPGText(business.ContactEmail),
			}

			// Create in database
			dbBusiness, err := txQueries.CreateBusiness(ctx, params)
			if err != nil {
				errs[i] = err
				continue
			}
			if err := attachManualDerived(ctx, txQueries, dbBusiness.ID, business); err != nil {
				errs[i] = err
				continue
			}
			refreshed, err := txQueries.GetBusinessByID(ctx, dbBusiness.ID)
			if err != nil {
				errs[i] = err
				continue
			}
			dbBusiness = refreshed

			// Update the business with database-generated fields
			business.ID = fromPGUUID(dbBusiness.ID)
			business.DataSource = dbBusiness.DataSource
			business.CreatedAt = dbBusiness.CreatedAt.Time
			business.UpdatedAt = dbBusiness.UpdatedAt.Time
			if len(business.Sources) == 0 && business.DataSource != "" {
				business.Sources = []string{business.DataSource}
			}
		}
		return nil
	})
	if err != nil {
		return []error{err}
	}

	return errs
}

// followMerged follows merged_into redirects up to maxMergeHops times and
// returns the surviving row.
func (r *PostgresRepository) followMerged(ctx context.Context, row database.Business) (database.Business, error) {
	for hops := 0; hops < maxMergeHops && row.MergedInto.Valid; hops++ {
		next, err := r.queries.GetBusinessByID(ctx, row.MergedInto)
		if err != nil {
			return database.Business{}, err
		}
		row = next
	}

	return row, nil
}

// fillSources adds the contributing sources to each business. When no source
// link exists, the business's own data_source is used.
func (r *PostgresRepository) fillSources(ctx context.Context, businesses []*Business) error {
	if len(businesses) == 0 {
		return nil
	}

	ids := make([]pgtype.UUID, 0, len(businesses))
	byID := make(map[uuid.UUID]*Business, len(businesses))
	order := make([]uuid.UUID, 0, len(businesses))

	for _, business := range businesses {
		if business == nil {
			continue
		}
		ids = append(ids, toPGUUID(business.ID))
		byID[business.ID] = business
		order = append(order, business.ID)
	}

	if len(ids) == 0 {
		return nil
	}

	rows, err := r.queries.ListBusinessSources(ctx, ids)
	if err != nil {
		return err
	}

	grouped := make(map[uuid.UUID][]string, len(order))
	for _, row := range rows {
		id := fromPGUUID(row.BusinessID)
		grouped[id] = append(grouped[id], row.Source)
	}

	for _, id := range order {
		business := byID[id]
		sources := grouped[id]
		if len(sources) == 0 && business.DataSource != "" {
			sources = []string{business.DataSource}
		}
		business.Sources = sources
	}

	return nil
}

// convertFromDB converts database model to domain model
// FromDatabase converts a generated database row into the domain model. It is
// exported for ingestion stores that read canonical rows without going through
// the repository.
func FromDatabase(row database.Business) (*Business, error) {
	return convertFromDB(row)
}

func convertFromDB(dbBusiness database.Business) (*Business, error) {
	business := &Business{
		RegisteredName:    dbBusiness.RegisteredName,
		BusinessType:      BusinessType(dbBusiness.BusinessType),
		OperationalStatus: OperationalStatus(dbBusiness.OperationalStatus),
		Address:           dbBusiness.Address,
		DataSource:        dbBusiness.DataSource,
		CreatedAt:         dbBusiness.CreatedAt.Time,
		UpdatedAt:         dbBusiness.UpdatedAt.Time,
	}

	if dbBusiness.ID.Valid {
		business.ID = fromPGUUID(dbBusiness.ID)
	}

	// Handle optional fields
	business.TIN = ptrFromPGText(dbBusiness.Tin)
	business.TradeName = ptrFromPGText(dbBusiness.TradeName)
	business.RegistrationDate = ptrFromPGDate(dbBusiness.RegistrationDate)
	business.ContactPhone = ptrFromPGText(dbBusiness.ContactPhone)
	business.ContactEmail = ptrFromPGText(dbBusiness.ContactEmail)
	business.Website = ptrFromPGText(dbBusiness.Website)
	business.SourceSyncedAt = ptrFromPGTimestamptz(dbBusiness.SourceSyncedAt)
	business.RegisteredNameAm = ptrFromPGText(dbBusiness.RegisteredNameAm)
	business.SourceRegNo = ptrFromPGText(dbBusiness.SourceRegNo)

	if dbBusiness.DeletedAt.Valid {
		deletedAt := dbBusiness.DeletedAt.Time
		business.DeletedAt = &deletedAt
	}

	if dbBusiness.MergedInto.Valid {
		mergedInto := fromPGUUID(dbBusiness.MergedInto)
		business.MergedInto = &mergedInto
	}

	if len(dbBusiness.QualityFlags) > 0 {
		var flags map[string]any
		if err := json.Unmarshal(dbBusiness.QualityFlags, &flags); err != nil {
			return nil, err
		}
		business.QualityFlags = flags
	}

	if dbBusiness.PaidUpCapital.Valid {
		capital, err := dbBusiness.PaidUpCapital.Float64Value()
		if err != nil {
			return nil, err
		}
		if capital.Valid {
			value := capital.Float64
			business.PaidUpCapital = &value
		}
	}

	return business, nil
}

// sameTIN compares two optional TINs by value.
func sameTIN(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func toPGUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: [16]byte(id), Valid: true}
}

func fromPGUUID(id pgtype.UUID) uuid.UUID {
	return uuid.UUID(id.Bytes)
}

func toPGText(value *string) pgtype.Text {
	if value == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *value, Valid: true}
}

func toPGDate(value *time.Time) pgtype.Date {
	if value == nil {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: *value, Valid: true}
}

func ptrFromPGText(value pgtype.Text) *string {
	if !value.Valid {
		return nil
	}
	return &value.String
}

func ptrFromPGDate(value pgtype.Date) *time.Time {
	if !value.Valid {
		return nil
	}
	return &value.Time
}

func ptrFromPGTimestamptz(value pgtype.Timestamptz) *time.Time {
	if !value.Valid {
		return nil
	}
	return &value.Time
}
