package ethiojobs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"hubel/server/internal/ingest"
)

// logoBase is the CDN that serves bare logo paths published by the profile
// payload.
const logoBase = "https://pub-f30882b481294faa997a4d11ff77ce65.r2.dev/"

// nextDataScript is the id Next.js gives its hydration payload.
const nextDataScript = "script#__NEXT_DATA__"

// parseDetail extracts one company profile. It prefers the page's structured
// payload and falls back to the rendered HTML when the payload is missing or
// unreadable, so a markup change cannot stall the crawl.
func (a *Adapter) parseDetail(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return ingest.Result{}, fmt.Errorf("ethiojobs: parse detail %q: %w: %w", item.URL, err, ingest.ErrPermanent)
	}

	rec := &ingest.Record{
		SourceKey: item.Key,
		Kind:      recordKind,
		SourceURL: item.URL,
	}

	company := decodeCompany(doc)
	if company != nil {
		fillFromPayload(rec, company)
	} else {
		fillFromHTML(rec, doc)
	}

	rec.Attributes = buildAttributes(rec, company)
	rec.Raw = buildRaw(rec)
	return ingest.Result{Record: rec}, nil
}

// decodeCompany returns the company object from __NEXT_DATA__, or nil when the
// script is absent, unparseable, or carries no company.
func decodeCompany(doc *goquery.Document) map[string]any {
	raw := strings.TrimSpace(doc.Find(nextDataScript).First().Text())
	if raw == "" {
		return nil
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return nil
	}
	// The canonical copy lives at props.pageProps.data; the hydration state can
	// carry a second, sometimes trimmed copy. Prefer the canonical one.
	if company, ok := nestedObject(payload, "props", "pageProps", "data"); ok && isCompanyObject(company) {
		return company
	}
	return findCompany(payload)
}

// nestedObject walks a fixed key path.
func nestedObject(root map[string]any, keys ...string) (map[string]any, bool) {
	current := root
	for _, key := range keys {
		next, ok := current[key].(map[string]any)
		if !ok {
			return nil, false
		}
		current = next
	}
	return current, true
}

// findCompany walks the payload for the object that carries a company name,
// stable listings id, and at least one contact or industry field. Walking
// rather than hard-coding the path keeps the adapter working when the site
// reshapes its wrapper.
func findCompany(value any) map[string]any {
	switch node := value.(type) {
	case map[string]any:
		if isCompanyObject(node) {
			return node
		}
		for _, child := range node {
			if found := findCompany(child); found != nil {
				return found
			}
		}
	case []any:
		for _, child := range node {
			if found := findCompany(child); found != nil {
				return found
			}
		}
	}
	return nil
}

func isCompanyObject(object map[string]any) bool {
	if _, ok := object["listings_id"].(string); !ok {
		return false
	}
	if name, ok := object["name"].(string); !ok || strings.TrimSpace(name) == "" {
		return false
	}
	for _, key := range []string{"email", "phone", "website", "industry", "contacts"} {
		if _, ok := object[key]; ok {
			return true
		}
	}
	return false
}

// fillFromPayload maps the structured company record onto the shared Record.
func fillFromPayload(rec *ingest.Record, company map[string]any) {
	rec.Name = stringField(company, "name")
	social := socialFields(company)
	rec.Website = normalizeWebsite(stringField(company, "website"))
	if rec.Website == "" {
		rec.Website = normalizeWebsite(social["companyUrl"])
	}

	industry, parent := industryOf(company)
	if category, ok := categoryFor(industry, parent); ok {
		rec.Categories = []ingest.Category{category}
		rec.Sector = category.SectorLabel
		rec.SectorSlug = category.SectorSlug
		rec.Category = category.CategoryLabel
		rec.CategorySlug = category.CategorySlug
	}
	rec.Emails = collectEmails(company, stringField(company, "description"))
	rec.Phones = normalizePhones(phoneFields(company))
	rec.Descriptions.Long, rec.Descriptions.LongHTML = readDescription(stringField(company, "description"))

	// A profile without a description often still publishes job ads in the same
	// payload. Use the newest ad verbatim, tagged so consumers know its source.
	jobs := activeJobs(company)
	var chosenJob map[string]any
	if strings.TrimSpace(rec.Descriptions.Long) == "" {
		if job, ok := newestJobWithDescription(jobs); ok {
			rec.Descriptions.Long, rec.Descriptions.LongHTML = readDescription(stringField(job, "description"))
			chosenJob = job
		}
	}

	rec.Attributes = []ingest.Attribute{
		{Key: "business_name", Label: "Business name", Value: rec.Name},
	}
	if legal := stringField(company, "name_legal"); legal != "" {
		rec.Attributes = append(rec.Attributes, ingest.Attribute{
			Key: "name_legal", Label: "Legal name", Value: legal,
		})
	}
	if industry != "" {
		rec.Attributes = append(rec.Attributes, ingest.Attribute{
			Key: "industry", Label: "Industry", Value: industry,
		})
	}
	if parent != "" {
		rec.Attributes = append(rec.Attributes, ingest.Attribute{
			Key: "sector", Label: "Sector", Value: parent,
		})
	}
	if tin := tinOf(company); tin != "" {
		rec.Attributes = append(rec.Attributes, ingest.Attribute{
			Key: "tin", Label: "TIN", Value: tin,
		})
	}
	rec.Attributes = append(rec.Attributes, jobAttributes(jobs, chosenJob)...)
}

