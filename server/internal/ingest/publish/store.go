package publish

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"hubel/server/internal/database"
	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/identity"
)

// maxPhoneNumberLength is businesses.contact_phone's VARCHAR width. Phones
// longer than this are skipped rather than truncated or allowed to abort the
// whole publish transaction.
const maxPhoneNumberLength = 50

// store holds the small persistence helpers the publisher composes. Keeping
// them separate from the decision code makes the transaction boundary explicit:
// every method takes the caller's *database.Queries, which is already bound to
// the caller's pgx.Tx.
type store struct {
	source    string
	directory bool
}

func (s store) saveSourceRecord(ctx context.Context, q *database.Queries, rec *ingest.Record, payload []byte, payloadHash string, businessID pgtype.UUID, status string) (int64, error) {
	tin := strings.TrimSpace(rec.TIN)
	if s.directory {
		// Directory data never sets a TIN, not even on the source record.
		tin = ""
	}

	row, err := q.UpsertSourceRecord(ctx, database.UpsertSourceRecordParams{
		Source:        s.source,
		Kind:          rec.Kind,
		ExternalKey:   rec.SourceKey,
		Tin:           tin,
		BusinessID:    businessID,
		SourceUrl:     rec.SourceURL,
		Payload:       payload,
		PayloadHash:   payloadHash,
		PublishStatus: status,
	})
	if err != nil {
		return 0, fmt.Errorf("publish: save source record %s/%s: %w", s.source, rec.SourceKey, err)
	}
	return row.ID, nil
}

func (s store) getSourceRecord(ctx context.Context, q *database.Queries, rec *ingest.Record) (database.GetSourceRecordRow, bool, error) {
	row, err := q.GetSourceRecord(ctx, database.GetSourceRecordParams{
		Source:      s.source,
		Kind:        rec.Kind,
		ExternalKey: rec.SourceKey,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return database.GetSourceRecordRow{}, false, nil
		}
		return database.GetSourceRecordRow{}, false, fmt.Errorf("publish: read source record %s/%s: %w", s.source, rec.SourceKey, err)
	}
	return row, true, nil
}

func (s store) touchSourceRecord(ctx context.Context, q *database.Queries, rec *ingest.Record) error {
	err := q.TouchSourceRecord(ctx, database.TouchSourceRecordParams{
		Source:      s.source,
		Kind:        rec.Kind,
		ExternalKey: rec.SourceKey,
	})
	if err != nil {
		return fmt.Errorf("publish: touch source record %s/%s: %w", s.source, rec.SourceKey, err)
	}
	return nil
}

// lockLiveBusiness locks the row and follows merge redirects so a publisher
// never attaches new work to a merged-away business. Task 7 owns the merge
// procedure itself; following an existing redirect is the safe read here.
func (s store) lockLiveBusiness(ctx context.Context, q *database.Queries, id uuid.UUID) (database.LockBusinessRow, error) {
	for hop := 0; hop < 5; hop++ {
		row, err := q.LockBusiness(ctx, toPgUUID(id))
		if err != nil {
			return database.LockBusinessRow{}, fmt.Errorf("publish: lock business %s: %w", id, err)
		}
		if !row.MergedInto.Valid {
			return row, nil
		}
		next := fromPgUUID(row.MergedInto)
		if next == id {
			return row, nil
		}
		id = next
	}
	return database.LockBusinessRow{}, fmt.Errorf("publish: merge chain too deep starting at business %s", id)
}

func (s store) findBusinessByTIN(ctx context.Context, q *database.Queries, tin string) (database.FindBusinessByTINRow, error) {
	return q.FindBusinessByTIN(ctx, pgtype.Text{String: tin, Valid: true})
}

func (s store) findDeletedBusinessByTIN(ctx context.Context, q *database.Queries, tin string) (database.FindDeletedBusinessByTINRow, error) {
	return q.FindDeletedBusinessByTIN(ctx, pgtype.Text{String: tin, Valid: true})
}

func (s store) findBusinessBySourceTIN(ctx context.Context, q *database.Queries, tin string) (database.FindBusinessBySourceTINRow, error) {
	return q.FindBusinessBySourceTIN(ctx, tin)
}

