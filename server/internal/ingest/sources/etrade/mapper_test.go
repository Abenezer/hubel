package etrade

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/business"
)

func fixture[T any](t *testing.T, name string) *T {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	var out T
	require.NoError(t, json.Unmarshal(raw, &out))
	return &out
}

func legalTypes() map[string]business.BusinessType {
	return map[string]business.BusinessType{"1": business.SoleProprietorship}
}

func hasFlag(flags []string, want string) bool {
	for _, flag := range flags {
		if flag == want {
			return true
		}
	}
	return false
}

func TestMapsSoleProprietor(t *testing.T) {
	reg := fixture[Registration](t, "reg_sole_proprietor.json")
	detail := fixture[LicenseDetail](t, "license_detail_sole.json")

	rec, err := BuildRecord(reg, map[string]*LicenseDetail{detail.LicenceNumber: detail}, legalTypes())
	require.NoError(t, err)

	assert.Equal(t, "ASSEFA DEMISSE WELDEMARIAM", rec.Name)
	assert.Equal(t, "0036747459", rec.TIN)
	assert.Equal(t, "AA/BO/01/1/0003563/2012", rec.SourceKey)
	assert.Equal(t, "registration", rec.Kind)
	assert.Equal(t, "etrade", rec.Extras["data_source"])
	assert.Equal(t, "አሰፋ ደምሴ ወልደማርያም", rec.Extras["registered_name_am"])
	assert.Equal(t, "ASSEFA DEMISSE WELDEMARIAM", rec.Extras["trade_name"])
	assert.Equal(t, "active", rec.Extras["operational_status"])
	assert.Equal(t, string(business.SoleProprietorship), rec.Extras["business_type"])
	assert.Equal(t, "AA/BO/01/1/0003563/2012", rec.Extras["source_reg_no"])
	assert.InDelta(t, 80000.0, rec.Extras["paid_up_capital"], 0.01)

	regDate, ok := rec.Extras["registration_date"].(time.Time)
	require.True(t, ok, "registration_date should be a time.Time")
	assert.Equal(t, "2020-04-15", regDate.Format("2006-01-02"))

	assert.Equal(t, "1440, 01, Bole", rec.Address.Street)
	assert.Equal(t, "Addis Ababa", rec.Address.City)
	assert.Equal(t, "Addis Ababa", rec.Address.Region)
	assert.Equal(t, "Ethiopia", rec.Address.Country)

	require.Len(t, rec.Phones, 1, "mobile and regular phone are the same number")
	assert.Equal(t, "mobile", rec.Phones[0].Kind)
	assert.Equal(t, "0913566550", rec.Phones[0].Number)

	licenses, ok := rec.Extras["licenses"].([]LicenseRecord)
	require.True(t, ok)
	require.Len(t, licenses, 1)
	assert.Equal(t, "AACATB/14/673/43371532/2018", licenses[0].LicenseNumber)
	assert.Equal(t, 1, licenses[0].Status)
	require.NotNil(t, licenses[0].DetailFetchedAt)
	require.Len(t, licenses[0].ActivityGroups, 1)
	assert.EqualValues(t, 71113, licenses[0].ActivityGroups[0].Code)

	managers, ok := rec.Extras["managers"].([]ManagerRecord)
	require.True(t, ok)
	require.Len(t, managers, 1)
	assert.Equal(t, "Manager", managers[0].Position)
	assert.Equal(t, "ASSEFA DEMISSE", managers[0].NameEN)

	assert.False(t, hasFlag(rec.Flags, "missing_address"))
	assert.False(t, hasFlag(rec.Flags, "missing_phone"))
	assert.False(t, hasFlag(rec.Flags, "no_licenses"))
	assert.False(t, hasFlag(rec.Flags, "partial_detail"))

	raw, err := json.Marshal(rec.Raw)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "BASE64PHOTO")
	assert.NotContains(t, string(raw), `"Photo"`)
}

