// Package truauth provides client functionality for interacting with the TruAuth service.
package truauth

import (
	"context"
)

// UserIdentity represents the identity of a user from TruAuth
type UserIdentity struct {
	UserID      string   `json:"user_id"`
	Roles       []string `json:"roles"`
	Permissions []string `json:"permissions"`
}

// TruAuthClient defines the interface for TruAuth client
type TruAuthClient interface {
	// ValidateAPIKey validates an API key against TruAuth service
	ValidateAPIKey(ctx context.Context, apiKey string) (*UserIdentity, error)

	// RefreshCache refreshes the entire cache (useful for admin operations)
	RefreshCache() error
}
