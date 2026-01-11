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
		Name:  "businesses",
		Fields: []TypesenseFieldDefinition{
			{Name: "id", Type: "string", Facet: false},
			{Name: "tin", Type: "string", Facet: true},
			{Name: "registered_name", Type: "string", Facet: false},
			{Name: "trade_name", Type: "string", Facet: false, Optional: true},
			{Name: "business_type", Type: "string", Facet: true},
			{Name: "operational_status", Type: "string", Facet: true},
		},
		DefaultSortingField: "registered_name",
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
	defer resp.Body.Close()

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
	defer resp.Body.Close()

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
	defer resp.Body.Close()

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
	defer resp.Body.Close()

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