package business

import (
	"context"

	"github.com/google/uuid"
)

// BusinessRepository defines the interface for business data access
type BusinessRepository interface {
	// Create inserts a new business record
	// Returns error if TIN already exists or validation fails
	Create(ctx context.Context, business *Business) error

	// GetByID retrieves a business by internal UUID
	// Returns ErrNotFound if business doesn't exist or is soft-deleted
	GetByID(ctx context.Context, id uuid.UUID) (*Business, error)

	// GetByTIN retrieves a business by Tax Identification Number
	// Returns ErrNotFound if TIN doesn't exist or is soft-deleted
	GetByTIN(ctx context.Context, tin string) (*Business, error)

	// Update modifies an existing business record
	// Returns ErrNotFound if business doesn't exist
	// Returns ErrImmutableField if attempting to change TIN
	Update(ctx context.Context, business *Business) error

	// SoftDelete marks a business as deleted without removing the record
	// Returns ErrNotFound if business doesn't exist
	SoftDelete(ctx context.Context, id uuid.UUID) error

	// List returns paginated business records
	// Filter by operational_status if provided (nil = all statuses)
	List(ctx context.Context, opts ListOptions) ([]Business, int64, error)

	// BulkCreate inserts multiple businesses in a single transaction
	// Returns slice of errors (nil for successful rows, error for failed rows)
	BulkCreate(ctx context.Context, businesses []*Business) []error
}

// ListOptions defines options for listing businesses
type ListOptions struct {
	Offset            int
	Limit             int
	OperationalStatus *OperationalStatus
	IncludeDeleted    bool
}

// Repository errors
var (
	ErrNotFound       = &RepositoryError{Code: "NOT_FOUND", Message: "Business not found"}
	ErrImmutableField = &RepositoryError{Code: "IMMUTABLE_FIELD", Message: "Field cannot be modified"}
	ErrDuplicateTIN   = &RepositoryError{Code: "DUPLICATE_TIN", Message: "TIN already exists"}
	ErrConflict       = &RepositoryError{Code: "CONFLICT", Message: "Conflict due to concurrent modification"}
)

// RepositoryError represents a repository-level error
type RepositoryError struct {
	Code    string
	Message string
}

func (e *RepositoryError) Error() string {
	return e.Message
}
