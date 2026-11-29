package reporterjobs

import (
	"strings"

	"hubel/server/internal/ingest"
)

// knownCities is the set of Ethiopian localities the profile address parser
// recognizes as a city. Matching is case-insensitive.
var knownCities = map[string]bool{
	"addis ababa":  true,
	"adama":        true,
	"hawassa":      true,
	"bahir dar":    true,
	"mekelle":      true,
	"dire dawa":    true,
	"gondar":       true,
	"jimma":        true,
	"jigjiga":      true,
	"dessie":       true,
	"bishoftu":     true,
	"shashemene":   true,
	"arba minch":   true,
	"harar":        true,
	"aksum":        true,
	"sodo":         true,
	"debre birhan": true,
	"nekemte":      true,
	"assosa":       true,
	"gambella":     true,
	"semera":       true,
	"adigrat":      true,
	"ambo":         true,
	"wolkite":      true,
	"hosaena":      true,
	"dilla":        true,
	"asella":       true,
	"debre markos": true,
}

// normalizeAddress parses the single free-text address line the profile
// publishes. It never invents parts: unknown localities stay in Street.
func normalizeAddress(raw string) ingest.Address {
	raw = collapseWhitespace(raw)
	if raw == "" {
		return ingest.Address{}
	}

	segments := make([]string, 0, 4)
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			segments = append(segments, part)
		}
	}
	if len(segments) > 0 {
		last := segments[len(segments)-1]
		switch {
		case strings.EqualFold(last, "ET"):
			segments = segments[:len(segments)-1]
		case strings.HasSuffix(strings.ToUpper(last), " ET"):
			last = strings.TrimSpace(last[:len(last)-3])
			if last == "" {
				segments = segments[:len(segments)-1]
			} else {
				segments[len(segments)-1] = last
			}
		}
	}

	country := ""
	remaining := make([]string, 0, len(segments))
	for _, segment := range segments {
		if country == "" && strings.EqualFold(segment, "Ethiopia") {
			country = "Ethiopia"
			continue
		}
		remaining = append(remaining, segment)
	}

	city := ""
	if len(remaining) > 0 && knownCities[strings.ToLower(remaining[0])] {
		city = remaining[0]
		remaining = remaining[1:]
	}

	return ingest.Address{
		Street:  strings.Join(remaining, ", "),
		City:    city,
		Country: country,
	}
}

// industrySlug canonicalizes a published industry label for the sector-alias
// table. "&" becomes "and" so the slug matches the mapping in migration 012.
func industrySlug(label string) string {
	label = strings.ToLower(strings.TrimSpace(label))
	label = strings.ReplaceAll(label, "&", " and ")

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

// collapseWhitespace trims and joins every whitespace run with one space.
func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
