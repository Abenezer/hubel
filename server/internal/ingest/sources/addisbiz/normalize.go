package addisbiz

import (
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
		number := strings.TrimSpace(phone.Number)
		if number == "" {
			continue
		}
		// A truncated card/list value must never become a record phone.
		if strings.Contains(number, "...") || strings.Contains(number, "…") {
			continue
		}
		if digitCount(number) < 7 {
			continue
		}

		kind := normalizePhoneKind(phone.Kind)
		_, last9 := identity.NormalizePhone(number)
		if last9 == "" {
			continue
		}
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
