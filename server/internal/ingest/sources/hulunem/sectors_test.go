package hulunem

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSectorMapCoversEveryCategory(t *testing.T) {
	require.NotEmpty(t, allCategories)
	assert.Len(t, categorySector, len(allCategories), "every published category needs a sector")

	seen := make(map[string]bool, len(allCategories))
	for _, slug := range allCategories {
		assert.False(t, seen[slug], "duplicate category %q", slug)
		seen[slug] = true

		category, ok := categoryFor(slug)
		require.True(t, ok, "category %q is unmapped", slug)
		assert.NotEmpty(t, category.SectorSlug, slug)
		assert.NotEmpty(t, category.SectorLabel, slug)
		assert.Equal(t, slug, category.CategorySlug)
		assert.NotEmpty(t, category.CategoryLabel, slug)
	}
}

func TestCategoryForKnownSlugs(t *testing.T) {
	tests := map[string]string{
		"hotels":                "hospitality",
		"restaurants":           "food-beverages",
		"banks":                 "business-professional-services",
		"primary-schools":       "education-university-school-training",
		"software-companies":    "information-technology",
		"coffee-exporters":      "exporters",
		"import-export":         "importers",
		"construction":          "construction",
		"travel-agencies":       "tour-travel-car-rental",
		"federal-ministries":    "government-and-other-organizations",
		"ngos":                  "associations-ngos",
		"coffee-farms":          "agriculture",
		"car-dealers":           "automotive",
		"gyms":                  "family-community",
		"manufacturing":         "manufacturing-industry",
		"radio-stations":        "advertising-promotion",
		"passenger-transport-x": "",
	}
	for slug, want := range tests {
		category, ok := categoryFor(slug)
		if want == "" {
			assert.False(t, ok, slug)
			continue
		}
		require.True(t, ok, slug)
		assert.Equal(t, want, category.SectorSlug, slug)
	}
}