// insertBusinessSeed creates the row that authority will populate. The three
// non-null business columns carry the directory-safe defaults from §10.8;
// every authoritative value is written by applyFields afterwards.
func (s store) insertBusinessSeed(ctx context.Context, q *database.Queries, dataSource string, qualityFlags []byte) (uuid.UUID, error) {
	id, err := q.InsertIngestedBusiness(ctx, database.InsertIngestedBusinessParams{
		Tin:               "",
		RegisteredName:    "",
		TradeName:         "",
		BusinessType:      "other",
		OperationalStatus: "unknown",
		RegistrationDate:  pgtype.Date{},
		Address:           "",
		ContactPhone:      "",
		Website:           "",
		DataSource:        dataSource,
		QualityFlags:      qualityFlags,
		NormalizedName:    pgtype.Text{},
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("publish: insert business: %w", err)
	}
	return fromPgUUID(id), nil
}

// writeSeedProvenance records the origin metadata the skeleton row supplied.
// seedDirectoryDefaults is set only for AddisBiz, whose §10.8 mapping authors
// `business_type='other'` and `operational_status='unknown'` as directory
// values. Etrade placeholders stay unattributed, so a later republish can apply
// the real values without hitting an equal-rank dead end.
func (s store) writeSeedProvenance(ctx context.Context, tx pgx.Tx, businessID uuid.UUID, recordID int64, source string, qualityFlags []byte, seedDirectoryDefaults bool) error {
	values := map[string]any{
		"data_source":   source,
		"quality_flags": json.RawMessage(qualityFlags),
	}
	if seedDirectoryDefaults {
		values["business_type"] = "other"
		values["operational_status"] = "unknown"
	}
	for field, value := range values {
		hash, err := canonicalHash(value)
		if err != nil {
			return fmt.Errorf("publish: hash seed provenance for field %q: %w", field, err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO business_field_provenance (
				business_id, field, source, source_record_id, value_hash, chosen_at
			) VALUES ($1, $2, $3, $4, $5, now())
			ON CONFLICT (business_id, field) DO NOTHING`,
			toPgUUID(businessID), field, source, recordID, hash); err != nil {
			return fmt.Errorf("publish: write seed provenance for field %q: %w", field, err)
		}
	}
	return nil
}

func (s store) upsertBusinessSource(ctx context.Context, q *database.Queries, businessID uuid.UUID, rank int, method string, confidence float64) error {
	err := q.UpsertBusinessSource(ctx, database.UpsertBusinessSourceParams{
		BusinessID: toPgUUID(businessID),
		Source:     s.source,
		TrustRank:  int32(rank),
		LinkMethod: method,
		Confidence: confidence,
	})
	if err != nil {
		return fmt.Errorf("publish: upsert business source %s for %s: %w", s.source, businessID, err)
	}
	return nil
}

// replacePhones deletes only this source's rows, inserts the record's phones,
// and recomputes the single primary phone across every source. Whenever it
// writes businesses.contact_phone it records provenance for that field using
// the primary phone's owning source; a source that does not own the primary
// phone has no source record to point at, so source_record_id is NULL.
//
// A legacy contact_phone with no business_phones row is preserved before the
// source delete, so a directory refresh can never erase the only copy of a
// manual or owner number. When the recomputed display number differs from that
// preserved value, the loss is recorded as an open legacy_phone conflict.
func (s store) replacePhones(ctx context.Context, q *database.Queries, tx pgx.Tx, businessID uuid.UUID, sourceRecordID int64, phones []ingest.Phone) error {
	legacyPhone, legacySource, err := s.preserveLegacyContactPhone(ctx, q, businessID)
	if err != nil {
		return err
	}

	if err := q.DeleteBusinessPhonesBySource(ctx, database.DeleteBusinessPhonesBySourceParams{
		BusinessID: toPgUUID(businessID),
		Source:     s.source,
	}); err != nil {
		return fmt.Errorf("publish: delete phones for %s: %w", businessID, err)
	}

	seen := make(map[string]bool, len(phones))
	for _, phone := range phones {
		e164, last9 := identity.NormalizePhone(phone.Number)
		normalized := e164
		if normalized == "" {
			normalized = last9
		}
		if normalized == "" {
			// Truncated or non-numeric listings never enter business_phones.
			continue
		}

		number := strings.TrimSpace(phone.Number)
		if number == "" {
			number = normalized
		}
		if utf8.RuneCountInString(number) > maxPhoneNumberLength {
			// A joined or malformed value that cannot fit contact_phone must
			// not abort the publish; keep the remaining complete phones.
			log.Printf("publish: skip over-long phone for business %s (%d chars)", businessID, utf8.RuneCountInString(number))
			continue
		}

		kind := phoneKind(phone.Kind)
		key := kind + "\x00" + normalized
		if seen[key] {
			continue
		}
		seen[key] = true

		if err := q.InsertBusinessPhone(ctx, database.InsertBusinessPhoneParams{
			BusinessID: toPgUUID(businessID),
			Source:     s.source,
			Kind:       pgtype.Text{String: kind, Valid: true},
			Number:     number,
			Normalized: normalized,
		}); err != nil {
			return fmt.Errorf("publish: insert phone for %s: %w", businessID, err)
		}
	}

	if err := q.ClearPrimaryPhones(ctx, toPgUUID(businessID)); err != nil {
		return fmt.Errorf("publish: clear primary phone for %s: %w", businessID, err)
	}

	primary, err := q.SelectPrimaryPhone(ctx, toPgUUID(businessID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// No phone rows remain. The display number is derived, so a stale
			// value must not survive its last source row. Legacy numbers are
			// preserved above, so this path means the business truly has no
			// phone left.
			if err := q.ClearBusinessContactPhone(ctx, toPgUUID(businessID)); err != nil {
				return fmt.Errorf("publish: clear contact phone for %s: %w", businessID, err)
			}
			if err := q.DeleteFieldProvenance(ctx, database.DeleteFieldProvenanceParams{
				BusinessID: toPgUUID(businessID),
				Field:      "contact_phone",
			}); err != nil {
				return fmt.Errorf("publish: clear contact phone provenance for %s: %w", businessID, err)
			}
			return nil
		}
		return fmt.Errorf("publish: select primary phone for %s: %w", businessID, err)
	}

	if utf8.RuneCountInString(primary.Number) > maxPhoneNumberLength {
		// This can only happen for a phone owned by another source, but
		// contact_phone still cannot hold it. Leave the existing value alone
		// instead of failing the transaction.
		log.Printf("publish: skip over-long primary phone for business %s (%d chars)", businessID, utf8.RuneCountInString(primary.Number))
		return nil
	}
	if err := q.SetPrimaryPhone(ctx, primary.ID); err != nil {
		return fmt.Errorf("publish: set primary phone for %s: %w", businessID, err)
	}
	if err := q.UpdateBusinessContactPhone(ctx, database.UpdateBusinessContactPhoneParams{
		ContactPhone: primary.Number,
		ID:           toPgUUID(businessID),
	}); err != nil {
		return fmt.Errorf("publish: update contact phone for %s: %w", businessID, err)
	}

	var recordID pgtype.Int8
	if primary.Source == s.source && sourceRecordID != 0 {
		recordID = pgtype.Int8{Int64: sourceRecordID, Valid: true}
	}
	if err := s.upsertProvenanceFor(ctx, q, businessID, "contact_phone", primary.Source, recordID, primary.Number); err != nil {
		return err
	}

	if legacyPhone != "" && !sameFieldValue("contact_phone", legacyPhone, primary.Number) {
		if err := writeConflict(ctx, tx, businessID, "contact_phone",
			legacyPhone, legacySource, pgtype.Int8{}, primary.Number, primary.Source, "legacy_phone"); err != nil {
			return err
		}
	}

	return nil
}

// preserveLegacyContactPhone makes sure a businesses.contact_phone that has no
// business_phones row is not invisible to the spine. It inserts the row under
// owner (when the business has an owner membership) or manual and leaves the
// original display value in place for the caller's conflict check.
func (s store) preserveLegacyContactPhone(ctx context.Context, q *database.Queries, businessID uuid.UUID) (string, string, error) {
	row, err := q.GetContactPhoneForPreservation(ctx, toPgUUID(businessID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", nil
		}
		return "", "", fmt.Errorf("publish: read contact phone for %s: %w", businessID, err)
	}

	legacy := strings.TrimSpace(row.ContactPhone)
	if legacy == "" {
		return "", "", nil
	}
	normalized := digitsOnly(legacy)
	if normalized == "" {
		return legacy, "", nil
	}

	source := "manual"
	if row.HasOwner {
		source = "owner"
	}
	inserted, err := q.InsertLegacyBusinessPhone(ctx, database.InsertLegacyBusinessPhoneParams{
		BusinessID: toPgUUID(businessID),
		Source:     source,
		Number:     legacy,
		Normalized: pgtype.Text{String: normalized, Valid: true},
	})
	if err != nil {
		return "", "", fmt.Errorf("publish: preserve legacy phone for %s: %w", businessID, err)
	}
	if inserted == 0 {
		// Nothing was inserted: either a manual/owner row already exists (the
		// real legacy copy) or the only match was this source's own phone,
		// which is not legacy data and must not raise a conflict.
		exists, err := q.LegacyPhoneRowExists(ctx, database.LegacyPhoneRowExistsParams{
			BusinessID: toPgUUID(businessID),
			Normalized: normalized,
		})
		if err != nil {
			return "", "", fmt.Errorf("publish: check legacy phone for %s: %w", businessID, err)
		}
		if !exists {
			return "", "", nil
		}
	}
	return legacy, source, nil
}

func digitsOnly(value string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, value)
}

// replaceCategories swaps only this source's category rows. New sources supply
// every pair; older callers fall back to the single legacy pair.
func (s store) replaceCategories(ctx context.Context, q *database.Queries, businessID uuid.UUID, rec *ingest.Record, sectorIDs map[string]uuid.UUID) error {
	if err := q.DeleteBusinessCategoriesBySource(ctx, database.DeleteBusinessCategoriesBySourceParams{
		BusinessID: toPgUUID(businessID),
		Source:     s.source,
	}); err != nil {
		return fmt.Errorf("publish: delete categories for %s: %w", businessID, err)
	}

	categories := rec.Categories
	if len(categories) == 0 && (strings.TrimSpace(rec.SectorSlug) != "" || strings.TrimSpace(rec.Sector) != "" ||
		strings.TrimSpace(rec.CategorySlug) != "" || strings.TrimSpace(rec.Category) != "") {
		categories = []ingest.Category{{
			SectorLabel:   rec.Sector,
			SectorSlug:    rec.SectorSlug,
			CategoryLabel: rec.Category,
			CategorySlug:  rec.CategorySlug,
		}}
	}

	seen := make(map[string]struct{}, len(categories))
	for _, category := range categories {
		categorySlug := strings.TrimSpace(category.CategorySlug)
		categoryLabel := strings.TrimSpace(category.CategoryLabel)
		if categorySlug == "" {
			categorySlug = slugify(categoryLabel)
		}
		if categorySlug == "" && categoryLabel == "" {
			continue
		}
		if categoryLabel == "" {
			categoryLabel = categorySlug
		}

		sectorSlug := strings.TrimSpace(category.SectorSlug)
		sectorLabel := strings.TrimSpace(category.SectorLabel)
		if sectorSlug == "" {
			sectorSlug = slugify(sectorLabel)
		}
		if sectorSlug == "" {
			sectorSlug = "other"
		}
		if sectorLabel == "" {
			sectorLabel = sectorSlug
		}

		key := sectorSlug + "\x00" + categorySlug
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}

		sectorID := pgtype.UUID{}
		if id, ok := sectorIDs[s.source+"\x00"+sectorSlug]; ok {
			sectorID = pgtype.UUID{Bytes: id, Valid: true}
		}

		if err := q.InsertBusinessCategory(ctx, database.InsertBusinessCategoryParams{
			BusinessID:    toPgUUID(businessID),
			Source:        s.source,
			SectorID:      sectorID,
			SectorSlug:    sectorSlug,
			CategorySlug:  categorySlug,
			SectorLabel:   sectorLabel,
			CategoryLabel: categoryLabel,
		}); err != nil {
			return fmt.Errorf("publish: insert category for %s: %w", businessID, err)
		}
	}
	return nil
}

// replaceAttributes swaps this source's captured company fields. The payload
// remains the complete record; these rows are the queryable projection.
func (s store) replaceAttributes(ctx context.Context, q *database.Queries, businessID uuid.UUID, recordID int64, attributes []ingest.Attribute) error {
	if err := q.DeleteBusinessAttributesBySource(ctx, database.DeleteBusinessAttributesBySourceParams{
		BusinessID: toPgUUID(businessID),
		Source:     s.source,
	}); err != nil {
		return fmt.Errorf("publish: delete attributes for %s: %w", businessID, err)
	}

	seen := make(map[string]struct{}, len(attributes))
	for _, attribute := range attributes {
		key := strings.TrimSpace(attribute.Key)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}

		raw := attribute.Raw
		if raw == nil {
			raw = map[string]any{}
		}
		payload, err := json.Marshal(raw)
		if err != nil {
			return fmt.Errorf("publish: encode attribute %q for %s: %w", key, businessID, err)
		}
		if err := q.InsertBusinessAttribute(ctx, database.InsertBusinessAttributeParams{
			BusinessID:     toPgUUID(businessID),
			Source:         s.source,
			Key:            key,
			Label:          strings.TrimSpace(attribute.Label),
			Value:          strings.TrimSpace(attribute.Value),
			Raw:            payload,
			SourceRecordID: pgtype.Int8{Int64: recordID, Valid: recordID != 0},
		}); err != nil {
			return fmt.Errorf("publish: insert attribute %q for %s: %w", key, businessID, err)
		}
	}
	return nil
}

// upsertProvenanceFor records the winning source for a field. source is not
// always s.source: the primary phone can belong to another source, and the
// publisher still owns the contact_phone write.
func (s store) upsertProvenanceFor(ctx context.Context, q *database.Queries, businessID uuid.UUID, field, source string, recordID pgtype.Int8, value any) error {
	hash, err := canonicalHash(value)
	if err != nil {
		return fmt.Errorf("publish: hash provenance for field %q: %w", field, err)
	}
	err = q.UpsertFieldProvenance(ctx, database.UpsertFieldProvenanceParams{
		BusinessID:     toPgUUID(businessID),
		Field:          field,
		Source:         source,
		SourceRecordID: recordID,
		ValueHash:      hash,
	})
	if err != nil {
		return fmt.Errorf("publish: write provenance for field %q: %w", field, err)
	}
	return nil
}

func (s store) touchBusinessSync(ctx context.Context, q *database.Queries, businessID uuid.UUID) error {
	if err := q.TouchBusinessSync(ctx, toPgUUID(businessID)); err != nil {
		return fmt.Errorf("publish: touch business %s: %w", businessID, err)
	}
	return nil
}

func (s store) loadMatchCandidate(ctx context.Context, q *database.Queries, leftKey, rightSource, rightKey string) (database.GetMatchCandidateRow, bool, error) {
	row, err := q.GetMatchCandidate(ctx, database.GetMatchCandidateParams{
		LeftSource:  s.source,
		LeftKey:     leftKey,
		RightSource: pgtype.Text{String: rightSource, Valid: true},
		RightKey:    pgtype.Text{String: rightKey, Valid: true},
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return database.GetMatchCandidateRow{}, false, nil
		}
		return database.GetMatchCandidateRow{}, false, fmt.Errorf("publish: read match candidate %s/%s: %w", s.source, leftKey, err)
	}
	return row, true, nil
}

func (s store) storeMatchCandidate(ctx context.Context, q *database.Queries, c *scoredCandidate, leftKey string, features []byte, status string) error {
	businessID := toPgUUID(fromPgUUID(c.row.ID))
	rightSource := pgtype.Text{String: c.row.AnchorSource, Valid: true}
	rightKey := pgtype.Text{String: c.row.AnchorKey, Valid: true}

	if c.currentID != 0 {
		if err := q.UpdateMatchCandidate(ctx, database.UpdateMatchCandidateParams{
			BusinessID: businessID,
			Score:      c.score,
			Features:   features,
			Status:     status,
			ID:         c.currentID,
		}); err != nil {
			return fmt.Errorf("publish: update match candidate %d: %w", c.currentID, err)
		}
		return nil
	}

	if _, err := q.InsertMatchCandidate(ctx, database.InsertMatchCandidateParams{
		LeftSource:  s.source,
		LeftKey:     leftKey,
		RightSource: rightSource,
		RightKey:    rightKey,
		BusinessID:  businessID,
		Score:       c.score,
		Features:    features,
		Status:      status,
	}); err != nil {
		return fmt.Errorf("publish: insert match candidate %s/%s: %w", s.source, leftKey, err)
	}
	return nil
}

func toPgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}

func fromPgUUID(id pgtype.UUID) uuid.UUID {
	if !id.Valid {
		return uuid.Nil
	}
	return uuid.UUID(id.Bytes)
}

func canonicalHash(value any) (string, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return sha256Hex(payload), nil
}

func sha256Hex(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// withinRejectMemory reports whether a rejected pair is still inside the
// source's no-repropose window.
func (s store) withinRejectMemory(row database.GetMatchCandidateRow, days int) bool {
	if days <= 0 || row.Status != "rejected" || !row.UpdatedAt.Valid {
		return false
	}
	return time.Since(row.UpdatedAt.Time) < time.Duration(days)*24*time.Hour
}
