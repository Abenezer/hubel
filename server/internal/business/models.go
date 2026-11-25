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
	// Other covers directory rows that do not expose a legal structure.
	// Manual create and CSV import reject it.
	Other BusinessType = "other"
)

// OperationalStatus represents the current operational state of the business
type OperationalStatus string

const (
	Active    OperationalStatus = "active"
	Inactive  OperationalStatus = "inactive"
	Suspended OperationalStatus = "suspended"
	Closed    OperationalStatus = "closed"
	// Unknown covers directory rows whose status is not published.
	// Manual create and CSV import reject it.
	Unknown OperationalStatus = "unknown"
)

// Business represents an officially registered business entity or a
// directory-sourced business. Directory rows may have no TIN, registration
// date, legal form, or contact method.
type Business struct {
	ID                uuid.UUID         `json:"id" db:"id"`
	TIN               *string           `json:"tin" db:"tin"`
	RegisteredName    string            `json:"registered_name" db:"registered_name"`
	TradeName         *string           `json:"trade_name,omitempty" db:"trade_name"`
	BusinessType      BusinessType      `json:"business_type" db:"business_type"`
	OperationalStatus OperationalStatus `json:"operational_status" db:"operational_status"`
	RegistrationDate  *time.Time        `json:"registration_date" db:"registration_date"`
	Address           string            `json:"address" db:"address"`
	ContactPhone      *string           `json:"contact_phone,omitempty" db:"contact_phone"`
	ContactEmail      *string           `json:"contact_email,omitempty" db:"contact_email"`
	Website           *string           `json:"website,omitempty" db:"website"`
	DataSource        string            `json:"data_source" db:"data_source"`
	Sources           []string          `json:"sources,omitempty" db:"sources"`
	QualityFlags      map[string]any    `json:"quality_flags,omitempty" db:"quality_flags"`
	SourceSyncedAt    *time.Time        `json:"source_synced_at,omitempty" db:"source_synced_at"`
	MergedInto        *uuid.UUID        `json:"merged_into,omitempty" db:"merged_into"`
	RegisteredNameAm  *string           `json:"registered_name_am,omitempty" db:"registered_name_am"`
	SourceRegNo       *string           `json:"source_reg_no,omitempty" db:"source_reg_no"`
	PaidUpCapital     *float64          `json:"paid_up_capital,omitempty" db:"paid_up_capital"`
	CreatedAt         time.Time         `json:"created_at" db:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at" db:"updated_at"`
	DeletedAt         *time.Time        `json:"deleted_at,omitempty" db:"deleted_at"`
}
