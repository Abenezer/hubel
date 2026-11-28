package addisbiz

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/identity"
)

const recordKindListing = "listing"

const contactSelectors = ".contact-details, .contact-info, .company-contact, .listing-contact, .company-details, [class*='contact']"

// visiblePhonePattern captures a labeled phone in visible text. The value
// character class is deliberately conservative so it stops at the next label
// or word; truncated values (dots) are discarded before normalization.
var visiblePhonePattern = regexp.MustCompile(`(?i)\b(Mobile|Telephone|Office|Fax)\s*:\s*([+]?[0-9][0-9() .,;/\-…]{5,})`)

var socialHosts = []string{
	"facebook.com",
	"twitter.com",
	"x.com",
	"instagram.com",
	"linkedin.com",
	"youtube.com",
	"t.me",
}

// parseDetail extracts one listing record from a detail page. A page without a
// usable name still yields a record flagged invalid; the publisher decides what
// to do with it. Detail pages never produce follow-up work.
func (a *Adapter) parseDetail(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return ingest.Result{}, fmt.Errorf("addisbiz: parse detail %q: %w", item.URL, ingest.ErrPermanent)
	}

	base, _ := url.Parse(item.URL)
	jsonld := findLocalBusinessJSONLD(doc)
	// Visible text extraction must not read JSON-LD or stylesheet payloads.
	doc.Find("script, style, noscript").Remove()

	rec := &ingest.Record{
		SourceKey: item.Key,
		Kind:      recordKindListing,
		SourceURL: item.URL,
	}

	if jsonld != nil {
		rec.Name = publishedText(firstText(jsonld["name"]))
	}
	if rec.Name == "" {
		rec.Name = collapseWhitespace(doc.Find("h1").First().Text())
	}

	phones := make([]ingest.Phone, 0, 6)
	if jsonld != nil {
		for _, number := range splitPhoneValues(textValues(jsonld["telephone"])) {
			phones = append(phones, ingest.Phone{Kind: jsonLDTelKind(number), Number: number})
		}
		for _, number := range splitPhoneValues(textValues(jsonld["faxNumber"])) {
			phones = append(phones, ingest.Phone{Kind: "fax", Number: number})
		}
		if address := postalAddress(jsonld["address"]); address != nil {
			rec.Address = ingest.Address{
				Street:  publishedText(firstText(address["description"])),
				City:    publishedText(firstText(address["addressLocality"])),
				Region:  publishedText(firstText(address["addressRegion"])),
				Country: publishedText(firstText(address["addressCountry"])),
			}
			if rec.Address.Street == "" {
				rec.Address.Street = publishedText(firstText(address["streetAddress"]))
			}
		}
	}

	visible, phoneLines := visiblePhones(contactText(doc))
	phones = append(phones, visible...)
	rec.Phones = normalizePhones(phones)

	crumbs := readBreadcrumbs(doc, base, detailPath(base), rec.Name)
	cats := readCategories(doc, base)
	if len(cats) == 0 {
		cats = categoriesFromBreadcrumbs(crumbs)
	}
	incompleteCategory := applyCategories(rec, cats)

	rec.Website = extractWebsite(doc)
	rec.Descriptions = readDescriptions(doc)
	rec.Attributes = append(rec.Attributes,
		ingest.Attribute{
			Key:   "description_short",
			Label: "Short description",
			Value: rec.Descriptions.Short,
			Raw:   map[string]any{"html": rec.Descriptions.ShortHTML},
		},
		ingest.Attribute{
			Key:   "description_long",
			Label: "Long description",
			Value: rec.Descriptions.Long,
			Raw:   map[string]any{"html": rec.Descriptions.LongHTML},
		},
	)
	if logo := readLogo(doc, base); logo != "" {
		rec.Attributes = appendAttribute(rec.Attributes, ingest.Attribute{
			Key: "logo_url", Label: "Logo", Value: logo,
		})
	}
	for _, attribute := range readDetailsTable(doc) {
		rec.Attributes = appendAttribute(rec.Attributes, attribute)
	}
	if rec.Address.Street == "" {
		for _, attribute := range rec.Attributes {
			if attribute.Key == "street_address" {
				rec.Address.Street = attribute.Value
				break
			}
		}
	}
	if links := readLinks(doc, base); len(links) > 0 {
		rec.Attributes = appendAttribute(rec.Attributes, ingest.Attribute{
			Key:   "links",
			Label: "Links",
			Raw:   map[string]any{"items": links},
		})
	}

	rec.Raw = map[string]any{
		"phones":       phoneLines,
		"breadcrumbs":  breadcrumbLabels(crumbs),
		"details":      rec.Attributes,
		"descriptions": rec.Descriptions,
	}
	if jsonld != nil {
		rec.Raw["jsonld"] = jsonld
	}
	if rec.Website != "" {
		rec.Raw["website"] = rec.Website
	}
	rec.Flags = recordFlags(rec, jsonld != nil, incompleteCategory)

	return ingest.Result{Record: rec}, nil
}

