// Package truauth provides client functionality for interacting with the TruAuth service.
package truauth

import (
	"context"
)

// UserIdentity represents the identity of a user from TruAuth
type UserIdentity struct {
	UserID      string   `json:"user_id"`
	Email       string   `json:"email,omitempty"`
	Roles       []string `json:"roles"`
	Permissions []string `json:"permissions"`
}

// SessionIdentity represents the session data returned by TruAuth
type SessionIdentity struct {
	TruAuthUserID string   `json:"truauth_user_id,omitempty"`
	Email         string   `json:"email,omitempty"`
	Roles         []string `json:"roles,omitempty"`
	Permissions   []string `json:"permissions,omitempty"`
}

// TruAuthClient defines the interface for TruAuth client
type TruAuthClient interface {
	// ValidateAPIKey validates an API key against TruAuth service
	ValidateAPIKey(ctx context.Context, apiKey string) (*UserIdentity, error)

	// GetSession retrieves session information from TruAuth
	GetSession(ctx context.Context, cookieHeader string) (*SessionIdentity, error)

	// RefreshCache refreshes the entire cache (useful for admin operations)
	RefreshCache() error
}
