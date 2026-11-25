package business

import (
	"context"

	"github.com/google/uuid"
)

// BusinessSearcher defines the interface for business search operations
type BusinessSearcher interface {
	// SearchByName performs fuzzy name search
	// Returns up to limit results ranked by relevance
	SearchByName(ctx context.Context, query string, limit int) ([]BusinessSearchResult, error)

	// Index adds or updates a business in the search index
	Index(ctx context.Context, business *Business) error

	// BulkIndex adds or updates multiple businesses in the search index
	BulkIndex(ctx context.Context, businesses []*Business) error

	// Delete removes a business from the search index
	Delete(ctx context.Context, id uuid.UUID) error
}

// BusinessSearchResult represents a search result from the search engine
type BusinessSearchResult struct {
	ID                uuid.UUID
	TIN               *string
	RegisteredName    string
	TradeName         *string
	BusinessType      BusinessType
	OperationalStatus OperationalStatus
	DataSource        string
	Sources           []string
	Score             float64 // Relevance score from search engine (higher is better)
}
