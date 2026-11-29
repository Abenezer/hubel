package reporterjobs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/identity"
)

var (
	labeledEmailPattern  = regexp.MustCompile(`(?i)(?:e-?mail|contact information)\s*:?\s*([A-Z0-9._%+\-]+@[A-Z0-9.\-]+\.[A-Z]{2,})`)
	labeledPhonePattern  = regexp.MustCompile(`(?i)\b(Telephone|Phone|Mobile|Fax)\s*:\s*([+]?[0-9][0-9() .,;/\-]{5,})`)
	numericPrefixPattern = regexp.MustCompile(`^([0-9]+)-`)
)

var socialHosts = []string{
	"facebook.com",
	"twitter.com",
	"x.com",
	"instagram.com",
	"linkedin.com",
	"youtube.com",
	"tiktok.com",
	"t.me",
	"telegram.me",
}

// parseDetail extracts one company profile. Contact extraction is scoped to the
// profile header and description so the portal's own support email and phone
// never enter a company record, and volatile page counters are never stored.
func (a *Adapter) parseDetail(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return ingest.Result{}, fmt.Errorf("reporterjobs: parse detail %q: %w: %w", item.URL, err, ingest.ErrPermanent)
	}
	doc.Find("script, style, noscript").Remove()

	base, err := url.Parse(item.URL)
	if err != nil {
		base, _ = url.Parse(a.baseURL)
	}

	header := doc.Find("figure.jobsearch-jobdetail-list").First()
	description := doc.Find(".jobsearch-description").First()

	rec := &ingest.Record{
		SourceKey: item.Key,
		Kind:      recordKind,
		SourceURL: item.URL,
	}

	rec.Name = detailName(header, doc)
	addressRaw := detailAddress(header)
	rec.Address = normalizeAddress(addressRaw)
	rec.Website = detailWebsite(header, base)
	rec.Emails = collectEmails(header, description)
	rec.Phones = collectPhones(header, description)
	rec.Descriptions.Long, rec.Descriptions.LongHTML = readDescription(description)

	services := readServices(doc)
	applyIndustries(rec, services.industries)

	logo := detailLogo(header, base)
	links := collectLinks(header, description, base)
	flags := captureFlags(rec, services, addressRaw, logo)

	rec.Attributes = buildAttributes(rec, addressRaw, services, logo, links, flags)
	rec.Raw = buildRaw(rec, addressRaw, services, links)

	return ingest.Result{Record: rec}, nil
}

func detailName(header *goquery.Selection, doc *goquery.Document) string {
	if header != nil && header.Length() > 0 {
		if name := collapseWhitespace(header.Find("h1").First().Text()); name != "" {
			return name
		}
	}
	return collapseWhitespace(doc.Find("h1").First().Text())
}

func detailAddress(header *goquery.Selection) string {
	row := optionRow(header, "jobsearch-maps-and-flags")
	if row == nil {
		return ""
	}
	return collapseWhitespace(row.Text())
}

func optionRow(header *goquery.Selection, icon string) *goquery.Selection {
	if header == nil || header.Length() == 0 {
		return nil
	}
	var found *goquery.Selection
	header.Find("ul.jobsearch-jobdetail-options li").EachWithBreak(func(_ int, li *goquery.Selection) bool {
		class, _ := li.Find("i").First().Attr("class")
		if strings.Contains(class, icon) {
			found = li
			return false
		}
		return true
	})
	return found
}

func detailWebsite(header *goquery.Selection, base *url.URL) string {
	row := optionRow(header, "jobsearch-internet")
	if row == nil {
		return ""
	}
	href, _ := row.Find("a[href]").First().Attr("href")
	if strings.TrimSpace(href) == "" {
		href = row.Text()
	}
	u := absoluteURL(href, base)
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.String()
}

func detailLogo(header *goquery.Selection, base *url.URL) string {
	if header == nil || header.Length() == 0 {
		return ""
	}
	src, ok := header.Find("img[src]").First().Attr("src")
	if !ok {
		return ""
	}
	u := absoluteURL(src, base)
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.String()
}

func readDescription(description *goquery.Selection) (string, string) {
	if description == nil || description.Length() == 0 {
		return "", ""
	}
	html, err := description.Html()
	if err != nil {
		html = ""
	}
	return collapseWhitespace(description.Text()), strings.TrimSpace(html)
}

func collectEmails(scopes ...*goquery.Selection) []string {
	out := make([]string, 0, 2)
	seen := make(map[string]bool)
	add := func(raw string) {
		email, ok := ingest.NormalizeEmail(raw)
		if !ok {
			return
		}
		key := strings.ToLower(email)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, email)
	}

	for _, scope := range scopes {
		if scope == nil || scope.Length() == 0 {
			continue
		}
		scope.Find("a[href]").Each(func(_ int, s *goquery.Selection) {
			href, _ := s.Attr("href")
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(href)), "mailto:") {
				add(href)
			}
		})
		for _, match := range labeledEmailPattern.FindAllStringSubmatch(scope.Text(), -1) {
			add(match[1])
		}
	}
	return out
}

