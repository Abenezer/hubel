package etrade

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"hubel/server/internal/business"
	"hubel/server/internal/ingest"
)

var tinPattern = regexp.MustCompile(`^[0-9]{10}$`)

// activityCodePrefix strips the "(71113) " prefix the portal puts in front of
// most subgroup descriptions.
var activityCodePrefix = regexp.MustCompile(`^\(\s*[0-9]+\s*\)\s*`)

// Categories derived from etrade activities do not have a canonical Hubel
// sector yet, so every pair carries the same "other" sector.
const (
	activitySectorSlug  = "other"
	activitySectorLabel = "Other"
)

// esicDivisionLabels maps the ESIC major division (the first digit of an
// activity code) to its broad sector title. Division 10 uses a two-digit
// prefix.
var esicDivisionLabels = map[int]string{
	1:  "Agriculture, Hunting, Forestry & Fishing",
	2:  "Mining & Quarrying",
	3:  "Manufacturing",
	4:  "Electricity, Gas & Water Supply",
	5:  "Construction",
	6:  "Trade, Hotels & Restaurants, Import & Export",
	7:  "Transport, Storage & Communication",
	8:  "Finance, Insurance, Real Estate & Business Services",
	9:  "Community, Social & Personal Services",
	10: "NGOs, Foreign Representatives & Other",
}

// portalDateLayouts covers the English Gregorian forms: registration and
// summary dates are M/D/YYYY, while licence detail RenewedTo is ISO.
var portalDateLayouts = []string{
	"1/2/2006",
	"2006-01-02T15:04:05",
	"2006-01-02T15:04:05.999999999",
	time.RFC3339,
	"2006-01-02",
}

// LicenseRecord is the source-local licence shape carried in
// Record.Extras["licenses"] and written to business_licenses by the store.
type LicenseRecord struct {
	MainGUID          string
	LicenseNumber     string
	TradeName         string
	Status            int
	StatusDescription string
	Capital           *float64
	Region            string
	Zone              string
	Woreda            string
	Kebele            string
	HouseNo           string
	MobilePhone       string
	RegularPhone      string
	RenewedFrom       *time.Time
	RenewedTo         *time.Time
	CancellationDate  *time.Time
	ActivityGroups    []ActivityGroup
	DetailFetchedAt   *time.Time
}

// ManagerRecord is the public manager/owner shape carried in
// Record.Extras["managers"]. It never contains a photo or a phone.
type ManagerRecord struct {
	Position string
	Name     string
	NameEN   string
}