// jobAttributes records where the description came from and the company's most
// recent hiring activity. Empty values are skipped so the record stays stable.
func jobAttributes(jobs []map[string]any, chosen map[string]any) []ingest.Attribute {
	attributes := make([]ingest.Attribute, 0, 6)
	add := func(key, label, value string) {
		if value != "" {
			attributes = append(attributes, ingest.Attribute{Key: key, Label: label, Value: value})
		}
	}
	if chosen != nil {
		add("description_source", "Description source", "job")
		add("job_title", "Job title", stringField(chosen, "title"))
		add("job_slug", "Job slug", stringField(chosen, "slug"))
		add("job_published_at", "Job published at", jobTimestamp(chosen))
	}
	if latest, ok := latestJob(jobs); ok {
		add("last_job_posted_at", "Last job posted at", jobTimestamp(latest))
		add("latest_job_title", "Latest job title", stringField(latest, "title"))
	}
	return attributes
}

// activeJobs returns the payload's active job objects.
func activeJobs(company map[string]any) []map[string]any {
	list, _ := company["active_jobs"].([]any)
	jobs := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		if job, ok := entry.(map[string]any); ok {
			jobs = append(jobs, job)
		}
	}
	return jobs
}

// latestJob returns the job with the newest publish date. Jobs without a
// parseable date sort last; ties keep the first.
func latestJob(jobs []map[string]any) (map[string]any, bool) {
	var latest map[string]any
	var latestAt time.Time
	for _, job := range jobs {
		if jobNewer(job, jobDate(job), latest, latestAt) {
			latest, latestAt = job, jobDate(job)
		}
	}
	return latest, latest != nil
}

// newestJobWithDescription returns the newest job that actually carries text.
func newestJobWithDescription(jobs []map[string]any) (map[string]any, bool) {
	var chosen map[string]any
	var chosenAt time.Time
	for _, job := range jobs {
		if strings.TrimSpace(stringField(job, "description")) == "" {
			continue
		}
		if jobNewer(job, jobDate(job), chosen, chosenAt) {
			chosen, chosenAt = job, jobDate(job)
		}
	}
	return chosen, chosen != nil
}

// jobNewer reports whether candidate should replace current. Ties are broken by
// slug so a payload whose order is not guaranteed still yields one record.
func jobNewer(candidate map[string]any, candidateAt time.Time, current map[string]any, currentAt time.Time) bool {
	if current == nil {
		return true
	}
	if candidateAt.After(currentAt) {
		return true
	}
	if candidateAt.Equal(currentAt) {
		return stringField(candidate, "slug") < stringField(current, "slug")
	}
	return false
}

// jobDate parses a published timestamp. Missing or malformed values are zero.
func jobDate(job map[string]any) time.Time {
	raw := stringField(job, "date_published")
	if raw == "" {
		return time.Time{}
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}
	}
	return at
}

// jobTimestamp renders a job date as RFC 3339, or "" when unknown.
func jobTimestamp(job map[string]any) string {
	at := jobDate(job)
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}

