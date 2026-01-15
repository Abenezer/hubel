package truauth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

// HTTPClient interface for testing
type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

// Error constants
var (
	ErrNetworkError    = &TruAuthError{Code: "NETWORK_ERROR", Message: "Network error while connecting to TruAuth"}
	ErrInvalidAPIKey   = &TruAuthError{Code: "INVALID_API_KEY", Message: "Invalid API key"}
	ErrExpiredAPIKey   = &TruAuthError{Code: "EXPIRED_API_KEY", Message: "API key has expired"}
	ErrInvalidSession  = &TruAuthError{Code: "INVALID_SESSION", Message: "Invalid session"}
	ErrExpiredSession  = &TruAuthError{Code: "EXPIRED_SESSION", Message: "Session has expired"}
)

// TruAuthError represents a TruAuth-specific error
type TruAuthError struct {
	Code    string
	Message string
}

func (e *TruAuthError) Error() string {
	return e.Message
}

// Client implements TruAuthClient with caching
type Client struct {
	baseURL    string
	httpClient HTTPClient
	cache      map[string]*cacheEntry
	cacheMutex sync.RWMutex
	cacheTTL   time.Duration
}

// cacheEntry represents a cached validation result
type cacheEntry struct {
	identity  *UserIdentity
	expiresAt time.Time
}

// NewClient creates a new TruAuth client
func NewClient(baseURL string, cacheTTL time.Duration) *Client {
	return &Client{
		baseURL:    baseURL,
		httpClient: &http.Client{Timeout: 10 * time.Second},
		cache:      make(map[string]*cacheEntry),
		cacheTTL:   cacheTTL,
	}
}

// SetHTTPClient allows injecting a custom HTTP client (for testing)
func (c *Client) SetHTTPClient(client HTTPClient) {
	c.httpClient = client
}

// ValidateAPIKey validates an API key against TruAuth
func (c *Client) ValidateAPIKey(ctx context.Context, apiKey string) (*UserIdentity, error) {
	// Check cache first
	if identity := c.getFromCache(apiKey); identity != nil {
		log.Debug().Str("api_key_suffix", apiKey[len(apiKey)-4:]).Msg("TruAuth cache hit")
		return identity, nil
	}

	// Cache miss, validate with TruAuth
	identity, err := c.validateWithTruAuth(ctx, apiKey)
	if err != nil {
		return nil, err
	}

	// Cache the result
	c.setCache(apiKey, identity)

	log.Debug().Str("api_key_suffix", apiKey[len(apiKey)-4:]).Msg("TruAuth validation successful")
	return identity, nil
}

// RefreshCache clears the cache
func (c *Client) RefreshCache() error {
	c.cacheMutex.Lock()
	defer c.cacheMutex.Unlock()

	c.cache = make(map[string]*cacheEntry)
	log.Info().Msg("TruAuth cache refreshed")
	return nil
}

// getFromCache retrieves a cached identity if valid
func (c *Client) getFromCache(apiKey string) *UserIdentity {
	c.cacheMutex.RLock()
	defer c.cacheMutex.RUnlock()

	entry, exists := c.cache[apiKey]
	if !exists {
		return nil
	}

	if time.Now().After(entry.expiresAt) {
		// Cache expired, remove it
		delete(c.cache, apiKey)
		return nil
	}

	return entry.identity
}

// setCache stores an identity in the cache
func (c *Client) setCache(apiKey string, identity *UserIdentity) {
	c.cacheMutex.Lock()
	defer c.cacheMutex.Unlock()

	c.cache[apiKey] = &cacheEntry{
		identity:  identity,
		expiresAt: time.Now().Add(c.cacheTTL),
	}
}

// validateWithTruAuth calls the TruAuth API
func (c *Client) validateWithTruAuth(ctx context.Context, apiKey string) (*UserIdentity, error) {
	url := fmt.Sprintf("%s/validate", c.baseURL)

	req, err := http.NewRequestWithContext(ctx, "POST", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		log.Error().Err(err).Msg("TruAuth network error")
		return nil, ErrNetworkError
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			log.Error().Err(closeErr).Msg("failed to close TruAuth response body")
		}
	}()

	switch resp.StatusCode {
	case http.StatusOK:
		var identity UserIdentity
		if err := json.NewDecoder(resp.Body).Decode(&identity); err != nil {
			log.Error().Err(err).Msg("Failed to decode TruAuth response")
			return nil, fmt.Errorf("invalid response format: %w", err)
		}
		return &identity, nil

	case http.StatusUnauthorized:
		log.Warn().Msg("TruAuth returned 401 - invalid API key")
		return nil, ErrInvalidAPIKey

	case http.StatusForbidden:
		log.Warn().Msg("TruAuth returned 403 - expired API key")
		return nil, ErrExpiredAPIKey

	default:
		log.Error().Int("status_code", resp.StatusCode).Msg("TruAuth unexpected response")
		return nil, fmt.Errorf("TruAuth validation failed with status %d", resp.StatusCode)
	}
}

// GetSession retrieves session information from TruAuth
func (c *Client) GetSession(ctx context.Context, cookieHeader string) (*SessionIdentity, error) {
	url := fmt.Sprintf("%s/api/auth/get-session", c.baseURL)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	// Forward the Cookie header exactly as received
	req.Header.Set("Cookie", cookieHeader)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		log.Error().Err(err).Msg("TruAuth session network error")
		return nil, ErrNetworkError
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			log.Error().Err(closeErr).Msg("failed to close TruAuth session response body")
		}
	}()

	switch resp.StatusCode {
	case http.StatusOK:
		var session SessionIdentity
		if err := json.NewDecoder(resp.Body).Decode(&session); err != nil {
			log.Error().Err(err).Msg("Failed to decode TruAuth session response")
			return nil, fmt.Errorf("invalid session response format: %w", err)
		}
		
		// Convert session to UserIdentity format
		return &SessionIdentity{
			TruAuthUserID: session.TruAuthUserID,
			Email:         session.Email,
			Roles:         session.Roles,
			Permissions:   session.Permissions,
		}, nil

	case http.StatusUnauthorized:
		log.Warn().Msg("TruAuth returned 401 - invalid session")
		return nil, ErrInvalidSession

	case http.StatusForbidden:
		log.Warn().Msg("TruAuth returned 403 - expired session")
		return nil, ErrExpiredSession

	default:
		log.Error().Int("status_code", resp.StatusCode).Msg("TruAuth session unexpected response")
		return nil, fmt.Errorf("TruAuth session validation failed with status %d", resp.StatusCode)
	}
}
