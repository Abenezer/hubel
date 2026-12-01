package hulunem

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

// parseDetail extracts one business profile. The page publishes a schema.org
// business object in JSON-LD (Hotel, Restaurant, BankOrCreditUnion, …); the
// rendered HTML supplies the fields the object omits, such as the street line,
// amenities, services and the readable opening hours.
func (a *Adapter) parseDetail(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return ingest.Result{}, fmt.Errorf("hulunem: parse detail %q: %w: %w", item.URL, err, ingest.ErrPermanent)
	}

	jsonld := findBusinessJSONLD(doc)
	doc.Find("script, style, noscript").Remove()

	rec := &ingest.Record{
		SourceKey: item.Key,
		Kind:      recordKind,
		SourceURL: item.URL,
	}

	rec.Name = detailName(doc, jsonld)
	rec.Address = detailAddress(doc, jsonld)
	rec.Website = detailWebsite(jsonld)
	rec.Descriptions.Long, rec.Descriptions.LongHTML = detailDescription(doc, jsonld)
	// Phones and emails are intentionally not read: llms.txt forbids automated
	// collection and the site serves them behind a human-check endpoint.

	categories, unmapped := readCategories(doc, a)
	rec.Categories = categories
	populateCategories(rec)

	logo := a.detailLogo(doc, jsonld)
	geo := detailGeo(jsonld)
	amenities := detailList(doc, "#amenities .lp-am")
	services := detailList(doc, "#services .lp-am")
	hours := detailHours(doc, jsonld)
	price := detailPrice(doc, jsonld)
	rating, ratingCount := detailRating(doc, jsonld)
	rank := publishedText(doc.Find(".lp-rank").First().Text())
	listingID := detailListingID(doc)
	if listingID == "" {
		listingID = item.Key
	}
	businessType := detailBusinessType(jsonld)
	lastUpdated := detailLastUpdated(doc)

	rec.Attributes = buildAttributes(rec, attributesInput{
		listingID:    listingID,
		businessType: businessType,
		amenities:    amenities,
		services:     services,
		hours:        hours,
		price:        price,
		rating:       rating,
		ratingCount:  ratingCount,
		rank:         rank,
		lastUpdated:  lastUpdated,
		geo:          geo,
		logo:         logo,
	})

	flags := captureFlags(rec, logo, unmapped)
	rec.Flags = flags
	rec.Attributes = appendAttribute(rec.Attributes, ingest.Attribute{
		Key:   "capture_flags",
		Label: "Capture flags",
		Value: strings.Join(flags, ", "),
	})
	rec.Raw = buildRaw(rec, attributesInput{
		listingID:    listingID,
		businessType: businessType,
		amenities:    amenities,
		services:     services,
		hours:        hours,
		price:        price,
		rating:       rating,
		ratingCount:  ratingCount,
		rank:         rank,
		lastUpdated:  lastUpdated,
		geo:          geo,
		logo:         logo,
	})

	return ingest.Result{Record: rec}, nil
}

func detailName(doc *goquery.Document, jsonld map[string]any) string {
	if jsonld != nil {
		if name := publishedText(firstText(jsonld["name"])); name != "" {
			return name
		}
	}
	heading := publishedText(doc.Find("h1").First().Text())
	if idx := strings.LastIndex(heading, " - "); idx > 0 && strings.HasSuffix(heading, "Hulunem") {
		heading = strings.TrimSpace(heading[:idx])
	}
	return heading
}

// detailAddress prefers the JSON-LD postal address and fills the street line,
// which JSON-LD usually omits, from the rendered address block.
func detailAddress(doc *goquery.Document, jsonld map[string]any) ingest.Address {
	var rec ingest.Address
	if jsonld != nil {
		if address := postalAddress(jsonld["address"]); address != nil {
			rec.Street = publishedText(firstText(address["streetAddress"]))
			rec.City = publishedText(firstText(address["addressLocality"]))
			rec.Region = publishedText(firstText(address["addressRegion"]))
			rec.Country = normalizeCountry(firstText(address["addressCountry"]))
		}
	}

	lines := addressLines(doc)
	if len(lines) > 0 {
		if country := normalizeCountry(lines[len(lines)-1]); isCountryLine(lines[len(lines)-1]) {
			rec.Country = country
			lines = lines[:len(lines)-1]
		}
	}
	switch {
	case len(lines) == 1:
		// One published line is a street when JSON-LD already named the city.
		if rec.City != "" {
			if rec.Street == "" || duplicateStreet(rec) {
				rec.Street = lines[0]
			}
		} else {
			rec.City = lines[0]
		}
	case len(lines) > 1:
		city := lines[len(lines)-1]
		streetLines := lines[:len(lines)-1]
		if rec.City == "" {
			rec.City = city
		}
		if rec.Street == "" || duplicateStreet(rec) {
			rec.Street = strings.Join(streetLines, ", ")
		}
	}
	if rec.City == "" {
		rec.City = publishedText(doc.Find(".lp-cat span").First().Text())
	}
	if rec.Country == "" && (rec.City != "" || rec.Street != "") {
		rec.Country = "Ethiopia"
	}
	if duplicateStreet(rec) {
		rec.Street = ""
	}
	return rec
}

