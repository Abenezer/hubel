package publish

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"hubel/server/internal/database"
	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/identity"
)

// fieldAuthority is design §10.6. Lower index wins; a source missing from a
// field's list has no authority over it at all (directory TINs, for example).
var fieldAuthority = map[string][]string{
	"tin":                {"owner", "etrade"},
	"registered_name":    {"etrade", "owner", "manual", "reporterjobs", "ethiojobs", "addisbiz", "ethyp", "hulunem", "shegergebeta"},
	"trade_name":         {"owner", "reporterjobs", "ethiojobs", "addisbiz", "etrade", "manual", "ethyp", "hulunem", "shegergebeta"},
	"registration_date":  {"etrade", "owner", "manual"},
	"operational_status": {"etrade", "owner", "manual"},
	"address":            {"owner", "etrade", "manual", "reporterjobs", "addisbiz", "ethyp", "hulunem", "shegergebeta"},
	"website":            {"owner", "addisbiz", "etrade", "manual", "reporterjobs", "ethiojobs", "ethyp", "hulunem", "shegergebeta"},
	"business_type":      {"etrade", "owner", "manual", "addisbiz"},
	"registered_name_am": {"etrade", "owner", "manual"},
	"source_reg_no":      {"etrade", "owner", "manual"},
	"paid_up_capital":    {"etrade", "owner", "manual"},
	"contact_email":      {"owner", "manual", "reporterjobs", "ethiojobs"},
}

type provenanceInfo struct {
	source   string
	recordID pgtype.Int8
}

type fieldCandidate struct {
	field  string
	value  string
	assign string
}

// applyFields is the only place that writes canonical business fields. It
// compares each value the record provides against the current value and its
// provenance source, applies the §10.6 authority matrix, and records every
// disagreement in business_conflicts. Owner provenance always wins, whatever
// the matrix says. It returns the number of conflicts written.
//
// freshRow means the caller just inserted a skeleton row owned by this
// transaction. Its non-null placeholders are not authoritative values, so the
// record's provided fields are written directly without conflict comparison
// and without attributing any placeholder the record did not supply.
func (p *Publisher) applyFields(ctx context.Context, tx pgx.Tx, businessID uuid.UUID, rec *ingest.Record, recordID int64, freshRow bool) (int, error) {
	current, err := loadCurrentFields(ctx, tx, businessID)
	if err != nil {
		return 0, err
	}
	provenance, err := loadProvenance(ctx, tx, businessID)
	if err != nil {
		return 0, err
	}

	q := p.queries.WithTx(tx)
	record := pgtype.Int8{Int64: recordID, Valid: recordID != 0}
	candidateRecord := record
	conflicts := 0

	for _, candidate := range p.fieldCandidates(rec) {
		value := strings.TrimSpace(candidate.value)
		if value == "" {
			continue
		}
		list := fieldAuthority[candidate.field]
		candidatePos, ok := authorityPosition(candidate.field, p.cfg.Source)
		if !ok {
			// This source may not write this field (a directory never sets a
			// TIN, for example).
			continue
		}

		if freshRow {
			if err := p.applyFieldValue(ctx, q, tx, businessID, candidate, recordID, value); err != nil {
				return 0, err
			}
			continue
		}

		currentValue, hasValue := current[candidate.field]
		hasValue = hasValue && strings.TrimSpace(currentValue) != ""
		prov, hasProv := provenance[candidate.field]

		// A value that predates any provenance row is unattributed: agreeing
		// with it neither changes the value nor lets a newcomer claim it.
		if hasValue && !hasProv && sameFieldValue(candidate.field, currentValue, value) {
			continue
		}

		if hasProv && prov.source == "owner" {
			if hasValue && !sameFieldValue(candidate.field, currentValue, value) {
				if err := writeConflict(ctx, tx, businessID, candidate.field,
					value, p.cfg.Source, candidateRecord, currentValue, "owner", "owner_override"); err != nil {
					return 0, err
				}
				conflicts++
			}
			continue
		}

		// Placeholders are not evidence. A registry row with no licences says
		// "unknown", and an unmapped legal code says "other"; neither may
		// replace a concrete value another source established.
		if isPlaceholderValue(candidate.field, value) && hasValue && !sameFieldValue(candidate.field, currentValue, value) {
			continue
		}

		// A source configured for self-refresh may replace its own value. A
		// corrected mapper or a changed legal status is not a cross-source
		// disagreement. Sources without the flag keep the equal-rank review.
		if p.cfg.RefreshOwnFields && hasProv && prov.source == p.cfg.Source {
			if !sameFieldValue(candidate.field, currentValue, value) {
				if err := p.applyFieldValue(ctx, q, tx, businessID, candidate, recordID, value); err != nil {
					return 0, err
				}
			}
			continue
		}

		// Nothing is there yet: the first strong-enough writer seeds the field.
		if !hasValue {
			if err := p.applyFieldValue(ctx, q, tx, businessID, candidate, recordID, value); err != nil {
				return 0, err
			}
			continue
		}

		currentSource := "manual"
		if hasProv {
			currentSource = prov.source
		}
		currentPos, ok := authorityPosition(candidate.field, currentSource)
		if !ok {
			currentPos = len(list)
		}

		switch {
		case candidatePos < currentPos:
			if !sameFieldValue(candidate.field, currentValue, value) {
				if err := writeConflict(ctx, tx, businessID, candidate.field,
					currentValue, currentSource, prov.recordID, value, p.cfg.Source, "trust_rank"); err != nil {
					return 0, err
				}
				conflicts++
			}
			if err := p.applyFieldValue(ctx, q, tx, businessID, candidate, recordID, value); err != nil {
				return 0, err
			}

		case candidatePos > currentPos:
			if !sameFieldValue(candidate.field, currentValue, value) {
				if err := writeConflict(ctx, tx, businessID, candidate.field,
					value, p.cfg.Source, candidateRecord, currentValue, currentSource, "trust_rank"); err != nil {
					return 0, err
				}
				conflicts++
			}
			// The stronger current value stays.

		default:
			if !sameFieldValue(candidate.field, currentValue, value) {
				if err := writeConflict(ctx, tx, businessID, candidate.field,
					value, p.cfg.Source, candidateRecord, currentValue, currentSource, ""); err != nil {
					return 0, err
				}
				conflicts++
			}
			// Equal rank keeps the current value and queues review.
		}
	}

	return conflicts, nil
}

