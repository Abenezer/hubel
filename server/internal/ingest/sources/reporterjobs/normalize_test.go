package reporterjobs

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"hubel/server/internal/ingest"
)

func TestNormalizeAddress(t *testing.T) {
	cases := []struct {
		raw     string
		street  string
		city    string
		country string
	}{
		{"Addis Ababa, Ethiopia, Namibia Street Bole Atlas ET", "Namibia Street Bole Atlas", "Addis Ababa", "Ethiopia"},
		{"Addis Ababa, Ethiopia, Wello-Sefer Garad Building 3rd and 9th floor, ET", "Wello-Sefer Garad Building 3rd and 9th floor", "Addis Ababa", "Ethiopia"},
		{"Ethiopia", "", "", "Ethiopia"},
		{"Dubai, United Arab Emirates, ET", "Dubai, United Arab Emirates", "", ""},
		{"", "", "", ""},
		{"Adama, Ethiopia", "", "Adama", "Ethiopia"},
	}
	for _, c := range cases {
		got := normalizeAddress(c.raw)
		assert.Equal(t, ingest.Address{
			Street:  c.street,
			City:    c.city,
			Country: c.country,
		}, got, c.raw)
	}
}

func TestIndustrySlug(t *testing.T) {
	cases := map[string]string{
		"Advertising and Marketing":                       "advertising-and-marketing",
		"Agriculture, Fishing, Forestry":                  "agriculture-fishing-forestry",
		"Automotive and Aviation":                         "automotive-and-aviation",
		"Banking, Microfinance, Insurance":                "banking-microfinance-insurance",
		"Construction":                                    "construction",
		"Creative Arts, Design & Entertainment":           "creative-arts-design-and-entertainment",
		"Education, Academic":                             "education-academic",
		"Energy, Utilities, Environment":                  "energy-utilities-environment",
		"Engineering, Architecture":                       "engineering-architecture",
		"Finance and Economic":                            "finance-and-economic",
		"Food and Beverage":                               "food-and-beverage",
		"Governmental":                                    "governmental",
		"Health care, Medical":                            "health-care-medical",
		"Human resources, Talent Development, Recruiting": "human-resources-talent-development-recruiting",
		"ICT AND Telecommunication":                       "ict-and-telecommunication",
		"Legal Services":                                  "legal-services",
		"Manufacturing":                                   "manufacturing",
		"Media & Communications":                          "media-and-communications",
		"NGO / Non-Profit Associations / Humanitarian":    "ngo-non-profit-associations-humanitarian",
		"Pharmaceuticals":                                 "pharmaceuticals",
		"Real Estate and Rental and Leasing":              "real-estate-and-rental-and-leasing",
		"Retail, wholesale, FMCG":                         "retail-wholesale-fmcg",
		"School / University":                             "school-university",
		"Security & Law Enforcement":                      "security-and-law-enforcement",
		"Shipping & Logistics":                            "shipping-and-logistics",
		"Textiles, Clothing, Leather & Fashion":           "textiles-clothing-leather-and-fashion",
		"Transportation and Warehousing":                  "transportation-and-warehousing",
		"Hospitality & Tourism":                           "hospitality-and-tourism",
		"Events & Conferences":                            "events-and-conferences",
	}
	assert.Len(t, cases, 29)
	for label, want := range cases {
		assert.Equal(t, want, industrySlug(label), label)
	}
}