func collectPhones(scopes ...*goquery.Selection) []ingest.Phone {
	out := make([]ingest.Phone, 0, 2)
	seen := make(map[string]bool)
	add := func(kind, raw string) {
		number := cleanPhoneNumber(raw)
		if number == "" {
			return
		}
		e164, last9 := identity.NormalizePhone(number)
		key := e164
		if key == "" {
			key = last9
		}
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, ingest.Phone{Kind: kind, Number: number})
	}

	for _, scope := range scopes {
		if scope == nil || scope.Length() == 0 {
			continue
		}
		scope.Find(`a[href]`).Each(func(_ int, s *goquery.Selection) {
			href, _ := s.Attr("href")
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(href)), "tel:") {
				add("other", href[len("tel:"):])
			}
		})
		// The technology row must contribute even when it publishes a bare
		// number with no "Telephone:" label.
		if row := optionRow(scope, "jobsearch-technology"); row != nil {
			text := collapseWhitespace(row.Text())
			if match := labeledPhonePattern.FindStringSubmatch(text); match != nil {
				add(phoneKindFromLabel(match[1]), match[2])
			} else {
				add("office", text)
			}
		}
		for _, match := range labeledPhonePattern.FindAllStringSubmatch(scope.Text(), -1) {
			add(phoneKindFromLabel(match[1]), match[2])
		}
	}
	return out
}

func cleanPhoneNumber(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	raw = strings.TrimRight(raw, " .,;:-")
	if raw == "" || strings.Contains(raw, "...") || strings.Contains(raw, "…") {
		return ""
	}
	if _, last9 := identity.NormalizePhone(raw); last9 == "" {
		return ""
	}
	return raw
}

func phoneKindFromLabel(label string) string {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "mobile":
		return "mobile"
	case "fax":
		return "fax"
	case "telephone", "phone":
		return "office"
	default:
		return "other"
	}
}

type detailServices struct {
	industries    []string
	employeeRange string
	employerType  string
}

func readServices(doc *goquery.Document) detailServices {
	var out detailServices
	seenIndustries := make(map[string]bool)

	doc.Find(".jobsearch-services-text").Each(func(_ int, service *goquery.Selection) {
		labelSelection := service.Clone()
		labelSelection.Find("small").Remove()
		label := collapseWhitespace(labelSelection.Text())

		values := make([]string, 0, 2)
		service.Find("small").Each(func(_ int, small *goquery.Selection) {
			if value := collapseWhitespace(small.Text()); value != "" {
				values = append(values, value)
			}
		})

		switch strings.ToLower(label) {
		case "industry":
			for _, value := range values {
				key := strings.ToLower(value)
				if seenIndustries[key] {
					continue
				}
				seenIndustries[key] = true
				out.industries = append(out.industries, value)
			}
		case "number of employees":
			if len(values) > 0 {
				out.employeeRange = values[0]
			}
		case "type of employer":
			if len(values) > 0 {
				out.employerType = values[0]
			}
		}
	})
	return out
}

func applyIndustries(rec *ingest.Record, industries []string) {
	for i, label := range industries {
		slug := industrySlug(label)
		rec.Categories = append(rec.Categories, ingest.Category{
			SectorLabel:   label,
			CategoryLabel: label,
			SectorSlug:    slug,
			CategorySlug:  slug,
			Path:          []ingest.CategoryLink{{Label: label, Slug: slug}},
		})
		if i == 0 {
			rec.Sector = label
			rec.Category = label
			rec.SectorSlug = slug
			rec.CategorySlug = slug
		}
	}
}

func collectLinks(header, description *goquery.Selection, base *url.URL) []map[string]string {
	out := make([]map[string]string, 0, 8)
	seen := make(map[string]bool)

	add := func(anchor *goquery.Selection) {
		href, ok := anchor.Attr("href")
		if !ok {
			return
		}
		kind, absolute, ok := classifyLink(href, base)
		if !ok {
			return
		}
		key := kind + "\x00" + absolute
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, map[string]string{
			"kind": kind,
			"href": absolute,
			"text": collapseWhitespace(anchor.Text()),
		})
	}

	for _, scope := range []*goquery.Selection{header, description} {
		if scope == nil || scope.Length() == 0 {
			continue
		}
		scope.Find("a[href]").Each(func(_ int, anchor *goquery.Selection) { add(anchor) })
	}
	return out
}

func classifyLink(raw string, base *url.URL) (string, string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "#") {
		return "", "", false
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "mailto:") {
		return "mailto", raw, true
	}
	if strings.HasPrefix(lower, "tel:") {
		return "tel", raw, true
	}

	u := absoluteURL(raw, base)
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", false
	}
	host := strings.ToLower(u.Hostname())
	for _, social := range socialHosts {
		if host == social || strings.HasSuffix(host, "."+social) {
			return "social", u.String(), true
		}
	}
	if base != nil && strings.EqualFold(host, strings.ToLower(base.Hostname())) {
		return "internal", u.String(), true
	}
	return "website", u.String(), true
}

