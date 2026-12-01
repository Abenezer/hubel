package ethyp

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCategorySectorOnlyTargetsCanonicalSectors(t *testing.T) {
	canonical := map[string]bool{
		"exporters": true, "tour-travel-car-rental": true, "importers": true,
		"construction": true, "foreign-suppliers-to-ethiopia": true,
		"government-and-other-organizations": true, "associations-ngos": true,
		"education-university-school-training": true, "automotive": true,
		"family-community": true, "information-technology": true,
		"advertising-promotion": true, "food-beverages": true,
		"business-professional-services": true, "agriculture": true,
		"transport": true, "hospitality": true, "shopping": true,
		"health": true, "manufacturing-industry": true,
	}
	assert.Len(t, categorySector, 272)
	for siteSlug, sectorSlug := range categorySector {
		assert.True(t, canonical[sectorSlug], "%s maps to unknown sector %s", siteSlug, sectorSlug)
	}
}

func TestCategoryForBuildsPublishedLabelsAndSlugs(t *testing.T) {
	hotels, ok := categoryFor("Hotels")
	require.True(t, ok)
	assert.Equal(t, "hospitality", hotels.SectorSlug)
	assert.Equal(t, "Hospitality", hotels.SectorLabel)
	assert.Equal(t, "Hotels", hotels.CategoryLabel)
	assert.Equal(t, "hotels", hotels.CategorySlug)

	assoc, ok := categoryFor("Associations")
	require.True(t, ok)
	assert.Equal(t, "associations-ngos", assoc.SectorSlug)

	banks, ok := categoryFor("Bankscredit_unions")
	require.True(t, ok)
	assert.Equal(t, "Banks, Credit Unions", banks.CategoryLabel)

	// Music appears under both Entertainment & Media (4) and Shopping (82) on
	// the browse page; the category page itself reports 4, so the first group
	// occurrence wins.
	music, ok := categoryFor("Music")
	require.True(t, ok)
	assert.Equal(t, "advertising-promotion", music.SectorSlug)

	// Legal_services appears under two groups that both map to the same sector.
	legal, ok := categoryFor("Legal_services")
	require.True(t, ok)
	assert.Equal(t, "business-professional-services", legal.SectorSlug)

	_, ok = categoryFor("Not_A_Real_Category")
	assert.False(t, ok)
}
