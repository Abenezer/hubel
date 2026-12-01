package shegergebeta

import (
	"net/url"
	"sort"
	"strconv"
	"strings"

	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/identity"
)

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// collapseWhitespace trims and collapses internal whitespace.
func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// publishedText collapses whitespace in a published value.
func publishedText(s string) string {
	return collapseWhitespace(s)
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
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" {
		return ""
	}
	return u.String()
}

// normalizePhones drops unusable numbers, dedupes by the shared last-9 key,
// and orders mobile, office, fax, other.
func normalizePhones(values []ingest.Phone) []ingest.Phone {
	out := make([]ingest.Phone, 0, len(values))
	seen := make(map[string]bool)
	for _, phone := range values {
		number := collapseWhitespace(phone.Number)
		if number == "" || digitCount(number) < 7 {
			continue
		}
		_, last9 := identity.NormalizePhone(number)
		if last9 == "" {
			continue
		}
		key := phone.Kind + "\x00" + last9
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, ingest.Phone{Kind: phone.Kind, Number: number})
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

// splitEmails expands a comma-, semicolon-, or whitespace-separated published
// email field.
func splitEmails(raw string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	}) {
		email := strings.TrimSpace(part)
		if !validEmail(email) {
			continue
		}
		key := strings.ToLower(email)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, email)
	}
	return out
}

func validEmail(email string) bool {
	at := strings.LastIndex(email, "@")
	if at <= 0 || at == len(email)-1 {
		return false
	}
	domain := email[at+1:]
	return strings.Contains(domain, ".") && !strings.ContainsAny(email, " \t\r\n")
}

// joinAddress renders the published address for display.
func joinAddress(address ingest.Address) string {
	parts := make([]string, 0, 4)
	for _, value := range []string{address.Street, address.City, address.Region, address.Country} {
		value = collapseWhitespace(value)
		if value == "" {
			continue
		}
		if len(parts) > 0 && strings.EqualFold(parts[len(parts)-1], value) {
			continue
		}
		parts = append(parts, value)
	}
	return strings.Join(parts, ", ")
}

// appendAttribute adds an attribute unless its value is empty, keeping keys
// unique with a numeric suffix.
func appendAttribute(attrs []ingest.Attribute, attribute ingest.Attribute) []ingest.Attribute {
	if strings.TrimSpace(attribute.Value) == "" && len(attribute.Raw) == 0 {
		return attrs
	}
	key := attribute.Key
	for i := 2; ; i++ {
		exists := false
		for _, existing := range attrs {
			if existing.Key == key {
				exists = true
				break
			}
		}
		if !exists {
			break
		}
		key = attribute.Key + "_" + strconv.Itoa(i)
	}
	attribute.Key = key
	return append(attrs, attribute)
}

// appendUnique adds a non-empty value once, preserving order.
func appendUnique(values []string, value string) []string {
	value = collapseWhitespace(value)
	if value == "" {
		return values
	}
	for _, existing := range values {
		if strings.EqualFold(existing, value) {
			return values
		}
	}
	return append(values, value)
}

func formatFloat(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func boolText(value bool) string {
	if value {
		return "true"
	}
	return ""
}

func titleCase(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	return strings.ToUpper(raw[:1]) + strings.ToLower(raw[1:])
}

func joinSocials(values []socialEntry) string {
	parts := make([]string, 0, len(values))
	for _, social := range values {
		parts = append(parts, social.Name+": "+social.URL)
	}
	return strings.Join(parts, "; ")
}

// populateCategories derives the record's primary sector and category from
// the first published pair.
func populateCategories(rec *ingest.Record) {
	if len(rec.Categories) == 0 {
		return
	}
	first := rec.Categories[0]
	rec.Sector = first.SectorLabel
	rec.Category = first.CategoryLabel
	rec.SectorSlug = first.SectorSlug
	rec.CategorySlug = first.CategorySlug
}