// duplicateStreet reports a JSON-LD street that merely repeats the city and
// country, as several Hulunem profiles publish.
func duplicateStreet(address ingest.Address) bool {
	street := strings.TrimSpace(address.Street)
	if street == "" {
		return false
	}
	city := strings.TrimSpace(address.City)
	country := strings.TrimSpace(address.Country)
	return strings.EqualFold(street, city) ||
		strings.EqualFold(street, country) ||
		strings.EqualFold(street, city+", "+country)
}

// addressLines collects the street and city lines. The page repeats the same
// block for phones and computers, so identical lines are collapsed.
func addressLines(doc *goquery.Document) []string {
	var out []string
	seen := make(map[string]bool)
	doc.Find(".lp-adr p").Each(func(_ int, block *goquery.Selection) {
		if block.HasClass("lp-near1") {
			return
		}
		for _, line := range strings.Split(textWithBreaks(block), "\n") {
			line = publishedText(line)
			if line == "" || seen[line] {
				continue
			}
			seen[line] = true
			out = append(out, line)
		}
	})
	return out
}

// readCategories reads the profile's category links. The visible category
// block is preferred; the breadcrumb trail is the fallback.
func readCategories(doc *goquery.Document, a *Adapter) ([]ingest.Category, bool) {
	var out []ingest.Category
	seen := make(map[string]bool)
	unmapped := false

	add := func(href, label string) {
		slug, ok := categorySlugFromAny(href)
		if !ok {
			return
		}
		category, ok := categoryFor(slug)
		if !ok {
			unmapped = true
			return
		}
		if label = publishedText(label); label != "" {
			category.CategoryLabel = label
		}
		link := ingest.CategoryLink{Label: category.CategoryLabel, Slug: category.CategorySlug}
		if u, ok := a.resolveLink(href); ok {
			link.URL = u.String()
		}
		category.Path = []ingest.CategoryLink{link}

		key := category.SectorSlug + "\x00" + category.CategorySlug
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, category)
	}

	doc.Find(".lp-cat a[href]").Each(func(_ int, anchor *goquery.Selection) {
		href, _ := anchor.Attr("href")
		add(href, anchor.Text())
	})
	if len(out) == 0 {
		doc.Find(`nav.lp-crumbs a[href*="/place/category/"]`).Each(func(_ int, anchor *goquery.Selection) {
			href, _ := anchor.Attr("href")
			label := publishedText(anchor.Text())
			if idx := strings.Index(label, " in "); idx > 0 {
				label = label[:idx]
			}
			add(href, label)
		})
	}
	return out, unmapped
}

func detailWebsite(jsonld map[string]any) string {
	if jsonld == nil {
		return ""
	}
	for _, candidate := range textValues(jsonld["sameAs"]) {
		if website := externalWebsite(candidate); website != "" {
			return website
		}
	}
	// A profile's schema.org url normally points back at Hulunem; only keep it
	// when a source publishes its own site there.
	return externalWebsite(firstText(jsonld["url"]))
}

// externalWebsite normalizes a published URL and drops links back to Hulunem.
func externalWebsite(raw string) string {
	website := normalizeWebsite(raw)
	if website == "" || isHulunemHost(website) {
		return ""
	}
	return website
}

func detailDescription(doc *goquery.Document, jsonld map[string]any) (string, string) {
	block := doc.Find(".lp-desc").First()
	if block.Length() > 0 {
		text := publishedText(block.Text())
		html, err := block.Html()
		if err != nil {
			html = ""
		}
		if text != "" {
			return text, strings.TrimSpace(html)
		}
	}
	if jsonld != nil {
		text := publishedText(firstText(jsonld["description"]))
		return text, text
	}
	return "", ""
}

func (a *Adapter) detailLogo(doc *goquery.Document, jsonld map[string]any) string {
	if jsonld != nil {
		for _, candidate := range imageURLs(jsonld["image"]) {
			if url := normalizeWebsite(candidate); url != "" {
				return url
			}
		}
	}
	src, ok := doc.Find(".lp-photos img[src]").First().Attr("src")
	if !ok {
		return ""
	}
	if u, ok := a.resolveLink(src); ok {
		return u.String()
	}
	return normalizeWebsite(src)
}