// fieldCandidates maps a record to the explicit canonical values it claims.
// AddisBiz only ever claims display names and contact data; etrade adds the
// legal fields from its Extras payload.
func (p *Publisher) fieldCandidates(rec *ingest.Record) []fieldCandidate {
	name := strings.TrimSpace(rec.Name)
	out := []fieldCandidate{
		{field: "registered_name", value: name, assign: "registered_name = $2"},
		{field: "address", value: joinAddress(rec.Address), assign: "address = $2"},
	}
	if website := validWebsite(rec.Website); website != "" {
		out = append(out, fieldCandidate{field: "website", value: website, assign: "website = $2"})
	}
	if email := firstCanonicalEmail(rec.Emails); email != "" {
		out = append(out, fieldCandidate{
			field:  "contact_email",
			value:  email,
			assign: "contact_email = NULLIF($2, '')",
		})
	}

	if p.cfg.Directory {
		// Design §10.8: the published name is a display name, never a legal
		// claim, and directory data sets no TIN, legal form, or date.
		out = append(out, fieldCandidate{
			field:  "trade_name",
			value:  name,
			assign: "trade_name = NULLIF($2, '')",
		})
		return out
	}

	if tradeName := extraString(rec.Extras, "trade_name"); tradeName != "" {
		out = append(out, fieldCandidate{
			field:  "trade_name",
			value:  tradeName,
			assign: "trade_name = NULLIF($2, '')",
		})
	}
	if tin := strings.TrimSpace(rec.TIN); tin != "" {
		out = append(out, fieldCandidate{
			field:  "tin",
			value:  tin,
			assign: "tin = NULLIF($2, '')",
		})
	}
	if status := extraString(rec.Extras, "operational_status"); validOperationalStatuses[status] {
		out = append(out, fieldCandidate{
			field:  "operational_status",
			value:  status,
			assign: "operational_status = $2",
		})
	}
	if businessType := extraString(rec.Extras, "business_type"); validBusinessTypes[businessType] {
		out = append(out, fieldCandidate{
			field:  "business_type",
			value:  businessType,
			assign: "business_type = $2",
		})
	}
	if registered := extraDate(rec.Extras, "registration_date"); registered.Valid {
		out = append(out, fieldCandidate{
			field:  "registration_date",
			value:  registered.Time.Format("2006-01-02"),
			assign: "registration_date = NULLIF($2, '')::date",
		})
	}
	if nameAm := extraString(rec.Extras, "registered_name_am"); nameAm != "" {
		out = append(out, fieldCandidate{
			field:  "registered_name_am",
			value:  nameAm,
			assign: "registered_name_am = NULLIF($2, '')",
		})
	}
	if regNo := extraString(rec.Extras, "source_reg_no"); regNo != "" {
		out = append(out, fieldCandidate{
			field:  "source_reg_no",
			value:  regNo,
			assign: "source_reg_no = NULLIF($2, '')",
		})
	}
	if capital, ok := extraDecimal(rec.Extras, "paid_up_capital"); ok {
		out = append(out, fieldCandidate{
			field:  "paid_up_capital",
			value:  capital,
			assign: "paid_up_capital = NULLIF($2, '')::numeric",
		})
	}
	return out
}

