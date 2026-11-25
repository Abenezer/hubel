// Package business provides domain models and business logic for the business registry.
package business

import (
	"encoding/json"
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

// ClaimState is the relationship between a registry row and Hubel users. It is
// derived from memberships and profiles, never stored on businesses.
type ClaimState string

const (
	ClaimUnclaimed ClaimState = "unclaimed"
	ClaimClaimed   ClaimState = "claimed"
	ClaimPublished ClaimState = "published"
)

// ActivityGroup is one licence activity/subgroup from the portal.
type ActivityGroup struct {
	Code        int64  `json:"code,omitempty"`
	Description string `json:"description,omitempty"`
}

// BusinessLicense is one government licence attached to a business. A TIN can
// have many. DetailFetchedAt is nil when only the registration summary is known.
type BusinessLicense struct {
	ID                uuid.UUID       `json:"id,omitempty"`
	BusinessID        uuid.UUID       `json:"business_id,omitempty"`
	MainGUID          *uuid.UUID      `json:"main_guid,omitempty"`
	LicenseNumber     string          `json:"license_number"`
	TradeName         *string         `json:"trade_name,omitempty"`
	Status            int             `json:"status"`
	StatusDescription *string         `json:"status_description,omitempty"`
	Capital           *float64        `json:"capital,omitempty"`
	Region            *string         `json:"region,omitempty"`
	Zone              *string         `json:"zone,omitempty"`
	Woreda            *string         `json:"woreda,omitempty"`
	Kebele            *string         `json:"kebele,omitempty"`
	HouseNo           *string         `json:"house_no,omitempty"`
	MobilePhone       *string         `json:"mobile_phone,omitempty"`
	RegularPhone      *string         `json:"regular_phone,omitempty"`
	RenewedFrom       *string         `json:"renewed_from,omitempty"`
	RenewedTo         *string         `json:"renewed_to,omitempty"`
	CancellationDate  *string         `json:"cancellation_date,omitempty"`
	ActivityGroups    []ActivityGroup `json:"activity_groups,omitempty"`
	DetailFetchedAt   *time.Time      `json:"detail_fetched_at,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
}

// Manager is a public manager/owner name from the registration payload. Photos
// and manager phones are never stored or returned.
type Manager struct {
	Position *string `json:"position,omitempty"`
	Name     *string `json:"name,omitempty"`
	NameEN   *string `json:"name_en,omitempty"`
}

// RegistryProbe is the source-local probe state for one TIN. It is returned by
// the TIN lookup so the API can explain a partial or failed cache entry.
type RegistryProbe struct {
	TIN            string          `json:"tin"`
	Status         string          `json:"status"`
	Attempts       int             `json:"attempts"`
	LastHTTPStatus int             `json:"last_http_status,omitempty"`
	LastError      string          `json:"last_error,omitempty"`
	NextAttemptAt  *time.Time      `json:"next_attempt_at,omitempty"`
	QualityFlags   json.RawMessage `json:"quality_flags,omitempty"`
}

// Detail is the enriched TIN lookup response: the canonical business plus the
// registry-only licence, manager, and claim information.
type Detail struct {
	Business
	ClaimState ClaimState        `json:"claim_state"`
	Licenses   []BusinessLicense `json:"licenses"`
	Managers   []Manager         `json:"managers"`
}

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
