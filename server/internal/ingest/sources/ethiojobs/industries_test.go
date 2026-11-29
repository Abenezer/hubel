package ethiojobs

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCategoryForMapsIndustryFirst(t *testing.T) {
	cat, ok := categoryFor("International Development", "Development")
	require.True(t, ok)
	assert.Equal(t, "associations-ngos", cat.SectorSlug)
	assert.Equal(t, "Development", cat.SectorLabel)
	assert.Equal(t, "International Development", cat.CategoryLabel)
	assert.Equal(t, "international-development", cat.CategorySlug)
	require.Len(t, cat.Path, 1)
	assert.Equal(t, "international-development", cat.Path[0].Slug)

	cat, ok = categoryFor("Construction Materials", "Materials")
	require.True(t, ok)
	assert.Equal(t, "construction", cat.SectorSlug)
}

func TestCategoryForFallsBackToParent(t *testing.T) {
	cat, ok := categoryFor("Unseen Industry", "Information Technology")
	require.True(t, ok)
	assert.Equal(t, "information-technology", cat.SectorSlug)
	assert.Equal(t, "Information Technology", cat.SectorLabel)
	assert.Equal(t, "unseen-industry", cat.CategorySlug)
}

func TestCategoryForUnknownIsEmpty(t *testing.T) {
	_, ok := categoryFor("", "")
	assert.False(t, ok)
	_, ok = categoryFor("Unseen Industry", "Unseen Sector")
	assert.False(t, ok)
}

func TestIndustrySlug(t *testing.T) {
	assert.Equal(t, "international-development", industrySlug("International Development"))
	assert.Equal(t, "trading-companies-and-distributors", industrySlug("Trading Companies & Distributors"))
	assert.Equal(t, "construction-and-engineering", industrySlug("Construction & Engineering"))
	assert.Equal(t, "diversified-consumer-services-education-services",
		industrySlug("Diversified Consumer Services (Education Services)"))
}

func TestParseDetailMapsIndustryToCategory(t *testing.T) {
	rec := parseFixture(t)
	require.Len(t, rec.Categories, 1)
	assert.Equal(t, "associations-ngos", rec.Categories[0].SectorSlug)
	assert.Equal(t, "international-development", rec.Categories[0].CategorySlug)
	assert.Equal(t, "associations-ngos", rec.SectorSlug)
	assert.Equal(t, "international-development", rec.CategorySlug)
	assert.False(t, hasFlag(t, rec, "industry_unmapped"))
}

func TestParseDetailFlagsUnknownIndustry(t *testing.T) {
	body := withCompanyField(t, "industry", `{"name":"Unseen Industry","parent_attribute":{"title":"Unseen Sector"}}`)
	res, err := New().Parse(detailItem("unmapped"), body)
	require.NoError(t, err)
	rec := res.Record
	assert.Empty(t, rec.Categories)
	assert.True(t, hasFlag(t, rec, "industry_unmapped"))
	assert.Equal(t, "Unseen Industry", attributeValue(t, rec, "industry"))
}
