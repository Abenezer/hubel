package business

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"github.com/typesense/typesense-go/typesense"
	"github.com/typesense/typesense-go/typesense/api"
)

func TestTypesenseSearcher_SearchByName(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping unit test in short mode")
	}

	ctx := context.Background()

	// Start Typesense test container using generic container
	req := testcontainers.ContainerRequest{
		Image:        "typesense/typesense:26.0",
		ExposedPorts: []string{"8108/tcp"},
		Env: map[string]string{
			"TYPESENSE_API_KEY":  "test-api-key",
			"TYPESENSE_DATA_DIR": "/tmp",
		},
		WaitingFor: wait.ForLog("Typesense has started listening on port 8108").
			WithStartupTimeout(200 * time.Second),
	}

	tsContainer, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	require.NoError(t, err, "Failed to start Typesense container")
	defer func() {
		if err := tsContainer.Terminate(ctx); err != nil {
			t.Logf("Failed to terminate Typesense container: %v", err)
		}
	}()

	// Get Typesense URL
	host, err := tsContainer.Host(ctx)
	require.NoError(t, err, "Failed to get container host")
	port, err := tsContainer.MappedPort(ctx, "8108")
	require.NoError(t, err, "Failed to get mapped port")
	tsURL := "http://" + host + ":" + port.Port()

	// Create Typesense client
	client := typesense.NewClient(
		typesense.WithServer(tsURL),
		typesense.WithAPIKey("test-api-key"),
	)

	// Create collection schema with retry logic for Typesense initialization
	optional := true
	schema := &api.CollectionSchema{
		Name: "businesses",
		Fields: []api.Field{
			{Name: "id", Type: "string"},
			{Name: "tin", Type: "string", Optional: &optional},
			{Name: "registered_name", Type: "string"},
			{Name: "registered_name_am", Type: "string", Optional: &optional},
			{Name: "trade_name", Type: "string", Optional: &optional},
			{Name: "business_type", Type: "string"},
			{Name: "operational_status", Type: "string"},
			{Name: "data_source", Type: "string"},
			{Name: "sources", Type: "string[]", Optional: &optional},
		},
	}

	// Retry collection creation until Typesense is ready
	var collection *api.CollectionResponse
	maxRetries := 10
	for i := 0; i < maxRetries; i++ {
		collection, err = client.Collections().Create(ctx, schema)
		if err == nil {
			break
		}
		// Check if it's a 503 error (not ready)
		if strings.Contains(err.Error(), "503") || strings.Contains(err.Error(), "Not Ready") {
			t.Logf("Typesense not ready, retrying in 1 second (attempt %d/%d)", i+1, maxRetries)
			time.Sleep(1 * time.Second)
			continue
		}
		// If it's a different error, fail immediately
		require.NoError(t, err, "Failed to create collection")
	}
	require.NotNil(t, collection, "Failed to create collection after retries")

	// Create searcher
	searcher := NewTypesenseSearcher(client, "businesses")

	// Create test businesses and index them
	testBusinesses := []*Business{
		{
			ID:                uuid.New(),
			TIN:               stringPtr("1234567890"),
			DataSource:        "manual",
			Sources:           []string{"manual"},
			RegisteredName:    "Addis Ababa Coffee Export PLC",
			TradeName:         stringPtr("AA Coffee"),
			BusinessType:      PrivateLimitedCompany,
			OperationalStatus: Active,
		},
		{
			ID:                uuid.New(),
			TIN:               stringPtr("0987654321"),
			DataSource:        "manual",
			Sources:           []string{"manual"},
			RegisteredName:    "Ethiopian Coffee Traders Ltd",
			TradeName:         stringPtr("ETC Coffee"),
			BusinessType:      PrivateLimitedCompany,
			OperationalStatus: Active,
		},
		{
			ID:                uuid.New(),
			TIN:               stringPtr("1111111111"),
			DataSource:        "manual",
			Sources:           []string{"manual"},
			RegisteredName:    "Dire Dawa Textile Manufacturing Company",
			TradeName:         stringPtr("DD Textile"),
			BusinessType:      PrivateLimitedCompany,
			OperationalStatus: Active,
		},
		{
			ID:                uuid.New(),
			RegisteredName:    "AARAN HOTEL",
			BusinessType:      Other,
			OperationalStatus: Unknown,
			DataSource:        "addisbiz",
			Sources:           []string{"addisbiz"},
		},
	}

	// Index the businesses
	err = searcher.BulkIndex(ctx, testBusinesses)
	require.NoError(t, err, "Failed to index test businesses")

	t.Run("SearchByName_ExistingQuery", func(t *testing.T) {
		// Test searching for "coffee"
		results, err := searcher.SearchByName(ctx, "coffee", 10)

		require.NoError(t, err, "SearchByName should not return error")
		require.NotNil(t, results, "Results should not be nil")

		// Should return coffee-related businesses
		assert.Greater(t, len(results), 0, "Should return at least one result for 'coffee'")

		// Verify result structure
		for _, result := range results {
			assert.NotEqual(t, uuid.Nil, result.ID, "ID should not be nil")
			assert.NotNil(t, result.TIN, "TIN should not be nil")
			assert.NotEmpty(t, result.RegisteredName, "RegisteredName should not be empty")
			assert.NotEqual(t, BusinessType(""), result.BusinessType, "BusinessType should not be empty")
			assert.NotEqual(t, OperationalStatus(""), result.OperationalStatus, "OperationalStatus should not be empty")
			// Score is not properly extracted in current implementation, but structure should be correct
		}

		// Check that results contain expected businesses
		foundCoffee := false
		foundECT := false
		for _, result := range results {
			if result.RegisteredName == "Addis Ababa Coffee Export PLC" {
				foundCoffee = true
			}
			if result.RegisteredName == "Ethiopian Coffee Traders Ltd" {
				foundECT = true
			}
		}
		assert.True(t, foundCoffee || foundECT, "Should find at least one coffee-related business")
	})

	t.Run("SearchByName_DirectoryRowHasNilTIN", func(t *testing.T) {
		results, err := searcher.SearchByName(ctx, "AARAN", 10)

		require.NoError(t, err, "SearchByName should not return error")
		require.NotNil(t, results, "Results should not be nil")

		var found *BusinessSearchResult
		for i := range results {
			if results[i].RegisteredName == "AARAN HOTEL" {
				found = &results[i]
				break
			}
		}
		require.NotNil(t, found, "Should find the directory row")
		assert.Nil(t, found.TIN, "directory row TIN should be nil")
		assert.Equal(t, "addisbiz", found.DataSource)
		assert.Equal(t, []string{"addisbiz"}, found.Sources)
	})

	t.Run("SearchByName_PartialMatch", func(t *testing.T) {
		// Test searching for "addis"
		results, err := searcher.SearchByName(ctx, "addis", 10)

		require.NoError(t, err, "SearchByName should not return error")
		assert.NotNil(t, results, "Results should not be nil")

		// Should return Addis Ababa related business
		found := false
		for _, result := range results {
			if result.RegisteredName == "Addis Ababa Coffee Export PLC" {
				found = true
				break
			}
		}
		assert.True(t, found, "Should find Addis Ababa business")
	})

	t.Run("SearchByName_TradeName", func(t *testing.T) {
		// Test searching for trade name
		results, err := searcher.SearchByName(ctx, "AA Coffee", 10)

		require.NoError(t, err, "SearchByName should not return error")
		assert.NotNil(t, results, "Results should not be nil")

		// Should find business with trade name "AA Coffee"
		found := false
		for _, result := range results {
			if result.TradeName != nil && *result.TradeName == "AA Coffee" {
				found = true
				break
			}
		}
		assert.True(t, found, "Should find business by trade name")
	})

	t.Run("SearchByName_NoMatches", func(t *testing.T) {
		// Test searching for non-existent term
		results, err := searcher.SearchByName(ctx, "nonexistentbusiness", 10)

		require.NoError(t, err, "SearchByName should not return error")
		assert.NotNil(t, results, "Results should not be nil")
		assert.Len(t, results, 0, "Should return empty results for non-existent query")
	})

	t.Run("SearchByName_LimitParameter", func(t *testing.T) {
		// Test limit parameter
		results, err := searcher.SearchByName(ctx, "company", 2)

		require.NoError(t, err, "SearchByName should not return error")
		assert.NotNil(t, results, "Results should not be nil")
		assert.LessOrEqual(t, len(results), 2, "Should respect limit parameter")
	})

	t.Run("SearchByName_EmptyQuery", func(t *testing.T) {
		// Test empty query (should return empty results)
		results, err := searcher.SearchByName(ctx, "", 10)

		require.NoError(t, err, "SearchByName should not return error")
		assert.NotNil(t, results, "Results should not be nil")
		// Empty query might return all results or none depending on Typesense behavior
	})

	t.Run("SearchByName_LargeLimit", func(t *testing.T) {
		// Test large limit
		results, err := searcher.SearchByName(ctx, "company", 100)

		require.NoError(t, err, "SearchByName should not return error")
		assert.NotNil(t, results, "Results should not be nil")
		assert.LessOrEqual(t, len(results), len(testBusinesses), "Should not return more results than indexed")
	})
}

func TestBusinessSearchDocumentAlwaysIncludesDataSource(t *testing.T) {
	t.Run("defaults empty data source to manual", func(t *testing.T) {
		doc := businessSearchDocument(&Business{ID: uuid.New(), RegisteredName: "AARAN HOTEL"})

		assert.Equal(t, "manual", doc["data_source"])
		_, hasTIN := doc["tin"]
		assert.False(t, hasTIN, "nil TIN must be omitted")
	})

	t.Run("keeps directory data source and sources", func(t *testing.T) {
		b := &Business{
			ID:             uuid.New(),
			RegisteredName: "AARAN HOTEL",
			DataSource:     "addisbiz",
			Sources:        []string{"addisbiz"},
		}

		doc := businessSearchDocument(b)

		assert.Equal(t, "addisbiz", doc["data_source"])
		assert.Equal(t, []string{"addisbiz"}, doc["sources"])
	})
}