// fillFromHTML maps the rendered page when the payload is unavailable. It is
// deliberately smaller: the payload is the richer source, and the fallback
// exists to keep records flowing.
func fillFromHTML(rec *ingest.Record, doc *goquery.Document) {
	rec.Name = collapseWhitespace(doc.Find("h1.heading1").First().Text())
	industry := collapseWhitespace(doc.Find("div.company-tag").First().Text())

	description := doc.Find("div.company-detail-text").First()
	rec.Descriptions.Long = collapseWhitespace(description.Text())
	if html, err := description.Html(); err == nil {
		rec.Descriptions.LongHTML = strings.TrimSpace(html)
	}

	if category, ok := categoryFor(industry, ""); ok {
		rec.Categories = []ingest.Category{category}
		rec.Sector = category.SectorLabel
		rec.SectorSlug = category.SectorSlug
		rec.Category = category.CategoryLabel
		rec.CategorySlug = category.CategorySlug
	}

	rec.Attributes = []ingest.Attribute{
		{Key: "business_name", Label: "Business name", Value: rec.Name},
	}
	if industry != "" {
		rec.Attributes = append(rec.Attributes, ingest.Attribute{
			Key: "industry", Label: "Industry", Value: industry,
		})
	}
	if src, ok := doc.Find("img.company-detail-logo").First().Attr("src"); ok {
		if logo := absoluteLogo(src); logo != "" {
			rec.Attributes = append(rec.Attributes, ingest.Attribute{
				Key: "logo_url", Label: "Logo", Value: logo,
			})
		}
	}
	if links := domLinks(doc); len(links) > 0 {
		rec.Attributes = append(rec.Attributes, ingest.Attribute{
			Key: "links", Label: "Links", Raw: map[string]any{"items": links},
		})
	}

	doc.Find("a[href]").Each(func(_ int, anchor *goquery.Selection) {
		href, _ := anchor.Attr("href")
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(href)), "mailto:") {
			if email, ok := normalizeEmail(href); ok {
				rec.Emails = appendUnique(rec.Emails, email)
			}
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(href)), "tel:") {
			rec.Phones = normalizePhones(append(phoneStrings(rec.Phones), href[len("tel:"):]))
		}
	})
}

// domLinks reads the profile's social block from the rendered page.
func domLinks(doc *goquery.Document) []map[string]string {
	out := make([]map[string]string, 0, 4)
	doc.Find("div.company-detail-social a[href]").Each(func(_ int, anchor *goquery.Selection) {
		href, _ := anchor.Attr("href")
		href = normalizeWebsite(href)
		if href == "" {
			return
		}
		out = append(out, map[string]string{
			"kind": "social", "href": href, "text": collapseWhitespace(anchor.Text()),
		})
	})
	return out
}

// buildAttributes completes the attribute list shared by both extraction
// paths. Links are read from the payload's social object when present.
func buildAttributes(rec *ingest.Record, company map[string]any) []ingest.Attribute {
	attributes := rec.Attributes
	if rec.Website != "" {
		attributes = append(attributes, ingest.Attribute{Key: "website", Label: "Website", Value: rec.Website})
	}
	if logo := detailLogo(rec, company); logo != "" && attributeOf(rec, "logo_url") == nil {
		attributes = append(attributes, ingest.Attribute{Key: "logo_url", Label: "Logo", Value: logo})
	}
	if len(rec.Phones) > 0 {
		numbers := make([]string, 0, len(rec.Phones))
		for _, phone := range rec.Phones {
			numbers = append(numbers, phone.Number)
		}
		attributes = append(attributes, ingest.Attribute{
			Key: "telephone", Label: "Telephone",
			Value: strings.Join(numbers, ", "),
			Raw:   map[string]any{"numbers": numbers},
		})
	}
	for i, email := range rec.Emails {
		key := "email"
		if i > 0 {
			key = fmt.Sprintf("email_%d", i+1)
		}
		attributes = append(attributes, ingest.Attribute{Key: key, Label: "Email", Value: email})
	}
	if rec.Descriptions.Long != "" || rec.Descriptions.LongHTML != "" {
		attributes = append(attributes, ingest.Attribute{
			Key: "description_long", Label: "Long description",
			Value: rec.Descriptions.Long,
			Raw:   map[string]any{"html": rec.Descriptions.LongHTML},
		})
	}
	if links := collectLinks(company); len(links) > 0 {
		attributes = append(attributes, ingest.Attribute{
			Key: "links", Label: "Links", Raw: map[string]any{"items": links},
		})
	}
	if id := profileID(rec, company); id != "" {
		attributes = append(attributes, ingest.Attribute{
			Key: "source_profile_id", Label: "Source profile id", Value: id,
		})
	}

	flags := captureFlags(rec, industryLabel(rec), detailLogo(rec, company))
	flagJSON, _ := json.Marshal(flags)
	attributes = append(attributes, ingest.Attribute{
		Key: "capture_flags", Label: "Capture flags",
		Value: string(flagJSON),
		Raw:   map[string]any{"flags": flags},
	})
	return attributes
}

