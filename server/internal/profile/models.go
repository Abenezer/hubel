package profile

import (
	"time"

	"github.com/google/uuid"
)

// PublishStatus represents the publication state of a profile
type PublishStatus string

const (
	PublishStatusDraft     PublishStatus = "draft"
	PublishStatusPublished PublishStatus = "published"
)

// Profile represents the public-facing profile content for a business
type Profile struct {
	BusinessID               uuid.UUID      `json:"business_id" db:"business_id"`
	PublishStatus            PublishStatus  `json:"publish_status" db:"publish_status"`
	PublishedAt              *time.Time     `json:"published_at,omitempty" db:"published_at"`

	// Profile content fields
	Headline        *string   `json:"headline,omitempty" db:"headline"`
	Description     *string   `json:"description,omitempty" db:"description"`
	WebsiteURL      *string   `json:"website_url,omitempty" db:"website_url"`
	PublicPhone     *string   `json:"public_phone,omitempty" db:"public_phone"`
	PublicEmail     *string   `json:"public_email,omitempty" db:"public_email"`
	PublicAddress   *string   `json:"public_address,omitempty" db:"public_address"`
	ServiceCategories []string `json:"service_categories,omitempty" db:"service_categories"`
	OpeningHours    interface{} `json:"opening_hours,omitempty" db:"opening_hours"` // JSONB

	// Completion snapshot fields
	CompletionPercent           int       `json:"completion_percent" db:"completion_percent"`
	CompletionSectionsCompleted []string `json:"completion_sections_completed" db:"completion_sections_completed"`
	CompletionUpdatedAt         time.Time `json:"completion_updated_at" db:"completion_updated_at"`

	// Timestamps
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}