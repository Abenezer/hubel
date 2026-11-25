package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
)

// TypesenseCollectionSchema defines the structure for the businesses collection
type TypesenseCollectionSchema struct {
	Name                string                     `json:"name"`
	Fields              []TypesenseFieldDefinition `json:"fields"`
	DefaultSortingField string                     `json:"default_sorting_field"`
}

// TypesenseFieldDefinition defines a field in the Typesense collection
type TypesenseFieldDefinition struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Facet    bool   `json:"facet,omitempty"`
	Optional bool   `json:"optional,omitempty"`
}

// TypesenseCollectionResponse represents a collection response from Typesense
type TypesenseCollectionResponse struct {
	Name string `json:"name"`
}

// HTTPClient interface for testing
type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

type realHTTPClient struct{}

func (c *realHTTPClient) Do(req *http.Request) (*http.Response, error) {
	return http.DefaultClient.Do(req)
}

func main() {
	// Load configuration from environment
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		databaseURL = "postgres://postgres:postgres@localhost:5432/hubel?sslmode=disable"
	}

	typesenseURL := os.Getenv("TYPESENSE_URL")
	if typesenseURL == "" {
		typesenseURL = "http://localhost:8108"
	}

	typesenseAPIKey := os.Getenv("TYPESENSE_API_KEY")
	if typesenseAPIKey == "" {
		typesenseAPIKey = "dev-xyz123"
	}

	client := &realHTTPClient{}

	// Define the collection schema
	schema := TypesenseCollectionSchema{
		Name: "businesses",
		Fields: []TypesenseFieldDefinition{
			{Name: "id", Type: "string", Facet: false},
			{Name: "tin", Type: "string", Facet: true, Optional: true},
			{Name: "registered_name", Type: "string", Facet: false},
			{Name: "registered_name_am", Type: "string", Optional: true},
			{Name: "trade_name", Type: "string", Facet: false, Optional: true},
			{Name: "business_type", Type: "string", Facet: true},
			{Name: "operational_status", Type: "string", Facet: true},
			{Name: "data_source", Type: "string", Facet: true},
			{Name: "sources", Type: "string[]", Optional: true},
		},
	}

	// Check if collection already exists
	collectionExists, err := checkCollectionExists(client, typesenseURL, typesenseAPIKey, "businesses")
	if err != nil {
		log.Printf("Warning: Could not check existing collections: %v", err)
	}

	if collectionExists {
		// Delete existing collection first
		log.Println("Collection 'businesses' already exists. Deleting it first...")
		err := deleteCollection(client, typesenseURL, typesenseAPIKey, "businesses")
		if err != nil {
			log.Fatalf("Failed to delete existing collection: %v", err)
		}
		log.Println("Existing collection deleted successfully")
	}

	// Create the collection
	log.Println("Creating Typesense collection 'businesses'...")
	err = createCollection(client, typesenseURL, typesenseAPIKey, schema)
	if err != nil {
		log.Fatalf("Failed to create collection: %v", err)
	}

	log.Println("✅ Typesense collection 'businesses' created successfully!")

	// Verify collection was created
	createdCollection, err := getCollection(client, typesenseURL, typesenseAPIKey, "businesses")
	if err != nil {
		log.Fatalf("Failed to retrieve created collection: %v", err)
	}

	log.Printf("Collection details: %+v", createdCollection)

	// Index existing business data
	log.Println("Indexing business data from database...")
	err = indexBusinessData(client, databaseURL, typesenseURL, typesenseAPIKey, "businesses")
	if err != nil {
		log.Fatalf("Failed to index business data: %v", err)
	}

	log.Println("✅ Business data indexed successfully!")
}