// buildRaw is an explicit whitelist. Volatile job data, counters, and the
// payload's encrypted id blobs are never copied: they change on every request
// and would make every record hash differently on every run.
func buildRaw(rec *ingest.Record) map[string]any {
	numbers := make([]string, 0, len(rec.Phones))
	for _, phone := range rec.Phones {
		numbers = append(numbers, phone.Number)
	}
	raw := map[string]any{
		"business_name": rec.Name,
		"website":       rec.Website,
		"emails":        rec.Emails,
		"phones":        numbers,
	}
	for _, key := range []string{"description_source", "last_job_posted_at"} {
		if attr := attributeOf(rec, key); attr != nil && attr.Value != "" {
			raw[key] = attr.Value
		}
	}
	return raw
}

// industryLabel returns the published industry name, if any.
func industryLabel(rec *ingest.Record) string {
	if attr := attributeOf(rec, "industry"); attr != nil {
		return attr.Value
	}
	return ""
}

// attributeOf returns the attribute with key, or nil.
func attributeOf(rec *ingest.Record, key string) *ingest.Attribute {
	for i := range rec.Attributes {
		if rec.Attributes[i].Key == key {
			return &rec.Attributes[i]
		}
	}
	return nil
}

func stringField(object map[string]any, key string) string {
	value, _ := object[key].(string)
	return strings.TrimSpace(value)
}

// industryOf returns the industry name and its parent sector title.
func industryOf(company map[string]any) (string, string) {
	industry, ok := company["industry"].(map[string]any)
	if !ok {
		return "", ""
	}
	name := stringField(industry, "name")
	parent, _ := industry["parent_attribute"].(map[string]any)
	return name, stringField(parent, "title")
}

// tinOf reads an optional TIN from the payload's social object. It is stored
// as an attribute only: a directory-scraped TIN is never a trusted key.
func tinOf(company map[string]any) string {
	return strings.TrimSpace(socialFields(company)["tinNumber"])
}

// socialFields normalizes the payload's social member, which arrives as an
// object, as a ["label", value] pair list, or as objects with type/url members.
func socialFields(company map[string]any) map[string]string {
	out := make(map[string]string, 6)
	switch social := company["social"].(type) {
	case map[string]any:
		for key, value := range social {
			if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
				out[key] = strings.TrimSpace(text)
			}
		}
	case []any:
		// A bare pair list, ["label", value], is one entry; a list of pairs or
		// objects is many.
		if len(social) == 2 {
			if label, ok := social[0].(string); ok {
				if value, ok := social[1].(string); ok && strings.TrimSpace(value) != "" {
					out[strings.TrimSpace(label)] = strings.TrimSpace(value)
				}
				return out
			}
		}
		for _, entry := range social {
			switch item := entry.(type) {
			case []any:
				if len(item) == 2 {
					if label, ok := item[0].(string); ok {
						if value, ok := item[1].(string); ok && strings.TrimSpace(value) != "" {
							out[strings.TrimSpace(label)] = strings.TrimSpace(value)
						}
					}
				}
			case map[string]any:
				label := stringField(item, "type")
				if label == "" {
					label = stringField(item, "name")
				}
				value := stringField(item, "url")
				if label != "" && value != "" {
					out[label] = value
				}
			}
		}
	}
	return out
}

// phoneFields collects every phone the payload publishes, tolerating both
// contact shapes: an object with a phone key and a ["phone", value] pair list.
func phoneFields(company map[string]any) []string {
	values := make([]string, 0, 2)
	if phone := stringField(company, "phone"); phone != "" {
		values = append(values, phone)
	}
	switch contacts := company["contacts"].(type) {
	case map[string]any:
		if phone := stringField(contacts, "phone"); phone != "" {
			values = append(values, phone)
		}
	case []any:
		for i := 0; i+1 < len(contacts); i++ {
			if label, _ := contacts[i].(string); !strings.EqualFold(label, "phone") {
				continue
			}
			if value, _ := contacts[i+1].(string); value != "" {
				values = append(values, value)
			}
		}
	}
	return values
}

// emailFields mirrors phoneFields for the email member.
func emailFields(company map[string]any) []string {
	values := make([]string, 0, 2)
	if email := stringField(company, "email"); email != "" {
		values = append(values, email)
	}
	switch contacts := company["contacts"].(type) {
	case map[string]any:
		if email := stringField(contacts, "email"); email != "" {
			values = append(values, email)
		}
	case []any:
		for i := 0; i+1 < len(contacts); i++ {
			if label, _ := contacts[i].(string); !strings.EqualFold(label, "email") {
				continue
			}
			if value, _ := contacts[i+1].(string); value != "" {
				values = append(values, value)
			}
		}
	}
	return values
}

