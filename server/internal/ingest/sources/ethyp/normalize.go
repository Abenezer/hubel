package ethyp

import (
	"html"
	"net/url"
	"sort"
	"strings"

	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/identity"
)

// splitAddress turns a published "street, city, Ethiopia" string into parts.
func splitAddress(raw string) ingest.Address {
	raw = publishedText(raw)
	if raw == "" {
		return ingest.Address{}
	}
	parts := strings.Split(raw, ",")
	for i := range parts {
		parts[i] = collapseWhitespace(parts[i])
	}

	address := ingest.Address{}
	if len(parts) > 0 {
		switch strings.ToUpper(parts[len(parts)-1]) {
		case "ET", "ETH", "ETHIOPIA":
			address.Country = "Ethiopia"
			parts = parts[:len(parts)-1]
		}
	}
	if len(parts) > 0 {
		address.City = parts[len(parts)-1]
		parts = parts[:len(parts)-1]
	}
	if len(parts) > 0 {
		address.Street = strings.Join(parts, ", ")
	}
	return address
}

// countryName normalizes the published country code/name.
func countryName(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "", "ET", "ETH", "ETHIOPIA":
		if strings.TrimSpace(raw) == "" {
			return ""
		}
		return "Ethiopia"
	default:
		return collapseWhitespace(raw)
	}
}

// phoneKindFromLabel maps the profile's field label onto a record phone kind.
func phoneKindFromLabel(label string) string {
	label = strings.ToLower(label)
	switch {
	case label == "fax", strings.Contains(label, "fax"):
		return "fax"
	case label == "mobile", strings.Contains(label, "mobile"):
		return "mobile"
	case label == "office", label == "telephone",
		strings.Contains(label, "contact"), strings.Contains(label, "telephone"), strings.Contains(label, "phone"):
		return "office"
	default:
		return "other"
	}
}

// splitPhoneValues expands a field that publishes several numbers with
// separators such as " / ", comma, semicolon, or the word "or".
func splitPhoneValues(value string) []string {
	value = strings.NewReplacer(" / ", "\n", "/", "\n", " or ", "\n", " OR ", "\n").Replace(value)
	var out []string
	for _, part := range strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r'
	}) {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// normalizePhones cleans, dedupes, and orders the published numbers.
func normalizePhones(values []ingest.Phone) []ingest.Phone {
	out := make([]ingest.Phone, 0, len(values))
	seen := make(map[string]bool)
	for _, phone := range values {
		number := collapseWhitespace(phone.Number)
		if number == "" || digitCount(number) < 7 {
			continue
		}
		kind := phoneKindFromLabel(phone.Kind)
		_, last9 := identity.NormalizePhone(number)
		key := kind + "\x00" + last9
		if last9 == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, ingest.Phone{Kind: kind, Number: number})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return phoneKindRank(out[i].Kind) < phoneKindRank(out[j].Kind)
	})
	return out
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

// normalizeWebsite accepts absolute http(s) URLs and gives scheme-less
// published hosts an https scheme.
func normalizeWebsite(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if !isHTTP(u.Scheme) || u.Host == "" || u.Hostname() == "" {
		return ""
	}
	return u.String()
}

// collapseWhitespace trims and collapses internal whitespace.
func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// publishedText collapses whitespace and decodes HTML entities once.
func publishedText(s string) string {
	return html.UnescapeString(collapseWhitespace(s))
}
