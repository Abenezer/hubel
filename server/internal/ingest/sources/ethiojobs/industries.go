package ethiojobs

import (
	"strings"

	"hubel/server/internal/ingest"
)

// industrySector maps a published industry to one of Hubel's canonical sector
// slugs. The site's taxonomy is GICS-style and open-ended, so unknown names are
// expected; the parent fallback below keeps them classified, and the raw name
// is always kept as an attribute and a category slug.
var industrySector = map[string]string{
	"international development":                          "associations-ngos",
	"local development":                                  "associations-ngos",
	"construction & engineering":                         "construction",
	"construction materials":                             "construction",
	"real estate management & development":               "construction",
	"trading companies & distributors":                   "importers",
	"it services":                                        "information-technology",
	"pharmaceuticals, biotechnology & life sciences":     "health",
	"diversified consumer services (education services)": "education-university-school-training",
	"food & staples retailing":                           "food-beverages",
	"commercial services & supplies":                     "business-professional-services",
	"investment companies (pe)":                          "business-professional-services",
	"machinery":                                          "manufacturing-industry",
	"building products":                                  "manufacturing-industry",
	"containers & packaging":                             "manufacturing-industry",
	"textiles, apparel & luxury goods":                   "manufacturing-industry",
	"personal products":                                  "manufacturing-industry",
	"oil, gas & consumables":                             "manufacturing-industry",
	"energy equipment & services":                        "manufacturing-industry",
	"water utilities":                                    "government-and-other-organizations",
	"security & law enforcement":                         "government-and-other-organizations",
	"transportation & warehousing":                       "transport",
	"shipping & logistics":                               "transport",
	"hospitality & tourism":                              "hospitality",
	"events & conferences":                               "hospitality",
	"retail, wholesale, fmcg":                            "shopping",
	"agriculture, fishing, forestry":                     "agriculture",
	"health care equipment & services":                   "health",
	"banks":                                              "business-professional-services",
	"insurance":                                          "business-professional-services",
	"capital markets":                                    "business-professional-services",
	"media & communications":                             "advertising-promotion",
	"telecommunication services":                         "information-technology",
	"software & services":                                "information-technology",
	"technology hardware & equipment":                    "information-technology",
}

// parentSector is the fallback for an industry name not yet in
// industrySector, keyed by the published GICS parent sector.
var parentSector = map[string]string{
	"industrials":            "manufacturing-industry",
	"materials":              "manufacturing-industry",
	"energy":                 "manufacturing-industry",
	"utilities":              "manufacturing-industry",
	"development":            "associations-ngos",
	"health care":            "health",
	"financials":             "business-professional-services",
	"information technology": "information-technology",
	"consumer discretionary": "shopping",
	"consumer staples":       "shopping",
	"real estate":            "construction",
	"communication services": "advertising-promotion",
	"transportation":         "transport",
}

// categoryFor resolves a published industry and its parent to one canonical
// sector. It returns false only when neither level is known.
func categoryFor(industry, parent string) (ingest.Category, bool) {
	industry = collapseWhitespace(industry)
	parent = collapseWhitespace(parent)
	if industry == "" && parent == "" {
		return ingest.Category{}, false
	}

	sectorSlug, ok := industrySector[strings.ToLower(industry)]
	if !ok {
		sectorSlug, ok = parentSector[strings.ToLower(parent)]
	}
	if !ok {
		return ingest.Category{}, false
	}

	slug := industrySlug(industry)
	if slug == "" {
		slug = industrySlug(parent)
	}
	label := parent
	if label == "" {
		label = industry
	}
	return ingest.Category{
		SectorLabel:   label,
		SectorSlug:    sectorSlug,
		CategoryLabel: industry,
		CategorySlug:  slug,
		Path:          []ingest.CategoryLink{{Label: industry, Slug: slug}},
	}, true
}

// industrySlug canonicalizes a published industry label for category slugs.
func industrySlug(label string) string {
	label = strings.ToLower(strings.TrimSpace(label))
	label = strings.ReplaceAll(label, "&", " and ")
	label = strings.NewReplacer("(", " ", ")", " ").Replace(label)

	var b strings.Builder
	b.Grow(len(label))
	lastDash := true
	for _, r := range label {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}
