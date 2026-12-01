package shegergebeta

import "hubel/server/internal/ingest"

// placeType maps one published Sheger Gebeta place type onto the canonical
// sector and category the publisher understands.
type placeType struct {
	Type          string // GraphQL PlaceTypesEnum value
	Path          string // public site path segment, e.g. /restaurants/{id}
	SectorLabel   string
	CategoryLabel string
	SectorSlug    string
	CategorySlug  string
}

// placeTypes is the complete set of types the public directory publishes.
// TestPlaceTypesCoverEveryPublishedType keeps the seeder and this list in sync.
var placeTypes = []placeType{
	{
		Type:          "RESTAURANTS",
		Path:          "restaurants",
		SectorLabel:   "Food & Beverages",
		CategoryLabel: "Restaurants",
		SectorSlug:    "food-beverages",
		CategorySlug:  "restaurants",
	},
	{
		Type:          "CAFES",
		Path:          "cafes",
		SectorLabel:   "Food & Beverages",
		CategoryLabel: "Cafes",
		SectorSlug:    "food-beverages",
		CategorySlug:  "cafes",
	},
	{
		Type:          "HOTELS",
		Path:          "hotels",
		SectorLabel:   "Hospitality",
		CategoryLabel: "Hotels",
		SectorSlug:    "hospitality",
		CategorySlug:  "hotels",
	},
	{
		Type:          "CATERINGS",
		Path:          "caterings",
		SectorLabel:   "Food & Beverages",
		CategoryLabel: "Catering Services",
		SectorSlug:    "food-beverages",
		CategorySlug:  "catering-services",
	},
}

var placeTypeByType = func() map[string]placeType {
	out := make(map[string]placeType, len(placeTypes))
	for _, spec := range placeTypes {
		out[spec.Type] = spec
	}
	return out
}()

// placeTypeFor resolves a published type. Unknown types are reported so the
// record can carry a sector_unmapped flag instead of silently guessing.
func placeTypeFor(raw string) (placeType, bool) {
	spec, ok := placeTypeByType[raw]
	return spec, ok
}

// categoryFor builds the record category from the type mapping. The published
// link paths are seed pages, not per-place pages, so the path is just the
// directory section.
func (a *Adapter) categoryFor(spec placeType) ingest.Category {
	return ingest.Category{
		SectorLabel:   spec.SectorLabel,
		CategoryLabel: spec.CategoryLabel,
		SectorSlug:    spec.SectorSlug,
		CategorySlug:  spec.CategorySlug,
		Path: []ingest.CategoryLink{{
			Label: spec.CategoryLabel,
			Slug:  spec.CategorySlug,
			URL:   a.baseURL + "/" + spec.Path,
		}},
	}
}