// BuildRecord maps one registration response plus its licence details into a
// shared ingest.Record. The shared publisher owns the canonical row; etrade
// only supplies the legal and contact fields it is authoritative for.
func BuildRecord(reg *Registration, details map[string]*LicenseDetail, legalTypes map[string]business.BusinessType, baseURLs ...string) (*ingest.Record, error) {
	if reg == nil {
		return nil, fmt.Errorf("%w: nil registration", ErrInvalidRecord)
	}

	name := strings.TrimSpace(reg.BusinessName)
	if name == "" {
		return nil, fmt.Errorf("%w: empty business name", ErrInvalidRecord)
	}
	tin := strings.TrimSpace(reg.Tin)
	if !tinPattern.MatchString(tin) {
		return nil, fmt.Errorf("%w: invalid TIN %q", ErrInvalidRecord, reg.Tin)
	}
	regNo := strings.TrimSpace(reg.RegNo)
	if regNo == "" {
		return nil, fmt.Errorf("%w: empty registration number", ErrInvalidRecord)
	}
	regDate, err := parsePortalDate(reg.RegDate)
	if err != nil {
		return nil, fmt.Errorf("%w: registration date %q: %v", ErrInvalidRecord, reg.RegDate, err)
	}

	now := time.Now().UTC()
	licenses := make([]LicenseRecord, 0, len(reg.Businesses))
	partial := false
	for _, summary := range reg.Businesses {
		lic := licenseFromSummary(summary)
		if lic.LicenseNumber == "" {
			partial = true
			continue
		}
		if detail, ok := details[lic.LicenseNumber]; ok && detail != nil {
			applyLicenseDetail(&lic, detail)
			detailAt := now
			lic.DetailFetchedAt = &detailAt
		} else {
			partial = true
		}
		licenses = append(licenses, lic)
	}

	primary := primaryLicense(licenses)
	var primaryDetail *LicenseDetail
	if primary != nil && primary.DetailFetchedAt != nil {
		primaryDetail = details[primary.LicenseNumber]
	}

	categories := categoriesFromLicenses(licenses)
	var legacy ingest.Category
	if len(categories) > 0 {
		legacy = categories[0]
	}

	phones := phonesFor(primary)
	address := addressFor(primary)
	managers := managersFor(reg, primaryDetail)

	businessType, knownType := legalTypes[strings.TrimSpace(reg.LegalCondtion)]
	if !knownType || businessType == "" {
		businessType = business.Other
	}

	flags := make([]string, 0, 8)
	if len(licenses) == 0 {
		flags = append(flags, "no_licenses")
	}
	if address.Street == "" && address.City == "" && address.Region == "" {
		flags = append(flags, "missing_address")
	}
	if len(phones) == 0 {
		flags = append(flags, "missing_phone")
	}
	if !knownType || businessType == business.Other {
		flags = append(flags, "unknown_legal_condition")
	}
	if partial {
		flags = append(flags, "partial_detail")
	}
	if suspiciousName(name) {
		flags = append(flags, "suspicious_name")
	}

	extras := map[string]any{
		"trade_name":         primaryTradeName(primary),
		"registered_name_am": strings.TrimSpace(reg.BusinessNameAmh),
		"registration_date":  regDate,
		"operational_status": aggregateStatus(licenses),
		"business_type":      string(businessType),
		"source_reg_no":      regNo,
		"licenses":           licenses,
		"managers":           managers,
		"data_source":        "etrade",
	}
	if reg.PaidUpCapital != nil {
		extras["paid_up_capital"] = *reg.PaidUpCapital
	}

	raw, err := rawPayload(reg, details)
	if err != nil {
		return nil, fmt.Errorf("%w: encode raw payload: %v", ErrInvalidRecord, err)
	}

	baseURL := ""
	if len(baseURLs) > 0 {
		baseURL = baseURLs[0]
	}
	return &ingest.Record{
		SourceKey:    regNo,
		Kind:         "registration",
		SourceURL:    RegistrationURLFor(baseURL, tin),
		TIN:          tin,
		Name:         name,
		Phones:       phones,
		Address:      address,
		Sector:       legacy.SectorLabel,
		Category:     legacy.CategoryLabel,
		SectorSlug:   legacy.SectorSlug,
		CategorySlug: legacy.CategorySlug,
		Categories:   categories,
		Extras:       extras,
		Flags:        flags,
		Raw:          raw,
	}, nil
}

// categoriesFromLicenses collects every activity group across all licences so a
// business with several licences is categorised by all of its activities.
func categoriesFromLicenses(licenses []LicenseRecord) []ingest.Category {
	groups := make([]ActivityGroup, 0, len(licenses))
	for _, license := range licenses {
		groups = append(groups, license.ActivityGroups...)
	}
	return categoriesFromActivityGroups(groups)
}

// categoriesFromActivityGroups turns subgroup descriptions into category pairs.
// Each activity contributes its own description and, when the code names an
// ESIC major division, the broad division title.
func categoriesFromActivityGroups(groups []ActivityGroup) []ingest.Category {
	categories := make([]ingest.Category, 0, len(groups)*2)
	seen := make(map[string]struct{}, len(groups)*2)

	add := func(label string, code int64) {
		label = strings.TrimSpace(label)
		if label == "" {
			return
		}
		slug := categorySlug(label, code)
		if slug == "" {
			return
		}
		key := activitySectorSlug + "\x00" + slug
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		categories = append(categories, ingest.Category{
			SectorLabel:   activitySectorLabel,
			SectorSlug:    activitySectorSlug,
			CategoryLabel: label,
			CategorySlug:  slug,
		})
	}

	for _, group := range groups {
		add(cleanActivityDescription(group.Description), group.Code)
		if division, ok := esicDivisionForCode(group.Code); ok {
			add(division, group.Code)
		}
	}
	return categories
}

// cleanActivityDescription trims a subgroup description and removes the leading
// "(code) " prefix when the portal includes it.
func cleanActivityDescription(description string) string {
	trimmed := strings.TrimSpace(description)
	return strings.TrimSpace(activityCodePrefix.ReplaceAllString(trimmed, ""))
}

// esicDivisionForCode returns the ESIC major-division title for an activity
// code. Five-digit codes starting with "10" are division 10; every other code
// uses its first digit.
func esicDivisionForCode(code int64) (string, bool) {
	if code <= 0 {
		return "", false
	}
	digits := strconv.FormatInt(code, 10)
	division := int(digits[0] - '0')
	if len(digits) == 5 && strings.HasPrefix(digits, "10") {
		division = 10
	}
	label, ok := esicDivisionLabels[division]
	return label, ok
}

