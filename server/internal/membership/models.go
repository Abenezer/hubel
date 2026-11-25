package membership

import (
	"time"

	"github.com/google/uuid"
)

// Role represents a membership role for a business.
//
// Roles are intentionally modeled as strings to match the database representation
// and the values defined in specs/002-business-onboarding/data-model.md.
type Role string

const (
	RoleOwner  Role = "owner"
	RoleAdmin  Role = "admin"
	RoleEditor Role = "editor"
	RoleViewer Role = "viewer"
)

// Membership represents an authorized relationship between a user and a business.
//
// This is a lightweight domain model that can be constructed from sqlc-generated
// records in server/internal/database and consumed by authorization helpers.
type Membership struct {
	ID         uuid.UUID
	BusinessID uuid.UUID
	UserID     string
	Role       Role
	CreatedAt  time.Time
}

