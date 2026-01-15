package profile

import (
	"fmt"
	"strings"
)

// SectionID represents a profile completion section identifier
type SectionID string

const (
	SectionBasics   SectionID = "basics"
	SectionContact  SectionID = "contact"
	SectionLocation SectionID = "location"
	SectionServices SectionID = "services"
	SectionHours    SectionID = "hours"
	SectionMedia    SectionID = "media"
)

// SectionDefinition defines the requirements for a completion section
type SectionDefinition struct {
	ID          SectionID
	Name        string
	Description string
	IsRequired  bool
	Validator   func(*Profile) bool
}

// GetSectionDefinitions returns all profile completion section definitions
func GetSectionDefinitions() []SectionDefinition {
	return []SectionDefinition{
		{
			ID:          SectionBasics,
			Name:        "Basics",
			Description: "Basic information about your business",
			IsRequired:  true,
			Validator: func(p *Profile) bool {
				return p.Headline != nil && strings.TrimSpace(*p.Headline) != "" ||
					p.Description != nil && strings.TrimSpace(*p.Description) != ""
			},
		},
		{
			ID:          SectionContact,
			Name:        "Contact",
			Description: "How customers can reach you",
			IsRequired:  true,
			Validator: func(p *Profile) bool {
				return (p.PublicPhone != nil && strings.TrimSpace(*p.PublicPhone) != "") ||
					(p.PublicEmail != nil && strings.TrimSpace(*p.PublicEmail) != "")
			},
		},
		{
			ID:          SectionLocation,
			Name:        "Location",
			Description: "Where your business is located",
			IsRequired:  true,
			Validator: func(p *Profile) bool {
				return p.PublicAddress != nil && strings.TrimSpace(*p.PublicAddress) != ""
			},
		},
		{
			ID:          SectionServices,
			Name:        "Services",
			Description: "What services you offer",
			IsRequired:  true,
			Validator: func(p *Profile) bool {
				return p.ServiceCategories != nil && len(p.ServiceCategories) > 0
			},
		},
		{
			ID:          SectionHours,
			Name:        "Hours",
			Description: "When your business is open",
			IsRequired:  true,
			Validator: func(p *Profile) bool {
				return p.OpeningHours != nil
			},
		},
		{
			ID:          SectionMedia,
			Name:        "Media",
			Description: "Photos and images of your business",
			IsRequired:  false, // Optional for MVP
			Validator: func(p *Profile) bool {
				// For MVP, always consider media complete (no media_assets table yet)
				return true
			},
		},
	}
}

// CompletionSnapshot represents the current completion state of a profile
type CompletionSnapshot struct {
	Percent          int      `json:"percent"`
	TotalSections    int      `json:"total_sections"`
	SectionsCompleted []string `json:"sections_completed"`
}

// CalculateCompletion computes the completion percentage and completed sections for a profile
func CalculateCompletion(profile *Profile) CompletionSnapshot {
	sections := GetSectionDefinitions()
	var completedSections []string
	totalSections := len(sections)

	for _, section := range sections {
		if section.Validator(profile) {
			completedSections = append(completedSections, string(section.ID))
		}
	}

	percent := (len(completedSections) * 100) / totalSections

	return CompletionSnapshot{
		Percent:           percent,
		TotalSections:     totalSections,
		SectionsCompleted: completedSections,
	}
}

// IsPublishable returns true if the profile completion meets the minimum threshold for publishing
func IsPublishable(completion CompletionSnapshot) bool {
	return completion.Percent >= 50
}

// ValidateSectionID checks if a section ID is valid
func ValidateSectionID(id string) (SectionID, error) {
	sectionID := SectionID(id)
	sections := GetSectionDefinitions()

	for _, section := range sections {
		if section.ID == sectionID {
			return sectionID, nil
		}
	}

	return "", fmt.Errorf("invalid section ID: %s", id)
}