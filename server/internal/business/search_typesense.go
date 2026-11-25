package business

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/typesense/typesense-go/typesense"
	"github.com/typesense/typesense-go/typesense/api"
)

// intPtr returns a pointer to the given int
func intPtr(i int) *int {
	return &i
}

// TypesenseSearcher implements BusinessSearcher using Typesense
type TypesenseSearcher struct {
	client     *typesense.Client
	collection string
}

// NewTypesenseSearcher creates a new Typesense searcher
func NewTypesenseSearcher(client *typesense.Client, collection string) *TypesenseSearcher {
	return &TypesenseSearcher{
		client:     client,
		collection: collection,
	}
}

// SearchByName performs fuzzy name search
func (s *TypesenseSearcher) SearchByName(ctx context.Context, query string, limit int) ([]BusinessSearchResult, error) {
	searchParams := &api.SearchCollectionParams{
		Q:       query,
		QueryBy: "registered_name,trade_name",
		Limit:   intPtr(limit),
	}

	result, err := s.client.Collection(s.collection).Documents().Search(ctx, searchParams)
	if err != nil {
		return nil, fmt.Errorf("typesense search failed: %w", err)
	}

	results := make([]BusinessSearchResult, len(*result.Hits))
	for i, hit := range *result.Hits {
		var doc map[string]interface{}
		if hit.Document != nil {
			docBytes, err := json.Marshal(hit.Document)
			if err != nil {
				return nil, fmt.Errorf("failed to marshal search result: %w", err)
			}
			if err := json.Unmarshal(docBytes, &doc); err != nil {
				return nil, fmt.Errorf("failed to unmarshal search result: %w", err)
			}
		}

		result := BusinessSearchResult{
			Score: 1.0, // Placeholder score - will be updated when we figure out the correct field
		}

		// Extract fields
		if id, ok := doc["id"].(string); ok {
			if parsedID, err := uuid.Parse(id); err == nil {
				result.ID = parsedID
			}
		}

		if tin, ok := doc["tin"].(string); ok {
			result.TIN = &tin
		}

		if name, ok := doc["registered_name"].(string); ok {
			result.RegisteredName = name
		}

		if tradeName, ok := doc["trade_name"].(string); ok {
			result.TradeName = &tradeName
		}

		if dataSource, ok := doc["data_source"].(string); ok {
			result.DataSource = dataSource
		}

		if sources, ok := doc["sources"].([]interface{}); ok {
			for _, source := range sources {
				if sourceName, ok := source.(string); ok {
					result.Sources = append(result.Sources, sourceName)
				}
			}
		}

		if businessType, ok := doc["business_type"].(string); ok {
			result.BusinessType = BusinessType(businessType)
		}

		if status, ok := doc["operational_status"].(string); ok {
			result.OperationalStatus = OperationalStatus(status)
		}

		results[i] = result
	}

	return results, nil
}

// Index adds or updates a business in the search index
func (s *TypesenseSearcher) Index(ctx context.Context, business *Business) error {
	doc := businessSearchDocument(business)

	_, err := s.client.Collection(s.collection).Documents().Upsert(ctx, doc)
	if err != nil {
		return fmt.Errorf("failed to index business: %w", err)
	}

	return nil
}

// BulkIndex adds or updates multiple businesses in the search index
func (s *TypesenseSearcher) BulkIndex(ctx context.Context, businesses []*Business) error {
	docs := make([]interface{}, len(businesses))

	for i, business := range businesses {
		docs[i] = businessSearchDocument(business)
	}

	action := "upsert"
	_, err := s.client.Collection(s.collection).Documents().Import(ctx, docs, &api.ImportDocumentsParams{
		Action:    &action,
		BatchSize: intPtr(100),
	})
	if err != nil {
		return fmt.Errorf("failed to bulk index businesses: %w", err)
	}

	return nil
}

// businessSearchDocument builds a Typesense document. Optional fields are
// omitted rather than written as null so schema fields can be optional.
func businessSearchDocument(business *Business) map[string]interface{} {
	doc := map[string]interface{}{
		"id":                 business.ID.String(),
		"registered_name":    business.RegisteredName,
		"business_type":      string(business.BusinessType),
		"operational_status": string(business.OperationalStatus),
	}

	if business.TIN != nil {
		doc["tin"] = *business.TIN
	}

	if business.TradeName != nil {
		doc["trade_name"] = *business.TradeName
	}

	if business.RegisteredNameAm != nil && *business.RegisteredNameAm != "" {
		doc["registered_name_am"] = *business.RegisteredNameAm
	}

	// data_source is required by the Typesense schema; rows that have not been
	// persisted yet (for example failed bulk-import rows) index as manual.
	dataSource := business.DataSource
	if dataSource == "" {
		dataSource = "manual"
	}
	doc["data_source"] = dataSource

	if len(business.Sources) > 0 {
		doc["sources"] = business.Sources
	}

	return doc
}

// Delete removes a business from the search index
func (s *TypesenseSearcher) Delete(ctx context.Context, id uuid.UUID) error {
	_, err := s.client.Collection(s.collection).Document(id.String()).Delete(ctx)
	if err != nil {
		// Typesense returns 404 for non-existent documents, which is fine
		if typesenseErr, ok := err.(*typesense.HTTPError); ok && typesenseErr.Status == 404 {
			return nil
		}
		return fmt.Errorf("failed to delete business from search index: %w", err)
	}

	return nil
}