func checkCollectionExists(client HTTPClient, baseURL, apiKey, collectionName string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/collections", nil)
	if err != nil {
		return false, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("X-TYPESENSE-API-KEY", apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Errorf("request failed: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			log.Printf("failed to close Typesense collections response body: %v", closeErr)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return false, fmt.Errorf("unexpected status code: %d, body: %s", resp.StatusCode, string(body))
	}

	var collections []TypesenseCollectionResponse
	err = json.NewDecoder(resp.Body).Decode(&collections)
	if err != nil {
		return false, fmt.Errorf("failed to decode response: %w", err)
	}

	for _, coll := range collections {
		if coll.Name == collectionName {
			return true, nil
		}
	}

	return false, nil
}

func deleteCollection(client HTTPClient, baseURL, apiKey, collectionName string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "DELETE", baseURL+"/collections/"+collectionName, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("X-TYPESENSE-API-KEY", apiKey)

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			log.Printf("failed to close Typesense delete response body: %v", closeErr)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("unexpected status code: %d, body: %s", resp.StatusCode, string(body))
	}

	return nil
}

func createCollection(client HTTPClient, baseURL, apiKey string, schema TypesenseCollectionSchema) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	schemaJSON, err := json.Marshal(schema)
	if err != nil {
		return fmt.Errorf("failed to marshal schema: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", baseURL+"/collections", bytes.NewBuffer(schemaJSON))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("X-TYPESENSE-API-KEY", apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("unexpected status code: %d, body: %s", resp.StatusCode, string(body))
	}

	return nil
}

func getCollection(client HTTPClient, baseURL, apiKey, collectionName string) (*TypesenseCollectionResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/collections/"+collectionName, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("X-TYPESENSE-API-KEY", apiKey)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			log.Printf("failed to close Typesense get-collection response body: %v", closeErr)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("unexpected status code: %d, body: %s", resp.StatusCode, string(body))
	}

	var collection TypesenseCollectionResponse
	err = json.NewDecoder(resp.Body).Decode(&collection)
	if err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return &collection, nil
}

func indexBusinessData(client HTTPClient, databaseURL, typesenseURL, apiKey, collectionName string) error {
	// Connect to database
	conn, err := pgx.Connect(context.Background(), databaseURL)
	if err != nil {
		return fmt.Errorf("failed to connect to database: %w", err)
	}
	defer func() {
		_ = conn.Close(context.Background())
	}()

	// Query businesses
	rows, err := conn.Query(context.Background(), `
		SELECT id, tin, registered_name, trade_name, business_type, operational_status, data_source,
			COALESCE((
				SELECT array_agg(bs.source ORDER BY bs.source)
				FROM business_sources bs
				WHERE bs.business_id = businesses.id
			), '{}') AS sources
		FROM businesses
		WHERE deleted_at IS NULL AND merged_into IS NULL
	`)
	if err != nil {
		return fmt.Errorf("failed to query businesses: %w", err)
	}
	defer rows.Close()

	var documents []map[string]interface{}
	count := 0

	for rows.Next() {
		var id, registeredName, businessType, operationalStatus, dataSource string
		var tin, tradeName *string
		var sources []string

		err := rows.Scan(&id, &tin, &registeredName, &tradeName, &businessType, &operationalStatus, &dataSource, &sources)
		if err != nil {
			return fmt.Errorf("failed to scan business row: %w", err)
		}

		doc := map[string]interface{}{
			"id":                 id,
			"registered_name":    registeredName,
			"business_type":      businessType,
			"operational_status": operationalStatus,
			"data_source":        dataSource,
		}

		if tin != nil {
			doc["tin"] = *tin
		}

		if tradeName != nil {
			doc["trade_name"] = *tradeName
		}

		if len(sources) > 0 {
			doc["sources"] = sources
		}

		documents = append(documents, doc)
		count++
	}

	if err := rows.Err(); err != nil {
		return fmt.Errorf("error iterating rows: %w", err)
	}

	log.Printf("Found %d businesses to index", count)

	// Index documents in batches
	batchSize := 100
	totalIndexed := 0

	for i := 0; i < len(documents); i += batchSize {
		end := i + batchSize
		if end > len(documents) {
			end = len(documents)
		}

		batch := documents[i:end]

		// Create JSONL for batch import
		var jsonl bytes.Buffer
		for _, doc := range batch {
			jsonBytes, err := json.Marshal(doc)
			if err != nil {
				return fmt.Errorf("failed to marshal document: %w", err)
			}
			jsonl.Write(jsonBytes)
			jsonl.WriteByte('\n')
		}

		// Import batch
		err := importBatch(client, typesenseURL, apiKey, collectionName, jsonl.Bytes())
		if err != nil {
			return fmt.Errorf("failed to import batch %d-%d: %w", i+1, end, err)
		}

		totalIndexed += len(batch)
		log.Printf("Indexed batch %d-%d (%d documents)", i+1, end, len(batch))
	}

	log.Printf("Successfully indexed %d documents", totalIndexed)
	return nil
}

func importBatch(client HTTPClient, typesenseURL, apiKey, collectionName string, jsonl []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	url := fmt.Sprintf("%s/collections/%s/documents/import?action=create", typesenseURL, collectionName)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(jsonl))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("X-TYPESENSE-API-KEY", apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			log.Printf("failed to close Typesense import response body: %v", closeErr)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("import failed with status %d: %s", resp.StatusCode, string(body))
	}

	return nil
}
