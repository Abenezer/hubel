package shegergebeta

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlaceTypesCoverEveryPublishedType(t *testing.T) {
	assert.Equal(t, []string{"RESTAURANTS", "CAFES", "HOTELS", "CATERINGS"}, placeTypeEnums())
	for _, spec := range placeTypes {
		assert.NotEmpty(t, spec.Path)
		assert.NotEmpty(t, spec.SectorSlug)
		assert.NotEmpty(t, spec.CategorySlug)
	}
}

func placeTypeEnums() []string {
	out := make([]string, 0, len(placeTypes))
	for _, spec := range placeTypes {
		out = append(out, spec.Type)
	}
	return out
}

func TestPlaceTypeForIsExact(t *testing.T) {
	spec, ok := placeTypeFor("CAFES")
	require.True(t, ok)
	assert.Equal(t, "cafes", spec.Path)
	assert.Equal(t, "food-beverages", spec.SectorSlug)
	assert.Equal(t, "cafes", spec.CategorySlug)

	_, ok = placeTypeFor("cafes")
	assert.False(t, ok)
}

func TestCategoryForCarriesPublishedLink(t *testing.T) {
	a := NewWithBases("https://example.test", "https://api.test/graphql")
	category := a.categoryFor(placeTypes[2])
	assert.Equal(t, "Hotels", category.CategoryLabel)
	assert.Equal(t, "hospitality", category.SectorSlug)
	require.Len(t, category.Path, 1)
	assert.Equal(t, "https://example.test/hotels", category.Path[0].URL)
}