// categorySlug slugifies a category label. Non-ASCII labels fall back to the
// activity code so the pair still has a stable key.
func categorySlug(label string, code int64) string {
	slug := slugifyCategory(label)
	if slug != "" {
		return slug
	}
	if code > 0 {
		return fmt.Sprintf("esic-%d", code)
	}
	return ""
}

func slugifyCategory(value string) string {
	var builder strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(value) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			builder.WriteRune(r)
			lastDash = false
		default:
			if builder.Len() > 0 && !lastDash {
				builder.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.TrimRight(builder.String(), "-")
}

func licenseFromSummary(summary LicenseSummary) LicenseRecord {
	lic := LicenseRecord{
		MainGUID:       strings.TrimSpace(summary.MainGuid),
		LicenseNumber:  strings.TrimSpace(summary.LicenceNumber),
		TradeName:      strings.TrimSpace(deref(summary.TradesName)),
		ActivityGroups: summary.SubGroups,
	}
	if t, err := parsePortalDate(summary.RenewedFrom); err == nil {
		lic.RenewedFrom = &t
	}
	if t, err := parsePortalDate(summary.RenewedTo); err == nil {
		lic.RenewedTo = &t
	}
	return lic
}

func applyLicenseDetail(lic *LicenseRecord, detail *LicenseDetail) {
	if tradeName := strings.TrimSpace(deref(detail.TradeName)); tradeName != "" {
		lic.TradeName = tradeName
	}
	lic.Status = detail.Status
	lic.StatusDescription = strings.TrimSpace(deref(detail.StatusDescription))
	lic.Capital = detail.Capital
	if detail.AddressInfo != nil {
		lic.Region = strings.TrimSpace(deref(detail.AddressInfo.Region))
		lic.Zone = strings.TrimSpace(deref(detail.AddressInfo.Zone))
		lic.Woreda = strings.TrimSpace(deref(detail.AddressInfo.Woreda))
		lic.Kebele = strings.TrimSpace(deref(detail.AddressInfo.Kebele))
		lic.HouseNo = strings.TrimSpace(deref(detail.AddressInfo.HouseNo))
		lic.MobilePhone = strings.TrimSpace(deref(detail.AddressInfo.MobilePhone))
		lic.RegularPhone = strings.TrimSpace(deref(detail.AddressInfo.RegularPhone))
	}
	if len(detail.SubGroups) > 0 {
		lic.ActivityGroups = detail.SubGroups
	}
	if t, err := parsePortalDate(detail.RenewedFrom); err == nil {
		lic.RenewedFrom = &t
	}
	if t, err := parsePortalDate(detail.RenewedTo); err == nil {
		lic.RenewedTo = &t
	}
	if t, err := parsePortalDate(deref(detail.CancellationDate)); err == nil {
		lic.CancellationDate = &t
	}
}

func primaryLicense(licenses []LicenseRecord) *LicenseRecord {
	var best *LicenseRecord
	for i := range licenses {
		if best == nil || betterLicense(licenses[i], *best) {
			best = &licenses[i]
		}
	}
	return best
}

func betterLicense(candidate, current LicenseRecord) bool {
	candidateActive := isActiveLicense(candidate)
	currentActive := isActiveLicense(current)
	if candidateActive != currentActive {
		return candidateActive
	}
	return renewedAfter(candidate, current)
}

func isActiveLicense(lic LicenseRecord) bool {
	return lic.Status == 1 && lic.CancellationDate == nil
}

func renewedAfter(a, b LicenseRecord) bool {
	if a.RenewedTo == nil {
		return false
	}
	if b.RenewedTo == nil {
		return true
	}
	return a.RenewedTo.After(*b.RenewedTo)
}

func aggregateStatus(licenses []LicenseRecord) string {
	if len(licenses) == 0 {
		return "unknown"
	}

	anyActive := false
	anyKnown := false
	allCancelled := true
	for _, lic := range licenses {
		if lic.DetailFetchedAt == nil {
			// A summary alone does not state the licence status.
			allCancelled = false
			continue
		}
		anyKnown = true
		if lic.CancellationDate == nil {
			allCancelled = false
			if lic.Status == 1 {
				anyActive = true
			}
		}
	}

	switch {
	case anyActive:
		return "active"
	case anyKnown && allCancelled:
		return "closed"
	case anyKnown:
		return "inactive"
	default:
		return "unknown"
	}
}

func phonesFor(primary *LicenseRecord) []ingest.Phone {
	if primary == nil {
		return nil
	}

	seen := make(map[string]bool, 2)
	phones := make([]ingest.Phone, 0, 2)
	add := func(kind, number string) {
		number = strings.TrimSpace(number)
		if number == "" || seen[number] {
			return
		}
		seen[number] = true
		phones = append(phones, ingest.Phone{Kind: kind, Number: number})
	}
	add("mobile", primary.MobilePhone)
	add("office", primary.RegularPhone)
	return phones
}

func addressFor(primary *LicenseRecord) ingest.Address {
	if primary == nil {
		return ingest.Address{}
	}
	street := joinNonEmpty(", ", primary.HouseNo, primary.Kebele, primary.Woreda)
	city := firstNonEmpty(primary.Zone, primary.Region)
	region := strings.TrimSpace(primary.Region)
	if street == "" && city == "" && region == "" {
		// No address parts at all: do not invent "Ethiopia". The empty value
		// keeps missing_address true and cannot overwrite a real address.
		return ingest.Address{}
	}
	return ingest.Address{Street: street, City: city, Region: region, Country: "Ethiopia"}
}

func primaryTradeName(primary *LicenseRecord) string {
	if primary == nil {
		return ""
	}
	return strings.TrimSpace(primary.TradeName)
}

func managersFor(reg *Registration, primaryDetail *LicenseDetail) []ManagerRecord {
	associates := reg.AssociateShortInfos
	if primaryDetail != nil && len(primaryDetail.AssociateShortInfos) > 0 {
		associates = primaryDetail.AssociateShortInfos
	}

	managers := make([]ManagerRecord, 0, len(associates))
	for _, associate := range associates {
		manager := ManagerRecord{
			Position: strings.TrimSpace(deref(associate.Position)),
			Name:     strings.TrimSpace(deref(associate.ManagerName)),
			NameEN:   strings.TrimSpace(deref(associate.ManagerNameEng)),
		}
		if manager.Name == "" && manager.NameEN == "" {
			continue
		}
		managers = append(managers, manager)
	}
	return managers
}

// StripPhotos returns canonical JSON for v with every Photo key removed at any
// depth. Both raw payloads go through it before persistence.
func StripPhotos(v any) ([]byte, error) {
	normalized, err := stripPhotos(v)
	if err != nil {
		return nil, err
	}
	return json.Marshal(normalized)
}

func rawPayload(reg *Registration, details map[string]*LicenseDetail) (map[string]any, error) {
	registration, err := strippedMap(reg)
	if err != nil {
		return nil, err
	}
	raw := map[string]any{"registration": registration}

	if len(details) == 0 {
		return raw, nil
	}
	encoded := make(map[string]any, len(details))
	for number, detail := range details {
		if detail == nil {
			continue
		}
		stripped, err := strippedMap(detail)
		if err != nil {
			return nil, err
		}
		encoded[number] = stripped
	}
	raw["license_details"] = encoded
	return raw, nil
}

func strippedMap(v any) (map[string]any, error) {
	normalized, err := stripPhotos(v)
	if err != nil {
		return nil, err
	}
	asMap, ok := normalized.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("payload is not an object")
	}
	return asMap, nil
}