// findLocalBusinessJSONLD decodes every JSON-LD block and returns the first
// LocalBusiness object. Blocks that are invalid JSON or another schema type are
// skipped.
func findLocalBusinessJSONLD(doc *goquery.Document) map[string]any {
	var found map[string]any
	doc.Find(`script[type="application/ld+json"]`).EachWithBreak(func(_ int, s *goquery.Selection) bool {
		var decoded any
		if err := json.Unmarshal([]byte(strings.TrimSpace(s.Text())), &decoded); err != nil {
			return true
		}
		if object := localBusinessObject(decoded); object != nil {
			found = object
			return false
		}
		return true
	})
	return found
}

func localBusinessObject(value any) map[string]any {
	switch v := value.(type) {
	case map[string]any:
		if jsonLDTypeMatches(v["@type"], "LocalBusiness") {
			return v
		}
		// WordPress/Yoast commonly emit an @graph array.
		if graph, ok := v["@graph"]; ok {
			if object := localBusinessObject(graph); object != nil {
				return object
			}
		}
	case []any:
		for _, item := range v {
			if object := localBusinessObject(item); object != nil {
				return object
			}
		}
	}
	return nil
}

// jsonLDTypeMatches accepts a string or a list of strings and compares the
// schema type case-insensitively, tolerating "schema:Type" or a full URL.
func jsonLDTypeMatches(value any, want string) bool {
	switch v := value.(type) {
	case string:
		return strings.EqualFold(schemaType(v), want)
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && strings.EqualFold(schemaType(s), want) {
				return true
			}
		}
	}
	return false
}