// applyFieldValue writes one value and records its provenance. A registered
// name change also refreshes the derived normalized_name used for blocking.
func (p *Publisher) applyFieldValue(ctx context.Context, q *database.Queries, tx pgx.Tx, businessID uuid.UUID, candidate fieldCandidate, recordID int64, value string) error {
	if _, err := tx.Exec(ctx,
		`UPDATE businesses SET `+candidate.assign+` WHERE id = $1`,
		toPgUUID(businessID), value); err != nil {
		return fmt.Errorf("publish: apply field %q to %s: %w", candidate.field, businessID, err)
	}

	record := pgtype.Int8{Int64: recordID, Valid: recordID != 0}
	if err := p.store.upsertProvenanceFor(ctx, q, businessID, candidate.field, p.cfg.Source, record, value); err != nil {
		return err
	}

	if candidate.field != "registered_name" {
		return nil
	}

	normalized := identity.NormalizeName(value)
	if _, err := tx.Exec(ctx,
		`UPDATE businesses SET normalized_name = NULLIF($2, '') WHERE id = $1`,
		toPgUUID(businessID), normalized); err != nil {
		return fmt.Errorf("publish: apply normalized name to %s: %w", businessID, err)
	}
	return p.store.upsertProvenanceFor(ctx, q, businessID, "normalized_name", p.cfg.Source, record, normalized)
}

func authorityPosition(field, source string) (int, bool) {
	for i, candidate := range fieldAuthority[field] {
		if candidate == source {
			return i, true
		}
	}
	return 0, false
}

func loadCurrentFields(ctx context.Context, tx pgx.Tx, businessID uuid.UUID) (map[string]string, error) {
	var tin, registeredName, tradeName, businessType, operationalStatus string
	var registrationDate, address, website, contactEmail, registeredNameAm, sourceRegNo, paidUpCapital string

	err := tx.QueryRow(ctx, `
		SELECT COALESCE(tin::text, ''),
		       registered_name,
		       COALESCE(trade_name, ''),
		       business_type,
		       operational_status,
		       COALESCE(registration_date::text, ''),
		       address,
		       COALESCE(website, ''),
		       COALESCE(contact_email, ''),
		       COALESCE(registered_name_am, ''),
		       COALESCE(source_reg_no, ''),
		       COALESCE(paid_up_capital::text, '')
		FROM businesses
		WHERE id = $1`, toPgUUID(businessID)).Scan(
		&tin, &registeredName, &tradeName, &businessType, &operationalStatus,
		&registrationDate, &address, &website, &contactEmail, &registeredNameAm, &sourceRegNo, &paidUpCapital)
	if err != nil {
		return nil, fmt.Errorf("publish: read business fields for %s: %w", businessID, err)
	}

	return map[string]string{
		"tin":                tin,
		"registered_name":    registeredName,
		"trade_name":         tradeName,
		"business_type":      businessType,
		"operational_status": operationalStatus,
		"registration_date":  registrationDate,
		"address":            address,
		"website":            website,
		"contact_email":      contactEmail,
		"registered_name_am": registeredNameAm,
		"source_reg_no":      sourceRegNo,
		"paid_up_capital":    paidUpCapital,
	}, nil
}

