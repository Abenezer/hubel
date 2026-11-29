package ethiojobs

import (
	"net/url"
	"strings"

	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/identity"
)

// portalPhoneLast9 is the job portal's own switchboard, keyed by its national
// number so every published formatting is excluded.
const portalPhoneLast9 = "116198020"

// normalizeEmail returns a bare address and rejects display-name forms,
// malformed values, placeholders, and the portal's own domain.
func normalizeEmail(raw string) (string, bool) {
	email, ok := ingest.NormalizeEmail(raw)
	if !ok || ingest.IsPlaceholderEmail(email) {
		return "", false
	}
	at := strings.LastIndex(email, "@")
	domain := strings.ToLower(email[at+1:])
	if domain == "ethiojobs.net" || strings.HasSuffix(domain, ".ethiojobs.net") {
		return "", false
	}
	return email, true
}

// normalizePhones converts published numbers to their canonical form, drops the
// portal's own numbers, and removes duplicates by national number.
func normalizePhones(values []string) []ingest.Phone {
	out := make([]ingest.Phone, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, raw := range values {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		e164, last9 := identity.NormalizePhone(raw)
		if len(last9) != 9 || last9 == portalPhoneLast9 || seen[last9] {
			continue
		}
		seen[last9] = true
		number := e164
		if number == "" {
			number = raw
		}
		out = append(out, ingest.Phone{Kind: "office", Number: number})
	}
	return out
}

// normalizeWebsite accepts only absolute web addresses we can trust.
func normalizeWebsite(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)
	hasScheme := strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
	if !hasScheme {
		if !strings.Contains(raw, ".") || strings.ContainsAny(raw, " \t") {
			return ""
		}
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "ethiojobs.net" || strings.HasSuffix(host, ".ethiojobs.net") {
		return ""
	}
	return raw
}