func TestBuildRecordDerivesCategoriesFromSubGroups(t *testing.T) {
	reg := fixture[Registration](t, "reg_sole_proprietor.json")
	detail := fixture[LicenseDetail](t, "license_detail_sole.json")

	rec, err := BuildRecord(reg, map[string]*LicenseDetail{detail.LicenceNumber: detail}, legalTypes())
	require.NoError(t, err)

	require.Len(t, rec.Categories, 2)
	assert.Equal(t, "other", rec.Categories[0].SectorSlug)
	assert.Equal(t, "Other", rec.Categories[0].SectorLabel)
	assert.Equal(t, "Land transport and related services", rec.Categories[0].CategoryLabel)
	assert.Equal(t, "land-transport-and-related-services", rec.Categories[0].CategorySlug)
	assert.Equal(t, "Transport, Storage & Communication", rec.Categories[1].CategoryLabel)
	assert.Equal(t, "transport-storage-communication", rec.Categories[1].CategorySlug)

	assert.Equal(t, "Other", rec.Sector)
	assert.Equal(t, "other", rec.SectorSlug)
	assert.Equal(t, "Land transport and related services", rec.Category)
	assert.Equal(t, "land-transport-and-related-services", rec.CategorySlug)
}

func TestCategoriesFromActivityGroups(t *testing.T) {
	cases := []struct {
		name   string
		groups []ActivityGroup
		want   []string
	}{
		{
			name:   "strips code prefix and adds division",
			groups: []ActivityGroup{{Code: 51111, Description: "Road works contractor "}},
			want:   []string{"Road works contractor", "Construction"},
		},
		{
			name:   "keeps an unprefixed description",
			groups: []ActivityGroup{{Code: 71113, Description: "Land transport and related services"}},
			want:   []string{"Land transport and related services", "Transport, Storage & Communication"},
		},
		{
			name: "deduplicates repeated groups",
			groups: []ActivityGroup{
				{Code: 71113, Description: "(71113) Land transport and related services"},
				{Code: 71113, Description: "Land transport and related services"},
			},
			want: []string{"Land transport and related services", "Transport, Storage & Communication"},
		},
		{
			name:   "division ten uses the 10 prefix",
			groups: []ActivityGroup{{Code: 10110, Description: "(10110) Foreign government representation"}},
			want:   []string{"Foreign government representation", "NGOs, Foreign Representatives & Other"},
		},
		{
			name:   "missing code yields the subgroup only",
			groups: []ActivityGroup{{Description: "General trading"}},
			want:   []string{"General trading"},
		},
		{
			name:   "empty description yields only the division",
			groups: []ActivityGroup{{Code: 71113, Description: "  "}},
			want:   []string{"Transport, Storage & Communication"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			categories := categoriesFromActivityGroups(tc.groups)
			labels := make([]string, 0, len(categories))
			for _, category := range categories {
				assert.Equal(t, "other", category.SectorSlug)
				assert.Equal(t, "Other", category.SectorLabel)
				labels = append(labels, category.CategoryLabel)
			}
			assert.Equal(t, tc.want, labels)
		})
	}
}

func TestEmptyRegNoIsInvalid(t *testing.T) {
	reg := fixture[Registration](t, "reg_sole_proprietor.json")
	reg.RegNo = "  "

	_, err := BuildRecord(reg, nil, legalTypes())
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidRecord)
}

func TestAggregatesMultipleLicences(t *testing.T) {
	reg := fixture[Registration](t, "reg_multi_license.json")
	first := reg.Businesses[0]
	second := reg.Businesses[1]

	details := map[string]*LicenseDetail{
		first.LicenceNumber: {
			LicenceNumber: first.LicenceNumber,
			TradeName:     strPtr("OLD NAME"),
			Status:        1,
			RenewedTo:     "2025-01-01T00:00:00",
		},
		second.LicenceNumber: {
			LicenceNumber: second.LicenceNumber,
			TradeName:     strPtr("NEW NAME"),
			Status:        1,
			RenewedTo:     "2026-01-01T00:00:00",
			AddressInfo:   &AddressInfo{HouseNo: strPtr("9"), Region: strPtr("Oromia")},
		},
	}

	rec, err := BuildRecord(reg, details, legalTypes())
	require.NoError(t, err)

	assert.Equal(t, "active", rec.Extras["operational_status"])
	assert.Equal(t, "NEW NAME", rec.Extras["trade_name"], "primary is the active licence with the latest renewal")

	licenses := rec.Extras["licenses"].([]LicenseRecord)
	require.Len(t, licenses, 2)
}