func loadProvenance(ctx context.Context, tx pgx.Tx, businessID uuid.UUID) (map[string]provenanceInfo, error) {
	rows, err := tx.Query(ctx, `
		SELECT field, source, source_record_id
		FROM business_field_provenance
		WHERE business_id = $1`, toPgUUID(businessID))
	if err != nil {
		return nil, fmt.Errorf("publish: read provenance for %s: %w", businessID, err)
	}
	defer rows.Close()

	out := make(map[string]provenanceInfo)
	for rows.Next() {
		var field, source string
		var recordID pgtype.Int8
		if err := rows.Scan(&field, &source, &recordID); err != nil {
			return nil, fmt.Errorf("publish: scan provenance for %s: %w", businessID, err)
		}
		out[field] = provenanceInfo{source: source, recordID: recordID}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("publish: read provenance for %s: %w", businessID, err)
	}
	return out, nil
}

// clearWithdrawnWebsite removes a website this source previously owned when a
// later payload no longer carries one. A website owned by another source is
// left alone: only the source that set a field may withdraw it.
func (p *Publisher) clearWithdrawnWebsite(ctx context.Context, tx pgx.Tx, businessID uuid.UUID, rec *ingest.Record) error {
	if validWebsite(rec.Website) != "" {
		return nil
	}

	q := p.queries.WithTx(tx)
	source, err := q.GetFieldProvenanceSource(ctx, database.GetFieldProvenanceSourceParams{
		BusinessID: toPgUUID(businessID),
		Field:      "website",
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("publish: read website provenance for %s: %w", businessID, err)
	}
	if source != p.cfg.Source {
		return nil
	}

	if err := q.ClearBusinessWebsite(ctx, toPgUUID(businessID)); err != nil {
		return fmt.Errorf("publish: clear withdrawn website for %s: %w", businessID, err)
	}
	if err := q.DeleteFieldProvenance(ctx, database.DeleteFieldProvenanceParams{
		BusinessID: toPgUUID(businessID),
		Field:      "website",
	}); err != nil {
		return fmt.Errorf("publish: clear website provenance for %s: %w", businessID, err)
	}
	return nil
}

// refreshQualityFlags derives the gap flags from the committed business state
// after every publish. Unrelated flags are preserved, record flags are merged
// in, and each derived flag is present only while its gap is real: a directory
// row enriched with a TIN loses missing_tin, and a row linked by etrade loses
// unverified_directory.
func (p *Publisher) refreshQualityFlags(ctx context.Context, tx pgx.Tx, businessID uuid.UUID, rec *ingest.Record) error {
	q := p.queries.WithTx(tx)
	state, err := q.GetBusinessQualityState(ctx, toPgUUID(businessID))
	if err != nil {
		return fmt.Errorf("publish: read quality state for %s: %w", businessID, err)
	}

	flags := make(map[string]any)
	if len(state.QualityFlags) > 0 {
		if err := json.Unmarshal(state.QualityFlags, &flags); err != nil {
			return fmt.Errorf("publish: decode quality flags for %s: %w", businessID, err)
		}
	}
	if flags == nil {
		flags = make(map[string]any)
	}
	for _, flag := range rec.Flags {
		if flag = strings.TrimSpace(flag); flag != "" {
			flags[flag] = true
		}
	}

	phones, err := q.CountBusinessPhones(ctx, toPgUUID(businessID))
	if err != nil {
		return fmt.Errorf("publish: count phones for %s: %w", businessID, err)
	}
	hasEtrade, err := q.HasBusinessSource(ctx, database.HasBusinessSourceParams{
		BusinessID: toPgUUID(businessID),
		Source:     "etrade",
	})
	if err != nil {
		return fmt.Errorf("publish: read etrade link for %s: %w", businessID, err)
	}

	setQualityFlag(flags, "missing_tin", !state.Tin.Valid || strings.TrimSpace(state.Tin.String) == "")
	setQualityFlag(flags, "missing_phone", phones == 0)
	setQualityFlag(flags, "missing_address", strings.TrimSpace(state.Address) == "")
	setQualityFlag(flags, "missing_website", strings.TrimSpace(state.Website) == "")
	setQualityFlag(flags, "missing_email", strings.TrimSpace(state.ContactEmail) == "")
	setQualityFlag(flags, "unverified_directory", isDirectoryDataSource(state.DataSource) && !hasEtrade)

	payload, err := json.Marshal(flags)
	if err != nil {
		return fmt.Errorf("publish: encode quality flags for %s: %w", businessID, err)
	}
	if err := q.UpdateBusinessQualityFlags(ctx, database.UpdateBusinessQualityFlagsParams{
		ID:           toPgUUID(businessID),
		QualityFlags: payload,
	}); err != nil {
		return fmt.Errorf("publish: update quality flags for %s: %w", businessID, err)
	}
	return nil
}

func setQualityFlag(flags map[string]any, name string, present bool) {
	if present {
		flags[name] = true
		return
	}
	delete(flags, name)
}

// isDirectoryDataSource reports whether a business's origin is a directory row
// rather than an owner, manual, or government record. Such rows are unverified
// until eTrade links them.
// isDirectoryDataSource reports whether a business's origin is a directory row.
// This is the last source-name list outside the registry; moving it to
// source_registry.kind is a separate change.
func isDirectoryDataSource(source string) bool {
	return source == "addisbiz" || source == "reporterjobs" || source == "ethiojobs" || source == "ethyp" || source == "hulunem" || source == "shegergebeta"
}

func writeConflict(ctx context.Context, tx pgx.Tx, businessID uuid.UUID, field, candidateValue, candidateSource string, candidateRecord pgtype.Int8, chosenValue, chosenSource, rule string) error {
	candidateJSON, err := json.Marshal(candidateValue)
	if err != nil {
		return fmt.Errorf("publish: encode candidate value for %q: %w", field, err)
	}
	chosenJSON, err := json.Marshal(chosenValue)
	if err != nil {
		return fmt.Errorf("publish: encode chosen value for %q: %w", field, err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO business_conflicts (
			business_id, field, candidate_value, candidate_source, candidate_record_id,
			chosen_value, chosen_source, rule, status, created_at
		) VALUES ($1, $2, $3::jsonb, $4, $5, $6::jsonb, $7, NULLIF($8, ''), 'open', now())`,
		toPgUUID(businessID), field, candidateJSON, candidateSource, candidateRecord,
		chosenJSON, chosenSource, rule); err != nil {
		return fmt.Errorf("publish: write conflict for field %q: %w", field, err)
	}
	return nil
}

// firstCanonicalEmail returns the first published address that is valid and
// is neither a known placeholder nor the portal's own support domain. Portal
// and example addresses stay in the record's attribute list but never become
// the canonical contact.
func firstCanonicalEmail(emails []string) string {
	for _, raw := range emails {
		email, ok := ingest.NormalizeEmail(raw)
		if !ok || ingest.IsPlaceholderEmail(email) || isPortalEmail(email) {
			continue
		}
		return email
	}
	return ""
}

// isPortalEmail reports whether an address belongs to a portal rather than the
// company. The global header is out of extraction scope, but a description can
// paste the support address, and a profile can republish the portal's own.
func isPortalEmail(email string) bool {
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return false
	}
	domain := strings.ToLower(email[at+1:])
	for _, portal := range []string{"ethiopianreporterjobs.com", "ethiojobs.net"} {
		if domain == portal || strings.HasSuffix(domain, "."+portal) {
			return true
		}
	}
	return false
}

func isPlaceholderValue(field, value string) bool {
	switch field {
	case "operational_status":
		return value == "unknown"
	case "business_type":
		return value == "other"
	default:
		return false
	}
}

func sameFieldValue(field, a, b string) bool {
	if field == "paid_up_capital" {
		af, aerr := strconv.ParseFloat(strings.TrimSpace(a), 64)
		bf, berr := strconv.ParseFloat(strings.TrimSpace(b), 64)
		if aerr == nil && berr == nil {
			return af == bf
		}
	}
	return strings.TrimSpace(a) == strings.TrimSpace(b)
}

func extraDecimal(extras map[string]any, key string) (string, bool) {
	if extras == nil {
		return "", false
	}
	switch value := extras[key].(type) {
	case float64:
		return strconv.FormatFloat(value, 'f', 2, 64), true
	case float32:
		return strconv.FormatFloat(float64(value), 'f', 2, 64), true
	case int:
		return strconv.FormatFloat(float64(value), 'f', 2, 64), true
	case int64:
		return strconv.FormatFloat(float64(value), 'f', 2, 64), true
	case json.Number:
		parsed, err := value.Float64()
		if err != nil {
			return "", false
		}
		return strconv.FormatFloat(parsed, 'f', 2, 64), true
	case string:
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			return "", false
		}
		parsed, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			return "", false
		}
		return strconv.FormatFloat(parsed, 'f', 2, 64), true
	default:
		return "", false
	}
}