func detailGeo(jsonld map[string]any) string {
	if jsonld == nil {
		return ""
	}
	geo, ok := jsonld["geo"].(map[string]any)
	if !ok {
		return ""
	}
	lat := publishedText(firstText(geo["latitude"]))
	lng := publishedText(firstText(geo["longitude"]))
	if lat == "" || lng == "" {
		return ""
	}
	return lat + "," + lng
}

func detailList(doc *goquery.Document, selector string) []string {
	var out []string
	seen := make(map[string]bool)
	doc.Find(selector).Each(func(_ int, item *goquery.Selection) {
		value := publishedText(item.Text())
		if value == "" || seen[value] {
			return
		}
		seen[value] = true
		out = append(out, value)
	})
	return out
}

func detailHours(doc *goquery.Document, jsonld map[string]any) string {
	var rows []string
	doc.Find(".lp-hours tr").Each(func(_ int, row *goquery.Selection) {
		cells := row.Find("td")
		if cells.Length() < 2 {
			return
		}
		day := publishedText(cells.Eq(0).Text())
		value := publishedText(cells.Eq(1).Text())
		if day == "" || value == "" {
			return
		}
		rows = append(rows, day+": "+value)
	})
	if len(rows) > 0 {
		return strings.Join(rows, "; ")
	}
	if jsonld != nil {
		return strings.Join(textValues(jsonld["openingHours"]), "; ")
	}
	return ""
}

func detailPrice(doc *goquery.Document, jsonld map[string]any) string {
	if jsonld != nil {
		if price := publishedText(firstText(jsonld["priceRange"])); price != "" {
			return price
		}
	}
	return publishedText(doc.Find(".lp-chip").First().Text())
}

func detailRating(doc *goquery.Document, jsonld map[string]any) (string, string) {
	if jsonld != nil {
		if rating, ok := jsonld["aggregateRating"].(map[string]any); ok {
			value := publishedText(firstText(rating["ratingValue"]))
			count := publishedText(firstText(rating["ratingCount"]))
			if value != "" {
				return value, count
			}
		}
	}
	badge := publishedText(doc.Find(".lp-badge").First().Text())
	value := strings.TrimSpace(strings.TrimSuffix(badge, "★"))
	return strings.TrimSpace(value), ""
}

func detailBusinessType(jsonld map[string]any) string {
	if jsonld == nil {
		return ""
	}
	switch value := jsonld["@type"].(type) {
	case string:
		return schemaType(value)
	case []any:
		if len(value) > 0 {
			if s, ok := value[0].(string); ok {
				return schemaType(s)
			}
		}
	}
	return ""
}

// detailListingID reads the internal listing id from the claim link. It is a
// stable source identifier that does not change when the profile slug does.
func detailListingID(doc *goquery.Document) string {
	href, ok := doc.Find(`a.lp-seal[href*="listing="]`).First().Attr("href")
	if !ok {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return ""
	}
	return publishedText(u.Query().Get("listing"))
}

func detailLastUpdated(doc *goquery.Document) string {
	if value, ok := doc.Find("dl.lp-qi time[datetime]").First().Attr("datetime"); ok {
		return publishedText(value)
	}
	return ""
}

type attributesInput struct {
	listingID    string
	businessType string
	amenities    []string
	services     []string
	hours        string
	price        string
	rating       string
	ratingCount  string
	rank         string
	lastUpdated  string
	geo          string
	logo         string
}

func buildAttributes(rec *ingest.Record, in attributesInput) []ingest.Attribute {
	attrs := make([]ingest.Attribute, 0, 20)
	add := func(key, label, value string) {
		if value == "" {
			return
		}
		attrs = appendAttribute(attrs, ingest.Attribute{Key: key, Label: label, Value: value})
	}

	add("business_name", "Business name", rec.Name)
	add("source_profile_id", "Source profile id", in.listingID)
	add("business_type", "Business type", in.businessType)
	add("address", "Address", joinAddress(rec.Address))
	add("website", "Website", rec.Website)
	add("description_long", "Description", rec.Descriptions.Long)
	if len(rec.Categories) > 0 {
		names := make([]string, 0, len(rec.Categories))
		for _, category := range rec.Categories {
			names = append(names, category.CategoryLabel)
		}
		add("categories", "Categories", strings.Join(names, ", "))
	}
	add("amenities", "Amenities", strings.Join(in.amenities, ", "))
	add("services", "Services", strings.Join(in.services, ", "))
	add("opening_hours", "Opening hours", in.hours)
	add("price_range", "Price range", in.price)
	add("rating", "Rating", in.rating)
	add("rating_count", "Rating count", in.ratingCount)
	add("rank", "Rank", in.rank)
	add("last_updated", "Last updated", in.lastUpdated)
	add("geo", "Geo", in.geo)
	add("logo_url", "Logo", in.logo)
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
	if len(rec.Categories) == 0 {
		flags = append(flags, "no_categories")
	}
	if unmapped {
		flags = append(flags, "sector_unmapped")
	}
	if logo == "" {
		flags = append(flags, "missing_logo")
	}
	return flags
}

