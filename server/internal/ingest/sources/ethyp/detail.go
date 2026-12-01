package ethyp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"hubel/server/internal/ingest"
)

// parseDetail extracts one company profile. JSON-LD is preferred where it is
// present; the rendered HTML is both the fallback and the source of the
// role-labelled contact fields and categories that JSON-LD omits.
func (a *Adapter) parseDetail(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return ingest.Result{}, fmt.Errorf("ethyp: parse detail %q: %w: %w", item.URL, err, ingest.ErrPermanent)
	}

	jsonld := findLocalBusinessJSONLD(doc)
	doc.Find("script, style, noscript").Remove()

	rec := &ingest.Record{
		SourceKey: item.Key,
		Kind:      recordKind,
		SourceURL: item.URL,
	}

	rec.Name = detailName(doc, jsonld)
	rec.Address = detailAddress(doc, jsonld)
	rec.Phones = detailPhones(doc, jsonld)
	rec.Emails = detailEmails(doc)
	rec.Website = detailWebsite(doc, jsonld)
	rec.Descriptions.Long, rec.Descriptions.LongHTML = detailDescription(doc)

	labels := labeledValues(doc)
	categories, unmapped := readCategories(doc)
	rec.Categories = categories
	if len(categories) > 0 {
		first := categories[0]
		rec.Sector = first.SectorLabel
		rec.Category = first.CategoryLabel
		rec.SectorSlug = first.SectorSlug
		rec.CategorySlug = first.CategorySlug
	}
	keywords := readKeywords(doc)
	logo := detailLogo(doc, a)
	geo := detailGeo(doc, jsonld)
	verified := doc.Find(".vvv_verified").Length() > 0
	years := publishedText(doc.Find(".vvv_business_age i").First().Text())

	rec.Attributes = buildAttributes(rec, labels, keywords, logo, geo, verified, years, unmapped)
	flags := captureFlags(rec, logo, len(unmapped) > 0)
	// Capture flags are provenance attributes, not quality flags: the publisher
	// never clears arbitrary quality_flags, so persisting them there would leave
	// missing_description true after the gap is filled.
	rec.Attributes = appendAttribute(rec.Attributes, ingest.Attribute{
		Key:   "capture_flags",
		Label: "Capture flags",
		Value: strings.Join(flags, ", "),
	})
	rec.Raw = buildRaw(rec, labels, keywords, logo, geo, verified, years, unmapped)

	return ingest.Result{Record: rec}, nil
}

func detailName(doc *goquery.Document, jsonld map[string]any) string {
	if jsonld != nil {
		if name := publishedText(firstText(jsonld["name"])); name != "" {
			return name
		}
	}
	if name := publishedText(doc.Find("#company_name").First().Text()); name != "" {
		return name
	}
	heading := publishedText(doc.Find("h1").First().Text())
	if idx := strings.LastIndex(heading, " - "); idx > 0 && strings.Contains(heading[idx:], "Ethiopia") {
		heading = strings.TrimSpace(heading[:idx])
	}
	return heading
}

func detailAddress(doc *goquery.Document, jsonld map[string]any) ingest.Address {
	html := splitAddress(publishedText(doc.Find("#company_address").First().Text()))
	address := ingest.Address{}
	if jsonld != nil {
		if raw := postalAddress(jsonld["address"]); raw != nil {
			address = ingest.Address{
				Street:  publishedText(firstText(raw["streetAddress"])),
				City:    publishedText(firstText(raw["addressLocality"])),
				Region:  publishedText(firstText(raw["addressRegion"])),
				Country: countryName(publishedText(firstText(raw["addressCountry"]))),
			}
		}
	}
	// JSON-LD sometimes publishes only a locality; fill the missing parts from
	// the rendered address rather than losing the street outright.
	if address.Street == "" {
		address.Street = html.Street
	}
	if address.City == "" {
		address.City = html.City
	}
	if address.Region == "" {
		address.Region = html.Region
	}
	if address.Country == "" {
		address.Country = html.Country
	}
	return address
}

func detailPhones(doc *goquery.Document, jsonld map[string]any) []ingest.Phone {
	phones := make([]ingest.Phone, 0, 4)
	if jsonld != nil {
		for _, number := range textValues(jsonld["telephone"]) {
			phones = append(phones, ingest.Phone{Kind: "office", Number: number})
		}
		for _, number := range textValues(jsonld["faxNumber"]) {
			phones = append(phones, ingest.Phone{Kind: "fax", Number: number})
		}
	}

	doc.Find("#company_item .info").Each(func(_ int, block *goquery.Selection) {
		label := collapseWhitespace(block.Find(".label").First().Text())
		kind := phoneKindFromLabel(label)
		if kind == "other" && !strings.Contains(strings.ToLower(label), "number") {
			return
		}
		links := block.Find(`a[href^="tel:"]`)
		if links.Length() > 0 {
			links.Each(func(_ int, anchor *goquery.Selection) {
				href, _ := anchor.Attr("href")
				phones = append(phones, ingest.Phone{
					Kind:   kind,
					Number: strings.TrimPrefix(href, "tel:"),
				})
			})
			return
		}
		for _, number := range splitPhoneValues(collapseWhitespace(block.Find(".text").First().Text())) {
			phones = append(phones, ingest.Phone{Kind: kind, Number: number})
		}
	})
	return normalizePhones(phones)
}

