// Package business provides domain models and business logic for the business registry.
package business

import (
	"time"

	"github.com/google/uuid"
)

// BusinessType represents the legal structure of the business entity
type BusinessType string

const (
	SoleProprietorship    BusinessType = "sole_proprietorship"
	Partnership           BusinessType = "partnership"
	PrivateLimitedCompany BusinessType = "private_limited_company"
	Cooperative           BusinessType = "cooperative"
	NGO                   BusinessType = "ngo"
	GovernmentEntity      BusinessType = "government_entity"
)

// OperationalStatus represents the current operational state of the business
type OperationalStatus string

const (
	Active    OperationalStatus = "active"
	Inactive  OperationalStatus = "inactive"
	Suspended OperationalStatus = "suspended"
	Closed    OperationalStatus = "closed"
)

// Business represents an officially registered business entity
type Business struct {
	ID                uuid.UUID         `json:"id" db:"id"`
	TIN               string            `json:"tin" db:"tin"`
	RegisteredName    string            `json:"registered_name" db:"registered_name"`
	TradeName         *string           `json:"trade_name,omitempty" db:"trade_name"`
	BusinessType      BusinessType      `json:"business_type" db:"business_type"`
	OperationalStatus OperationalStatus `json:"operational_status" db:"operational_status"`
	RegistrationDate  time.Time         `json:"registration_date" db:"registration_date"`
	Address           string            `json:"address" db:"address"`
	ContactPhone      *string           `json:"contact_phone,omitempty" db:"contact_phone"`
	ContactEmail      *string           `json:"contact_email,omitempty" db:"contact_email"`
	CreatedAt         time.Time         `json:"created_at" db:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at" db:"updated_at"`
	DeletedAt         *time.Time        `json:"deleted_at,omitempty" db:"deleted_at"`
}