func schemaType(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexAny(s, "/:"); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// postalAddress returns the first schema PostalAddress object in a value.
func postalAddress(value any) map[string]any {
	switch v := value.(type) {
	case map[string]any:
		for _, key := range []string{"streetAddress", "addressLocality", "addressRegion", "addressCountry"} {
			if _, ok := v[key]; ok {
				return v
			}
		}
		if jsonLDTypeMatches(v["@type"], "PostalAddress") {
			return v
		}
	case []any:
		for _, item := range v {
			if object := postalAddress(item); object != nil {
				return object
			}
		}
	}
	return nil
}

// textValues flattens a schema.org literal, which may be a string, an array, or
// an object carrying @value/name. Values keep internal whitespace so multi-line
// phone fields can still be split; display callers collapse it themselves.
func textValues(value any) []string {
	switch v := value.(type) {
	case string:
		if s := strings.TrimSpace(v); s != "" {
			return []string{s}
		}
	case []any:
		var out []string
		for _, item := range v {
			out = append(out, textValues(item)...)
		}
		return out
	case map[string]any:
		var out []string
		for _, key := range []string{"@value", "name", "value"} {
			if item, ok := v[key]; ok {
				out = append(out, textValues(item)...)
			}
		}
		return out
	case json.Number:
		return []string{v.String()}
	case float64:
		return []string{strconv.FormatFloat(v, 'f', -1, 64)}
	}
	return nil
}

func firstText(value any) string {
	values := textValues(value)
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

// jsonLDTelKind infers a role for the generic JSON-LD telephone field: Ethiopian
// mobile prefixes (9/7) are mobile, everything else is an office line. Visible
// labels remain authoritative because they carry an explicit role.
func jsonLDTelKind(number string) string {
	if e164, _ := identity.NormalizePhone(number); strings.HasPrefix(e164, "+251") {
		national := e164[len("+251"):]
		if national != "" && (national[0] == '9' || national[0] == '7') {
			return "mobile"
		}
	}
	return "office"
}

// contactText scopes visible-label extraction to the contact block when one is
// present, so footer or listing-card contact details are not mistaken for this
// listing's phones.
func contactText(doc *goquery.Document) string {
	if block := doc.Find(contactSelectors).First(); block.Length() > 0 {
		if text := block.Text(); strings.TrimSpace(text) != "" {
			return text
		}
	}
	return doc.Find("body").Text()
}

// visiblePhones reads the labeled phone fields in document order. A field may
// publish several numbers; each complete number is kept and invalid parts are
// dropped independently.
func visiblePhones(text string) ([]ingest.Phone, []string) {
	phones := make([]ingest.Phone, 0, 3)
	lines := make([]string, 0, 3)
	seenLines := make(map[string]struct{}, 3)

	for _, match := range visiblePhonePattern.FindAllStringSubmatch(text, -1) {
		label := match[1]
		for _, part := range splitPhoneValues([]string{match[2]}) {
			number, _, ok := cleanPhoneNumber(part)
			if !ok {
				continue
			}
			phones = append(phones, ingest.Phone{Kind: normalizePhoneKind(label), Number: number})

			line := label + ": " + number
			if _, ok := seenLines[line]; !ok {
				seenLines[line] = struct{}{}
				lines = append(lines, line)
			}
		}
	}
	return phones, lines
}

type breadcrumbItem struct {
	label    string
	href     string
	segments []string
}

// readBreadcrumbs keeps the non-root breadcrumb trail and records the path
// segments below /business-directory so slugs come from stable hrefs rather
// than changeable labels.
func readBreadcrumbs(doc *goquery.Document, base *url.URL, currentPath, name string) []breadcrumbItem {
	container := doc.Find(".breadcrumb, .breadcrumbs, [class*='breadcrumb'], nav[aria-label='breadcrumb']").First()
	if container.Length() == 0 {
		return nil
	}

	entries := container.ChildrenFiltered("li")
	if entries.Length() == 0 {
		entries = container.Find("li")
	}
	if entries.Length() == 0 {
		entries = container.ChildrenFiltered("a")
	}

	items := make([]breadcrumbItem, 0, entries.Length())
	entries.Each(func(_ int, s *goquery.Selection) {
		label := collapseWhitespace(s.Text())
		if label == "" {
			return
		}

		href := ""
		if s.Is("a[href]") {
			href, _ = s.Attr("href")
		} else if anchor := s.Find("a[href]").First(); anchor.Length() > 0 {
			href, _ = anchor.Attr("href")
		}

		path := ""
		var segments []string
		if resolved, ok := resolveBreadcrumbHref(base, href); ok {
			if resolved.Host != "" && !isSameHost(resolved.Hostname()) {
				return
			}
			path = canonicalPath(resolved.EscapedPath())
			segments, _ = directorySegments(resolved.EscapedPath())
		}

		if isRootBreadcrumb(label, path) {
			return
		}
		if isCurrentDetailBreadcrumb(path, currentPath) {
			return
		}

		items = append(items, breadcrumbItem{label: label, href: href, segments: segments})
	})

	// Detail pages often end the trail with the current business as an
	// unlinked crumb. Drop it only when it identifies this record (or when
	// enough crumbs remain that it cannot be the only category); an unlinked
	// final category must survive.
	if len(items) > 0 && items[len(items)-1].href == "" {
		last := items[len(items)-1]
		if name != "" && identity.NormalizeName(last.label) == identity.NormalizeName(name) || name == "" && len(items) >= 3 {
			items = items[:len(items)-1]
		}
	}
	return items
}

func resolveBreadcrumbHref(base *url.URL, href string) (*url.URL, bool) {
	href = strings.TrimSpace(href)
	if href == "" {
		return nil, false
	}
	ref, err := url.Parse(href)
	if err != nil {
		return nil, false
	}
	if ref.Scheme != "" && !isHTTP(ref.Scheme) {
		return nil, false
	}
	if base != nil && !ref.IsAbs() {
		ref = base.ResolveReference(ref)
	}
	if ref.Host == "" {
		return nil, false
	}
	return ref, true
}

func isRootBreadcrumb(label, path string) bool {
	if path != "" {
		switch canonicalPath(path) {
		case "/", DirectoryPath:
			return true
		}
	}
	switch strings.ToLower(label) {
	case "home", "business directory", "addisbiz":
		return path == ""
	}
	return false
}

func isCurrentDetailBreadcrumb(path, currentPath string) bool {
	if path == "" {
		return false
	}
	if currentPath != "" && canonicalPath(path) == canonicalPath(currentPath) {
		return true
	}
	segments, ok := directorySegments(path)
	if !ok || len(segments) != 1 {
		return false
	}
	return detailSlug.MatchString(segments[0])
}

func detailPath(base *url.URL) string {
	if base == nil {
		return ""
	}
	return canonicalPath(base.EscapedPath())
}

// readCategories reads every published sector -> subcategory pair from the
// "listed in the following categories" blocks. Duplicate pairs collapse and
// document order is preserved.
func readCategories(doc *goquery.Document, base *url.URL) []ingest.Category {
	var out []ingest.Category
	seen := make(map[string]struct{})

	doc.Find("[class*='listedin']").Each(func(_ int, block *goquery.Selection) {
		block.Find("ol > li").Each(func(_ int, li *goquery.Selection) {
			links := categoryLinks(li, base)
			if len(links) == 0 {
				return
			}
			category := categoryFromLinks(links)
			if category.SectorSlug == "" {
				return
			}
			key := category.SectorSlug + "\x00" + category.CategorySlug
			if _, ok := seen[key]; ok {
				return
			}
			seen[key] = struct{}{}
			out = append(out, category)
		})
	})
	return out
}

// categoryLinks resolves the anchors inside one published category entry.
func categoryLinks(li *goquery.Selection, base *url.URL) []ingest.CategoryLink {
	links := make([]ingest.CategoryLink, 0, 3)
	li.Find("a[href]").Each(func(_ int, anchor *goquery.Selection) {
		href, _ := anchor.Attr("href")
		resolved, ok := resolveBreadcrumbHref(base, href)
		if !ok {
			return
		}
		if resolved.Host != "" && !isSameHost(resolved.Hostname()) {
			return
		}
		segments, ok := directorySegments(resolved.EscapedPath())
		if !ok || len(segments) == 0 {
			return
		}
		label := publishedText(anchor.Text())
		if label == "" {
			return
		}
		links = append(links, ingest.CategoryLink{
			Label: label,
			Slug:  segments[len(segments)-1],
			URL:   resolved.String(),
		})
	})
	return links
}

// categoryFromLinks turns one published path into a pair. A single-link path is
// sector-only; the first link is always the sector and the last is the deepest
// label the source published.
func categoryFromLinks(links []ingest.CategoryLink) ingest.Category {
	first := links[0]
	last := links[len(links)-1]
	category := ingest.Category{
		SectorLabel:   first.Label,
		SectorSlug:    first.Slug,
		CategoryLabel: last.Label,
		CategorySlug:  last.Slug,
		Path:          links,
	}
	return category
}

// categoriesFromBreadcrumbs is the fallback for pages without a published
// category block. The first crumb is the sector and the last is the category.
func categoriesFromBreadcrumbs(crumbs []breadcrumbItem) []ingest.Category {
	if len(crumbs) == 0 {
		return nil
	}
	path := make([]ingest.CategoryLink, 0, len(crumbs))
	for _, item := range crumbs {
		slug := ""
		if len(item.segments) > 0 {
			slug = item.segments[len(item.segments)-1]
		} else {
			slug = slugifyLabel(item.label)
		}
		path = append(path, ingest.CategoryLink{Label: item.label, Slug: slug, URL: item.href})
	}
	return []ingest.Category{categoryFromLinks(path)}
}

// applyCategories records every pair and keeps the first as the legacy single
// category. It reports an incomplete trail when only a sector was published.
func applyCategories(rec *ingest.Record, cats []ingest.Category) (incomplete bool) {
	if len(cats) == 0 {
		return true
	}
	rec.Categories = cats
	first := cats[0]
	rec.Sector = first.SectorLabel
	rec.Category = first.CategoryLabel
	rec.SectorSlug = first.SectorSlug
	rec.CategorySlug = first.CategorySlug
	return len(first.Path) < 2 || first.CategorySlug == ""
}

func slugifyLabel(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		default:
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.TrimRight(b.String(), "-")
}

func breadcrumbLabels(crumbs []breadcrumbItem) []string {
	labels := make([]string, 0, len(crumbs))
	for _, item := range crumbs {
		labels = append(labels, item.label)
	}
	return labels
}

// extractWebsite prefers an anchor explicitly labeled "Website", then falls
// back to the first non-social external link in the contact block. Only
// absolute http(s) URLs survive.
func extractWebsite(doc *goquery.Document) string {
	var website string
	doc.Find("a[href]").EachWithBreak(func(_ int, anchor *goquery.Selection) bool {
		if !strings.EqualFold(collapseWhitespace(anchor.Text()), "website") {
			return true
		}
		href, _ := anchor.Attr("href")
		if normalized := normalizeWebsite(href); normalized != "" {
			website = normalized
			return false
		}
		return true
	})
	if website != "" {
		return website
	}

	block := doc.Find(contactSelectors).First()
	if block.Length() == 0 {
		return ""
	}
	block.Find("a[href]").EachWithBreak(func(_ int, anchor *goquery.Selection) bool {
		href, _ := anchor.Attr("href")
		normalized := normalizeWebsite(href)
		if normalized == "" {
			return true
		}
		parsed, err := url.Parse(normalized)
		if err != nil || parsed.Hostname() == "" || isSameHost(parsed.Hostname()) {
			return true
		}
		if isSocialHost(parsed.Hostname()) {
			return true
		}
		website = normalized
		return false
	})
	return website
}

func isSocialHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, domain := range socialHosts {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func readDescriptions(doc *goquery.Document) ingest.Descriptions {
	descriptions := ingest.Descriptions{}
	if short := doc.Find(".shortdescription").First(); short.Length() > 0 {
		descriptions.ShortHTML, _ = short.Html()
		descriptions.Short = collapseWhitespace(short.Text())
	}
	if long := doc.Find(".longdescription").First(); long.Length() > 0 {
		descriptions.LongHTML, _ = long.Html()
		descriptions.Long = collapseWhitespace(long.Text())
	}
	return descriptions
}

// readDetailsTable captures every row of the company-details table. Unknown
// labels are kept under a namespaced key instead of being dropped.
func readDetailsTable(doc *goquery.Document) []ingest.Attribute {
	attributes := make([]ingest.Attribute, 0, 12)
	doc.Find("table.businessdetails tr").Each(func(_ int, row *goquery.Selection) {
		cells := row.Find("td")
		if cells.Length() < 2 {
			return
		}
		label := strings.TrimSpace(strings.TrimSuffix(collapseWhitespace(cells.Eq(0).Text()), ":"))
		value := collapseWhitespace(cells.Eq(1).Text())
		if label == "" || value == "" {
			return
		}
		raw := map[string]any{"label": label}
		if anchor := cells.Eq(1).Find("a[href]").First(); anchor.Length() > 0 {
			if href, ok := anchor.Attr("href"); ok && strings.TrimSpace(href) != "" {
				raw["href"] = strings.TrimSpace(href)
			}
		}
		attributes = appendAttribute(attributes, ingest.Attribute{
			Key:   attributeKey(label),
			Label: label,
			Value: value,
			Raw:   raw,
		})
	})
	return attributes
}

func attributeKey(label string) string {
	lower := strings.ToLower(collapseWhitespace(label))
	fields := strings.Fields(lower)
	if len(fields) == 2 && fields[0] == "mobile" && digitCount(fields[1]) == len(fields[1]) {
		return "mobile_" + fields[1]
	}
	switch lower {
	case "trade name":
		return "trade_name"
	case "business name":
		return "business_name"
	case "business type":
		return "business_type"
	case "address":
		return "street_address"
	case "location":
		return "location"
	case "number of employees":
		return "employee_range"
	case "general manager":
		return "general_manager"
	case "establishment year":
		return "establishment_year"
	case "verified on":
		return "verified_on"
	case "website":
		return "website"
	case "telephone":
		return "telephone"
	case "fax":
		return "fax"
	default:
		return "addisbiz." + slugifyLabel(label)
	}
}

// appendAttribute keeps every captured row even when two labels normalize to
// the same key.
func appendAttribute(attributes []ingest.Attribute, attribute ingest.Attribute) []ingest.Attribute {
	key := attribute.Key
	for suffix := 2; ; suffix++ {
		taken := false
		for _, existing := range attributes {
			if existing.Key == key {
				taken = true
				break
			}
		}
		if !taken {
			attribute.Key = key
			return append(attributes, attribute)
		}
		key = attribute.Key + "_" + strconv.Itoa(suffix)
	}
}

func readLogo(doc *goquery.Document, base *url.URL) string {
	raw := ""
	if logo := doc.Find(".businesslogo[src]").First(); logo.Length() > 0 {
		raw, _ = logo.Attr("src")
	}
	if strings.TrimSpace(raw) == "" {
		raw, _ = doc.Find("meta[property='og:image']").First().Attr("content")
	}
	resolved, ok := resolveBreadcrumbHref(base, raw)
	if !ok || !isHTTP(resolved.Scheme) {
		return ""
	}
	return resolved.String()
}

// readLinks captures every link on the listing, classified for later use. The
// canonical website field remains extractWebsite's job.
func readLinks(doc *goquery.Document, base *url.URL) []map[string]string {
	links := make([]map[string]string, 0, 8)
	seen := make(map[string]struct{})
	doc.Find("article a[href]").Each(func(_ int, anchor *goquery.Selection) {
		href, _ := anchor.Attr("href")
		href = strings.TrimSpace(href)
		if href == "" {
			return
		}
		text := publishedText(anchor.Text())
		lower := strings.ToLower(href)

		kind := ""
		switch {
		case strings.HasPrefix(lower, "tel:"):
			kind = "tel"
		case strings.HasPrefix(lower, "mailto:"):
			kind = "mailto"
		default:
			resolved, ok := resolveBreadcrumbHref(base, href)
			if !ok || !isHTTP(resolved.Scheme) {
				return
			}
			href = resolved.String()
			switch {
			case isSameHost(resolved.Hostname()):
				kind = "internal"
			case isSocialHost(resolved.Hostname()):
				kind = "social"
			default:
				kind = "website"
			}
		}

		key := kind + "\x00" + href
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		links = append(links, map[string]string{"kind": kind, "href": href, "text": text})
	})
	return links
}

func recordFlags(rec *ingest.Record, hasJSONLD, categoryIncomplete bool) []string {
	flags := []string{"unverified_directory", "missing_tin"}
	if !hasJSONLD {
		flags = append(flags, "jsonld_missing")
	}
	if categoryIncomplete {
		flags = append(flags, "category_incomplete")
	}
	if len(rec.Phones) == 0 {
		flags = append(flags, "missing_phone")
	}
	if normalizeAddress(rec.Address) == "" {
		flags = append(flags, "missing_address")
	}
	if rec.Website == "" {
		flags = append(flags, "missing_website")
	}
	if rec.Name == "" {
		flags = append(flags, "invalid")
	}
	return flags
}