func detailEmails(doc *goquery.Document) []string {
	var emails []string
	seen := make(map[string]bool)
	doc.Find(`a[href^="mailto:"]`).Each(func(_ int, anchor *goquery.Selection) {
		href, _ := anchor.Attr("href")
		email, ok := ingest.NormalizeEmail(href)
		if !ok || seen[strings.ToLower(email)] {
			return
		}
		seen[strings.ToLower(email)] = true
		emails = append(emails, email)
	})
	return emails
}

func detailWebsite(doc *goquery.Document, jsonld map[string]any) string {
	if jsonld != nil {
		for _, candidate := range textValues(jsonld["url"]) {
			if website := normalizeWebsite(candidate); website != "" {
				return website
			}
		}
	}

	var website string
	doc.Find(".weblinks a[href]").EachWithBreak(func(_ int, anchor *goquery.Selection) bool {
		href, _ := anchor.Attr("href")
		target := redirectTarget(href)
		if target == "" {
			target = href
		}
		if resolved := normalizeWebsite(target); resolved != "" {
			website = resolved
			return false
		}
		return true
	})
	return website
}

// redirectTarget extracts the u= target from a /redir/{id}?u= link.
func redirectTarget(href string) string {
	u, err := url.Parse(strings.TrimSpace(href))
	if err != nil || !strings.Contains(u.Path, "/redir/") {
		return ""
	}
	return u.Query().Get("u")
}

func detailDescription(doc *goquery.Document) (string, string) {
	block := doc.Find(".info .text.desc").First()
	if block.Length() == 0 {
		return "", ""
	}
	html, err := block.Html()
	if err != nil {
		html = ""
	}
	return collapseWhitespace(block.Text()), strings.TrimSpace(html)
}

// labeledValues reads the profile's labelled info rows, including the extra
// rows (contact person, establishment year, employees, working hours) that are
// not wrapped in a .text element.
func labeledValues(doc *goquery.Document) map[string]string {
	out := make(map[string]string)
	doc.Find("#company_item .info").Each(func(_ int, block *goquery.Selection) {
		label := publishedText(block.Find(".label").First().Text())
		if label == "" {
			return
		}
		value := ""
		if text := block.Find(".text").First(); text.Length() > 0 {
			value = publishedText(text.Text())
		} else {
			value = publishedText(strings.TrimPrefix(collapseWhitespace(block.Text()), collapseWhitespace(label)))
		}
		if value == "" {
			return
		}
		if _, exists := out[label]; !exists {
			out[label] = value
		}
	})
	return out
}

// readCategories returns the mapped categories and the published labels of
// category slugs that have no canonical sector.
func readCategories(doc *goquery.Document) ([]ingest.Category, []string) {
	var out []ingest.Category
	var unmapped []string
	seen := make(map[string]bool)
	seenUnmapped := make(map[string]bool)
	doc.Find("a.profile_category[href]").Each(func(_ int, anchor *goquery.Selection) {
		href, _ := anchor.Attr("href")
		u, err := url.Parse(strings.TrimSpace(href))
		if err != nil {
			return
		}
		slug, ok := categorySlug(u.Path)
		if !ok {
			return
		}
		category, ok := categoryFor(slug)
		if !ok {
			label := publishedText(anchor.Text())
			if label == "" {
				label = strings.ReplaceAll(slug, "_", " ")
			}
			if !seenUnmapped[label] {
				seenUnmapped[label] = true
				unmapped = append(unmapped, label)
			}
			return
		}
		if label := publishedText(anchor.Text()); label != "" {
			category.CategoryLabel = label
			if slugified := slugifyLabel(label); slugified != "" {
				category.CategorySlug = slugified
			}
			category.Path = []ingest.CategoryLink{{Label: category.CategoryLabel, Slug: category.CategorySlug}}
		}
		key := category.SectorSlug + "\x00" + category.CategorySlug
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, category)
	})
	return out, unmapped
}

func readKeywords(doc *goquery.Document) []string {
	var out []string
	seen := make(map[string]bool)
	doc.Find("a.profile_keyword").Each(func(_ int, anchor *goquery.Selection) {
		label := publishedText(anchor.Text())
		if label == "" || seen[label] {
			return
		}
		seen[label] = true
		out = append(out, label)
	})
	return out
}

func detailLogo(doc *goquery.Document, a *Adapter) string {
	if href, ok := doc.Find(`link[rel="preload"][as="image"][href]`).First().Attr("href"); ok {
		if u, ok := a.resolveLink(href); ok {
			return realLogo(u)
		}
	}
	src, ok := doc.Find(".photos img[data-src]").First().Attr("data-src")
	if !ok {
		return ""
	}
	u, ok := a.resolveLink(src)
	if !ok {
		return ""
	}
	return realLogo(u)
}