func absoluteURL(raw string, base *url.URL) *url.URL {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "javascript:") {
		return nil
	}

	u, err := url.Parse(raw)
	if err != nil {
		return nil
	}
	if u.Scheme != "" {
		return u
	}
	if strings.HasPrefix(raw, "//") {
		if base != nil {
			u.Scheme = base.Scheme
		}
		return u
	}
	if base == nil {
		return u
	}
	if !strings.HasPrefix(raw, "/") && strings.Contains(raw, ".") {
		if parsed, err := url.Parse("http://" + raw); err == nil {
			return parsed
		}
	}
	return base.ResolveReference(u)
}

func captureFlags(rec *ingest.Record, services detailServices, addressRaw, logo string) []string {
	flags := make([]string, 0, 4)
	if strings.TrimSpace(rec.Descriptions.Long) == "" {
		flags = append(flags, "missing_description")
	}
	if strings.TrimSpace(addressRaw) != "" && !strings.Contains(strings.ToLower(addressRaw), "ethiopia") {
		flags = append(flags, "outside_ethiopia")
	}
	if strings.Contains(strings.ToLower(logo), "bb-1.png") {
		flags = append(flags, "placeholder_logo")
	}
	if len(services.industries) == 0 {
		flags = append(flags, "industry_missing")
	}
	return flags
}

func buildAttributes(rec *ingest.Record, addressRaw string, services detailServices, logo string, links []map[string]string, flags []string) []ingest.Attribute {
	attributes := make([]ingest.Attribute, 0, 16)
	attributes = append(attributes, ingest.Attribute{
		Key: "business_name", Label: "Business name", Value: rec.Name,
	})
	if rec.Website != "" {
		attributes = append(attributes, ingest.Attribute{
			Key: "website", Label: "Website", Value: rec.Website,
		})
	}

	numbers := make([]string, 0, len(rec.Phones))
	for _, phone := range rec.Phones {
		numbers = append(numbers, phone.Number)
	}
	if len(numbers) > 0 {
		attributes = append(attributes, ingest.Attribute{
			Key: "telephone", Label: "Telephone",
			Value: strings.Join(numbers, ", "),
			Raw:   map[string]any{"numbers": numbers},
		})
	}

	if logo != "" {
		attributes = append(attributes, ingest.Attribute{
			Key: "logo_url", Label: "Logo", Value: logo,
		})
	}

	if raw := collapseWhitespace(addressRaw); raw != "" {
		attributes = append(attributes, ingest.Attribute{
			Key: "address_raw", Label: "Address", Value: raw,
		})
	}

	for i, email := range rec.Emails {
		key := "email"
		if i > 0 {
			key = fmt.Sprintf("email_%d", i+1)
		}
		attributes = append(attributes, ingest.Attribute{
			Key: key, Label: "Email", Value: email,
		})
	}

	for i, industry := range services.industries {
		key := "industry"
		if i > 0 {
			key = fmt.Sprintf("industry_%d", i+1)
		}
		attributes = append(attributes, ingest.Attribute{
			Key: key, Label: "Industry", Value: industry,
		})
	}

	if services.employeeRange != "" {
		attributes = append(attributes, ingest.Attribute{
			Key: "employee_range", Label: "Number of Employees", Value: services.employeeRange,
		})
	}
	if services.employerType != "" {
		attributes = append(attributes, ingest.Attribute{
			Key: "employer_type", Label: "Type of Employer", Value: services.employerType,
		})
	}

	if rec.Descriptions.Long != "" || rec.Descriptions.LongHTML != "" {
		attributes = append(attributes, ingest.Attribute{
			Key: "description_long", Label: "Long description",
			Value: rec.Descriptions.Long,
			Raw:   map[string]any{"html": rec.Descriptions.LongHTML},
		})
	}

	if len(links) > 0 {
		attributes = append(attributes, ingest.Attribute{
			Key: "links", Label: "Links",
			Raw: map[string]any{"items": links},
		})
	}

	flagJSON, _ := json.Marshal(flags)
	attributes = append(attributes, ingest.Attribute{
		Key: "capture_flags", Label: "Capture flags",
		Value: string(flagJSON),
		Raw:   map[string]any{"flags": flags},
	})

	if id := numericPrefix(rec.SourceKey); id != "" {
		attributes = append(attributes, ingest.Attribute{
			Key: "source_profile_id", Label: "Source profile id", Value: id,
		})
	}

	return attributes
}

func buildRaw(rec *ingest.Record, addressRaw string, services detailServices, links []map[string]string) map[string]any {
	numbers := make([]string, 0, len(rec.Phones))
	for _, phone := range rec.Phones {
		numbers = append(numbers, phone.Number)
	}

	raw := map[string]any{
		"business_name":  rec.Name,
		"address_raw":    collapseWhitespace(addressRaw),
		"website":        rec.Website,
		"emails":         rec.Emails,
		"phones":         numbers,
		"industry":       services.industries,
		"employee_range": services.employeeRange,
		"employer_type":  services.employerType,
	}
	if len(links) > 0 {
		raw["links"] = links
	}
	return raw
}

func numericPrefix(slug string) string {
	match := numericPrefixPattern.FindStringSubmatch(slug)
	if match == nil {
		return ""
	}
	return match[1]
}
