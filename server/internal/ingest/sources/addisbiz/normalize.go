package addisbiz

import (
	"html"
	"net/url"
	"sort"
	"strings"

	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/identity"
)

// normalizePhones canonicalizes phone roles, drops values that are truncated or
// too short to be real, and removes duplicates within a role. The published
// number is kept verbatim (apart from surrounding whitespace) for display;
// identity.NormalizePhone supplies the blocking key.
func normalizePhones(values []ingest.Phone) []ingest.Phone {
	out := make([]ingest.Phone, 0, len(values))
	seen := make(map[string]struct{}, len(values))

	for _, phone := range values {
		number, last9, ok := cleanPhoneNumber(phone.Number)
		if !ok {
			continue
		}

		kind := normalizePhoneKind(phone.Kind)
		key := kind + "\x00" + last9
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, ingest.Phone{Kind: kind, Number: number})
	}

	// Mobile first, then office, then fax, so the primary phone is stable.
	sort.SliceStable(out, func(i, j int) bool {
		return phoneKindRank(out[i].Kind) < phoneKindRank(out[j].Kind)
	})
	return out
}

// cleanPhoneNumber trims a single published number and rejects values that are
// truncated, too short, or cannot supply a blocking key. Splitting multi-number
// values happens before this check.
func cleanPhoneNumber(raw string) (number, last9 string, ok bool) {
	number = strings.TrimSpace(raw)
	if number == "" {
		return "", "", false
	}
	// A truncated card/list value must never become a record phone.
	if strings.Contains(number, "...") || strings.Contains(number, "…") {
		return "", "", false
	}
	number = strings.TrimRight(number, " .-")
	if number == "" || digitCount(number) < 7 {
		return "", "", false
	}
	_, last9 = identity.NormalizePhone(number)
	if last9 == "" {
		return "", "", false
	}
	return number, last9, true
}

// splitPhoneValues expands values that publish several numbers in one field.
// AddisBiz sometimes joins them with semicolons, commas, newlines, slashes, or
// " / ". Each complete number becomes its own Phone; callers still validate
// each one, so a stray fragment is dropped rather than published.
var phoneValueSeparators = strings.NewReplacer(" / ", "\n", "/", "\n")

func splitPhoneValues(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		expanded := phoneValueSeparators.Replace(value)
		for _, part := range strings.FieldsFunc(expanded, func(r rune) bool {
			return r == ';' || r == ',' || r == '\n' || r == '\r'
		}) {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

// normalizePhoneKind maps the published labels and canonical role names onto
// the Record phone kinds.
func normalizePhoneKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "mobile":
		return "mobile"
	case "telephone", "office":
		return "office"
	case "fax":
		return "fax"
	default:
		return "other"
	}
}

func phoneKindRank(kind string) int {
	switch kind {
	case "mobile":
		return 0
	case "office":
		return 1
	case "fax":
		return 2
	default:
		return 3
	}
}

func digitCount(s string) int {
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}

// normalizeAddress renders the published locality, region, and country as the
// display address. Empty parts are skipped and identical consecutive parts,
// such as an "Addis Ababa / Addis Ababa" pair, collapse to one.
func normalizeAddress(a ingest.Address) string {
	parts := make([]string, 0, 3)
	for _, raw := range []string{a.City, a.Region, a.Country} {
		part := collapseWhitespace(raw)
		if part == "" {
			continue
		}
		if len(parts) > 0 && strings.EqualFold(parts[len(parts)-1], part) {
			continue
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ", ")
}

// normalizeWebsite accepts only absolute http(s) URLs with a host. It rejects
// javascript:, mailto:, scheme-less strings, and empty hosts.
func normalizeWebsite(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if !isHTTP(u.Scheme) {
		return ""
	}
	if u.Host == "" || u.Hostname() == "" {
		return ""
	}
	return raw
}

// collapseWhitespace trims and collapses internal whitespace without changing
// case, so published names (including Amharic) stay as written.
func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// publishedText collapses whitespace and decodes HTML entities once. JSON-LD
// script contents are not entity-decoded by the HTML parser, so names and
// address parts can arrive as "Meric Media &amp; Digitals".
func publishedText(s string) string {
	return html.UnescapeString(collapseWhitespace(s))
}
