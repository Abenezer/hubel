package hulunem

import (
	"html"
	"net/url"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"hubel/server/internal/ingest"
)

// isCountryLine reports whether a trailing address line names Ethiopia.
func isCountryLine(raw string) bool {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "ET", "ETH", "ETHIOPIA":
		return true
	default:
		return false
	}
}

// normalizeCountry turns a published country name or code into the canonical
// label used by the shared schema.
func normalizeCountry(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "":
		return ""
	case "ET", "ETH", "ETHIOPIA":
		return "Ethiopia"
	default:
		return publishedText(raw)
	}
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

// isHulunemHost reports whether a URL points back at the directory itself.
func isHulunemHost(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	return host == "hulunem.com" || host == "www.hulunem.com"
}

// collapseWhitespace trims and collapses internal whitespace.
func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// publishedText collapses whitespace and decodes HTML entities once.
func publishedText(s string) string {
	return html.UnescapeString(collapseWhitespace(s))
}

// textWithBreaks renders a selection's contents with <br> tags as newlines.
func textWithBreaks(s *goquery.Selection) string {
	if s == nil || s.Length() == 0 {
		return ""
	}
	var b strings.Builder
	s.Contents().Each(func(_ int, child *goquery.Selection) {
		if goquery.NodeName(child) == "br" {
			b.WriteString("\n")
			return
		}
		b.WriteString(child.Text())
	})
	return b.String()
}

// humanizeSlug builds a readable fallback label from a published category slug.
func humanizeSlug(slug string) string {
	words := strings.Split(strings.TrimSpace(slug), "-")
	for i, word := range words {
		if word == "" {
			continue
		}
		words[i] = strings.ToUpper(word[:1]) + word[1:]
	}
	return strings.Join(words, " ")
}

// schemaType strips a schema.org namespace from an @type value.
func schemaType(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexAny(s, "/:"); i >= 0 {
		s = s[i+1:]
	}
	return s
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

// appendAttribute adds an attribute unless its value is empty, and keeps keys
// unique.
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