func buildRaw(rec *ingest.Record, in attributesInput) map[string]any {
	categories := make([]map[string]string, 0, len(rec.Categories))
	for _, category := range rec.Categories {
		categories = append(categories, map[string]string{
			"sector":   category.SectorSlug,
			"category": category.CategorySlug,
			"label":    category.CategoryLabel,
		})
	}
	return map[string]any{
		"name":          rec.Name,
		"address":       rec.Address,
		"website":       rec.Website,
		"description":   rec.Descriptions.Long,
		"categories":    categories,
		"amenities":     in.amenities,
		"services":      in.services,
		"opening_hours": in.hours,
		"price_range":   in.price,
		"business_type": in.businessType,
		"geo":           in.geo,
		"logo":          in.logo,
	}
}

// ---- tolerant JSON-LD decoding ----

// metadataTypes are schema.org objects that wrap a page or site rather than
// describe the business itself.
var metadataTypes = map[string]bool{
	"webpage":         true,
	"website":         true,
	"organization":    true,
	"breadcrumblist":  true,
	"imageobject":     true,
	"listitem":        true,
	"itemlist":        true,
	"person":          true,
	"review":          true,
	"aggregaterating": true,
	"postaladdress":   true,
	"geocoordinates":  true,
	"collectionpage":  true,
}

func findBusinessJSONLD(doc *goquery.Document) map[string]any {
	var found map[string]any
	doc.Find(`script[type="application/ld+json"]`).EachWithBreak(func(_ int, s *goquery.Selection) bool {
		var decoded any
		if err := json.Unmarshal([]byte(strings.TrimSpace(s.Text())), &decoded); err != nil {
			return true
		}
		if object := businessObject(decoded); object != nil {
			found = object
			return false
		}
		return true
	})
	return found
}

func businessObject(value any) map[string]any {
	switch v := value.(type) {
	case map[string]any:
		if isBusinessObject(v) {
			return v
		}
		for _, key := range []string{"@graph", "item", "itemListElement", "mainEntity"} {
			if nested, ok := v[key]; ok {
				if object := businessObject(nested); object != nil {
					return object
				}
			}
		}
	case []any:
		for _, item := range v {
			if object := businessObject(item); object != nil {
				return object
			}
		}
	}
	return nil
}

func isBusinessObject(object map[string]any) bool {
	if len(object) == 0 || firstText(object["name"]) == "" {
		return false
	}
	for _, raw := range objectTypes(object["@type"]) {
		if !metadataTypes[strings.ToLower(schemaType(raw))] {
			return true
		}
	}
	// Untyped objects still count when they carry the shape of a profile.
	return object["address"] != nil || object["geo"] != nil || object["openingHours"] != nil
}

func objectTypes(value any) []string {
	switch v := value.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func postalAddress(value any) map[string]any {
	return findTypedObject(value, "PostalAddress", []string{"streetAddress", "addressLocality", "addressRegion", "addressCountry"})
}

func findTypedObject(value any, want string, keys []string) map[string]any {
	switch v := value.(type) {
	case map[string]any:
		for _, key := range keys {
			if _, ok := v[key]; ok {
				return v
			}
		}
		for _, raw := range objectTypes(v["@type"]) {
			if strings.EqualFold(schemaType(raw), want) {
				return v
			}
		}
	case []any:
		for _, item := range v {
			if object := findTypedObject(item, want, keys); object != nil {
				return object
			}
		}
	}
	return nil
}

func imageURLs(value any) []string {
	switch v := value.(type) {
	case string:
		if s := strings.TrimSpace(v); s != "" {
			return []string{s}
		}
	case []any:
		var out []string
		for _, item := range v {
			out = append(out, imageURLs(item)...)
		}
		return out
	case map[string]any:
		for _, key := range []string{"url", "contentUrl"} {
			if item, ok := v[key]; ok {
				if urls := imageURLs(item); len(urls) > 0 {
					return urls
				}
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