func stripPhotos(v any) (any, error) {
	encoded, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return nil, err
	}
	return removePhotoKeys(decoded), nil
}

func removePhotoKeys(v any) any {
	switch value := v.(type) {
	case map[string]any:
		for key := range value {
			if strings.EqualFold(key, "photo") {
				delete(value, key)
				continue
			}
			value[key] = removePhotoKeys(value[key])
		}
		return value
	case []any:
		for i := range value {
			value[i] = removePhotoKeys(value[i])
		}
		return value
	default:
		return v
	}
}

func parsePortalDate(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, fmt.Errorf("empty date")
	}
	for _, layout := range portalDateLayouts {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized date")
}

// suspiciousName flags keyboard/test data such as "FVFVB VFGV FVDVGF": ASCII
// tokens with no vowels. Amharic names are not ASCII and are never flagged.
func suspiciousName(name string) bool {
	seenToken := false
	for _, token := range strings.Fields(name) {
		letters, vowels := 0, 0
		for _, r := range token {
			switch {
			case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
				letters++
				if strings.ContainsRune("aeiouAEIOU", r) {
					vowels++
				}
			}
		}
		if letters < 3 {
			continue
		}
		seenToken = true
		if vowels > 0 {
			return false
		}
	}
	return seenToken
}

func joinNonEmpty(sep string, values ...string) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return strings.Join(parts, sep)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