func TestNoLicencesIsUnknown(t *testing.T) {
	reg := fixture[Registration](t, "reg_no_license.json")

	rec, err := BuildRecord(reg, nil, legalTypes())
	require.NoError(t, err)

	assert.Equal(t, "unknown", rec.Extras["operational_status"])
	assert.True(t, hasFlag(rec.Flags, "no_licenses"))

	licenses := rec.Extras["licenses"].([]LicenseRecord)
	assert.Empty(t, licenses)
}

func TestAllCancelledIsClosed(t *testing.T) {
	reg := fixture[Registration](t, "reg_multi_license.json")
	details := map[string]*LicenseDetail{}
	for _, summary := range reg.Businesses {
		details[summary.LicenceNumber] = &LicenseDetail{
			LicenceNumber:    summary.LicenceNumber,
			Status:           0,
			CancellationDate: strPtr("2024-01-01T00:00:00"),
		}
	}

	rec, err := BuildRecord(reg, details, legalTypes())
	require.NoError(t, err)

	assert.Equal(t, "closed", rec.Extras["operational_status"])
}

func TestUnknownLegalConditionFallsBackToOther(t *testing.T) {
	reg := fixture[Registration](t, "reg_sole_proprietor.json")
	reg.LegalCondtion = "99"

	rec, err := BuildRecord(reg, nil, map[string]business.BusinessType{})
	require.NoError(t, err)

	assert.Equal(t, string(business.Other), rec.Extras["business_type"])
	assert.True(t, hasFlag(rec.Flags, "unknown_legal_condition"))
}

func TestUnparseableRegDateReturnsError(t *testing.T) {
	reg := fixture[Registration](t, "reg_sole_proprietor.json")
	reg.RegDate = "not-a-date"

	_, err := BuildRecord(reg, nil, legalTypes())
	require.Error(t, err)
}

func TestStripsPhotosRecursively(t *testing.T) {
	out, err := StripPhotos(map[string]any{
		"Top":   "x",
		"Photo": "top-secret",
		"Nested": map[string]any{
			"Photo": "nested-secret",
			"Keep":  "y",
		},
		"List": []any{map[string]any{"photo": "lower-secret", "Keep": "z"}},
	})
	require.NoError(t, err)

	assert.NotContains(t, string(out), "Photo")
	assert.NotContains(t, string(out), "photo")
	assert.NotContains(t, string(out), "secret")
	assert.Contains(t, string(out), `"Keep":"y"`)
	assert.Contains(t, string(out), `"Keep":"z"`)
}

func TestNullAddressAndSubGroupsDoNotPanic(t *testing.T) {
	reg := fixture[Registration](t, "reg_sole_proprietor.json")
	reg.Businesses[0].SubGroups = nil
	licenseNo := reg.Businesses[0].LicenceNumber

	rec, err := BuildRecord(reg, map[string]*LicenseDetail{
		licenseNo: {
			LicenceNumber: licenseNo,
			Status:        1,
			RenewedTo:     "2026-01-01T00:00:00",
			AddressInfo:   nil,
			SubGroups:     nil,
		},
	}, legalTypes())
	require.NoError(t, err)

	assert.Empty(t, rec.Address.Street)
	assert.Empty(t, rec.Address.Country, "a record with no address parts must not invent Ethiopia")
	assert.True(t, hasFlag(rec.Flags, "missing_address"))
	assert.True(t, hasFlag(rec.Flags, "missing_phone"))

	licenses := rec.Extras["licenses"].([]LicenseRecord)
	require.Len(t, licenses, 1)
	assert.Empty(t, licenses[0].ActivityGroups)
}

func strPtr(s string) *string { return &s }