// collectEmails normalizes every published address, including mailto links in
// the description, and drops duplicates and portal addresses.
func collectEmails(company map[string]any, descriptionHTML string) []string {
	out := make([]string, 0, 2)
	for _, raw := range emailFields(company) {
		if email, ok := normalizeEmail(raw); ok {
			out = appendUnique(out, email)
		}
	}
	if strings.Contains(strings.ToLower(descriptionHTML), "mailto:") {
		doc, err := goquery.NewDocumentFromReader(strings.NewReader(descriptionHTML))
		if err == nil {
			doc.Find("a[href]").Each(func(_ int, anchor *goquery.Selection) {
				href, _ := anchor.Attr("href")
				if email, ok := normalizeEmail(href); ok {
					out = appendUnique(out, email)
				}
			})
		}
	}
	return out
}

// collectLinks reads the payload's social object into kind/href/text items.
func collectLinks(company map[string]any) []map[string]string {
	social := socialFields(company)
	if len(social) == 0 {
		return nil
	}

	// Known labels first, then anything else in sorted order, so the record
	// stays byte-stable across runs.
	order := []string{"Facebook", "Twitter", "LinkedIn", "Instagram", "YouTube", "companyUrl"}
	rest := make([]string, 0, len(social))
	for label := range social {
		known := false
		for _, candidate := range order {
			if candidate == label {
				known = true
				break
			}
		}
		if !known {
			rest = append(rest, label)
		}
	}
	sort.Strings(rest)
	order = append(order, rest...)

	out := make([]map[string]string, 0, len(social))
	seen := make(map[string]bool)
	for _, label := range order {
		href := normalizeWebsite(social[label])
		if href == "" || seen[href] {
			continue
		}
		seen[href] = true
		kind := "social"
		if label == "companyUrl" {
			kind = "website"
		}
		out = append(out, map[string]string{"kind": kind, "href": href, "text": label})
	}
	return out
}

func detailLogo(rec *ingest.Record, company map[string]any) string {
	logo := stringField(company, "logo")
	if logo == "" {
		if attr := attributeOf(rec, "logo_url"); attr != nil {
			return attr.Value
		}
		return ""
	}
	return absoluteLogo(logo)
}

// absoluteLogo turns a published logo path into a fetchable URL.
func absoluteLogo(logo string) string {
	logo = strings.TrimSpace(logo)
	lower := strings.ToLower(logo)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return logo
	}
	if logo == "" {
		return ""
	}
	return logoBase + strings.TrimLeft(logo, "/")
}

func profileID(rec *ingest.Record, company map[string]any) string {
	if id := stringField(company, "listings_id"); id != "" {
		return id
	}
	return rec.SourceKey
}

// captureFlags records what the profile did not publish. A missing field is a
// flag, never an error.
func captureFlags(rec *ingest.Record, industry, logo string) []string {
	flags := make([]string, 0, 3)
	descriptionSource := ""
	if attr := attributeOf(rec, "description_source"); attr != nil {
		descriptionSource = attr.Value
	}
	if strings.TrimSpace(rec.Descriptions.Long) == "" {
		flags = append(flags, "missing_description")
	} else if descriptionSource == "job" {
		flags = append(flags, "description_from_job")
	}
	if strings.TrimSpace(industry) == "" {
		flags = append(flags, "industry_missing")
	} else if len(rec.Categories) == 0 {
		flags = append(flags, "industry_unmapped")
	}
	if logo == "" || strings.Contains(strings.ToLower(logo), "company_detail") {
		flags = append(flags, "placeholder_logo")
	}
	return flags
}

// readDescription returns the collapsed text and cleaned HTML of the profile
// description.
func readDescription(descriptionHTML string) (string, string) {
	descriptionHTML = strings.TrimSpace(descriptionHTML)
	if descriptionHTML == "" {
		return "", ""
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(descriptionHTML))
	if err != nil {
		return collapseWhitespace(descriptionHTML), descriptionHTML
	}
	return collapseWhitespace(doc.Text()), descriptionHTML
}

func appendUnique(values []string, value string) []string {
	for _, existing := range values {
		if strings.EqualFold(existing, value) {
			return values
		}
	}
	return append(values, value)
}

func phoneStrings(phones []ingest.Phone) []string {
	out := make([]string, 0, len(phones))
	for _, phone := range phones {
		out = append(out, phone.Number)
	}
	return out
}

func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