// realLogo rejects the site's default image; the spec treats it as "no logo".
func realLogo(u *url.URL) string {
	if strings.Contains(u.Path, "/img/def/") {
		return ""
	}
	return u.String()
}

func detailGeo(doc *goquery.Document, jsonld map[string]any) string {
	if jsonld != nil {
		if geo, ok := jsonld["geo"].(map[string]any); ok {
			lat := publishedText(firstText(geo["latitude"]))
			lng := publishedText(firstText(geo["longitude"]))
			if lat != "" && lng != "" {
				return lat + "," + lng
			}
		}
	}
	canvas := doc.Find("#map_canvas").First()
	lat, _ := canvas.Attr("data-map-ltd")
	lng, _ := canvas.Attr("data-map-lng")
	if lat != "" && lng != "" {
		return lat + "," + lng
	}
	return ""
}

func buildAttributes(rec *ingest.Record, labels map[string]string, keywords []string, logo, geo string, verified bool, years string, unmapped []string) []ingest.Attribute {
	attrs := make([]ingest.Attribute, 0, 16)
	add := func(key, label, value string) {
		if value == "" {
			return
		}
		attrs = appendAttribute(attrs, ingest.Attribute{Key: key, Label: label, Value: value})
	}

	add("business_name", "Business name", rec.Name)
	add("source_profile_id", "Source profile id", rec.SourceKey)
	add("address", "Address", joinAddress(rec.Address))
	add("website", "Website", rec.Website)
	for _, phone := range rec.Phones {
		add("telephone", "Telephone", phone.Number)
	}
	add("contact_person", "Contact person", labels["Contact Person"])
	add("company_manager", "Company manager", labels["Company manager"])
	add("working_hours", "Working hours", labels["Working hours"])
	add("establishment_year", "Establishment year", labels["Establishment year"])
	add("employees", "Employees", labels["Employees"])
	add("logo_url", "Logo", logo)
	add("description_long", "Description", rec.Descriptions.Long)
	if len(rec.Categories) > 0 {
		names := make([]string, 0, len(rec.Categories))
		for _, category := range rec.Categories {
			names = append(names, category.CategoryLabel)
		}
		add("categories", "Categories", strings.Join(names, ", "))
	}
	add("keywords", "Keywords", strings.Join(keywords, ", "))
	add("industry", "Industry", strings.Join(unmapped, ", "))
	if verified {
		add("verified", "Verified", "true")
	}
	add("years_in_business", "Years in business", strings.TrimPrefix(years, "+"))
	add("geo", "Geo", geo)
	return attrs
}

func captureFlags(rec *ingest.Record, logo string, unmapped bool) []string {
	var flags []string
	if strings.TrimSpace(rec.Name) == "" {
		flags = append(flags, "invalid_name")
	}
	if rec.Descriptions.Long == "" {
		flags = append(flags, "missing_description")
	}
	if joinAddress(rec.Address) == "" {
		flags = append(flags, "missing_address")
	}
	if rec.Website == "" {
		flags = append(flags, "missing_website")
	}
	if len(rec.Categories) == 0 {
		flags = append(flags, "no_categories")
	}
	if unmapped {
		flags = append(flags, "sector_unmapped")
	}
	if logo == "" || strings.Contains(logo, "/img/def/") {
		flags = append(flags, "placeholder_logo")
	}
	return flags
}

func buildRaw(rec *ingest.Record, labels map[string]string, keywords []string, logo, geo string, verified bool, years string, unmapped []string) map[string]any {
	phones := make([]map[string]string, 0, len(rec.Phones))
	for _, phone := range rec.Phones {
		phones = append(phones, map[string]string{"kind": phone.Kind, "number": phone.Number})
	}
	categories := make([]map[string]string, 0, len(rec.Categories))
	for _, category := range rec.Categories {
		categories = append(categories, map[string]string{
			"sector":   category.SectorSlug,
			"category": category.CategorySlug,
			"label":    category.CategoryLabel,
		})
	}
	return map[string]any{
		"name":               rec.Name,
		"address":            rec.Address,
		"phones":             phones,
		"website":            rec.Website,
		"description":        rec.Descriptions.Long,
		"categories":         categories,
		"keywords":           keywords,
		"industry":           unmapped,
		"contact_person":     labels["Contact Person"],
		"company_manager":    labels["Company manager"],
		"working_hours":      labels["Working hours"],
		"establishment_year": labels["Establishment year"],
		"employees":          labels["Employees"],
		"logo":               logo,
		"geo":                geo,
		"verified":           verified,
		"years_in_business":  years,
	}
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
		key = fmt.Sprintf("%s_%d", attribute.Key, i)
	}
	attribute.Key = key
	return append(attrs, attribute)
}

// ---- tolerant JSON-LD decoding ----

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
