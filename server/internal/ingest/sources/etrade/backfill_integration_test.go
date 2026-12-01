package etrade

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func insertLicenseGroups(t *testing.T, businessID uuid.UUID, number string, groups []ActivityGroup) {
	t.Helper()
	raw, err := json.Marshal(groups)
	require.NoError(t, err)
	_, err = testPool.Exec(context.Background(), `
		INSERT INTO business_licenses (business_id, license_number, activity_groups)
		VALUES ($1, $2, $3::jsonb)`, businessID, number, raw)
	require.NoError(t, err)
}

func insertCategoryRow(t *testing.T, businessID uuid.UUID, source, sectorSlug, sectorLabel, categorySlug, categoryLabel string) {
	t.Helper()
	_, err := testPool.Exec(context.Background(), `
		INSERT INTO business_categories (business_id, source, sector_slug, sector_label, category_slug, category_label)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		businessID, source, sectorSlug, sectorLabel, categorySlug, categoryLabel)
	require.NoError(t, err)
}

func TestBackfillCategoriesRebuildsEtradeRows(t *testing.T) {
	setupEtrade(t)

	first := insertBusinessRaw(t, "etrade", "FIRST TRADING", "0036747459")
	insertLicenseGroups(t, first, "LIC-1", []ActivityGroup{
		{Code: 71113, Description: "(71113) Land transport and related services"},
	})
	insertLicenseGroups(t, first, "LIC-2", []ActivityGroup{
		{Code: 51111, Description: "Road works contractor "},
		{Code: 71113, Description: "Land transport and related services"},
	})
	insertCategoryRow(t, first, "etrade", "other", "Other", "stale-category", "Stale Category")
	insertCategoryRow(t, first, "addisbiz", "hospitality", "Hospitality", "hotels", "Hotels")

	second := insertBusinessRaw(t, "etrade", "SECOND TRADING", "0036747460")
	insertLicenseGroups(t, second, "LIC-3", nil)
	insertCategoryRow(t, second, "etrade", "other", "Other", "stale-category", "Stale Category")

	report, err := BackfillCategories(context.Background(), testPool, 1)
	require.NoError(t, err)
	assert.Equal(t, 2, report.Businesses)
	assert.Equal(t, 4, report.Categories)
	assert.Equal(t, 1, report.Skipped, "the business with no activity groups is skipped")

	rows, err := testPool.Query(context.Background(), `
		SELECT business_id, category_slug, category_label
		FROM business_categories
		WHERE source = 'etrade'
		ORDER BY business_id, category_slug`)
	require.NoError(t, err)
	defer rows.Close()

	got := map[string]map[string]string{first.String(): {}, second.String(): {}}
	for rows.Next() {
		var businessID uuid.UUID
		var slug, label string
		require.NoError(t, rows.Scan(&businessID, &slug, &label))
		got[businessID.String()][slug] = label
	}
	require.NoError(t, rows.Err())

	assert.Equal(t, map[string]string{
		"construction":                        "Construction",
		"land-transport-and-related-services": "Land transport and related services",
		"road-works-contractor":               "Road works contractor",
		"transport-storage-communication":     "Transport, Storage & Communication",
	}, got[first.String()])
	assert.Empty(t, got[second.String()], "stale etrade rows are removed")

	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_categories WHERE source = 'addisbiz'`),
		"other sources are untouched")
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_categories WHERE category_slug = 'hotels'`))

	again, err := BackfillCategories(context.Background(), testPool, 1)
	require.NoError(t, err)
	assert.Equal(t, report, again, "the backfill is idempotent")
}
