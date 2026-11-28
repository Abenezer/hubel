package publish

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// MergeHook lets a source with owned tables extend the merge transaction. It
// runs after the shared tables are repointed and before the caller commits; an
// error rolls the whole merge back.
type MergeHook func(ctx context.Context, tx pgx.Tx, fromID, intoID uuid.UUID) error

type mergeBusiness struct {
	id         uuid.UUID
	tin        string
	mergedInto pgtype.UUID
}

// Merge folds fromID into intoID inside the caller's transaction. The loser is
// never deleted: it keeps a merged_into redirect and an audit row records the
// decision. Shared, unique collections merge into the survivor's existing rows
// instead of failing on a duplicate key.
func (p *Publisher) Merge(ctx context.Context, tx pgx.Tx, fromID, intoID uuid.UUID, reason string, candidateID *int64, actor string) error {
	if fromID == uuid.Nil || intoID == uuid.Nil {
		return errors.New("publish: merge requires two business ids")
	}
	if fromID == intoID {
		return errors.New("publish: cannot merge a business into itself")
	}

	from, into, err := lockMergePair(ctx, tx, fromID, intoID)
	if err != nil {
		return err
	}
	if from.mergedInto.Valid {
		return fmt.Errorf("publish: business %s is already merged", fromID)
	}

	for hops := 0; into.mergedInto.Valid; hops++ {
		if hops >= 5 {
			return fmt.Errorf("publish: merge chain too deep starting at business %s", intoID)
		}
		intoID = fromPgUUID(into.mergedInto)
		if intoID == fromID {
			return errors.New("publish: merge target redirects to the source business")
		}
		into, err = lockBusinessForMerge(ctx, tx, intoID)
		if err != nil {
			return err
		}
	}

	// The survivor keeps both sources' claim state when it has none of its
	// own; otherwise the loser's memberships are left where they are.
	hasOwner, err := survivorHasOwner(ctx, tx, intoID)
	if err != nil {
		return err
	}

	if err := mergeTIN(ctx, tx, from, into); err != nil {
		return err
	}
	if err := repointSourceRecords(ctx, tx, fromID, intoID); err != nil {
		return err
	}
	if err := mergeBusinessSources(ctx, tx, fromID, intoID); err != nil {
		return err
	}
	if err := p.mergePhones(ctx, tx, fromID, intoID); err != nil {
		return err
	}
	if err := mergeCategories(ctx, tx, fromID, intoID); err != nil {
		return err
	}
	if err := mergeAttributes(ctx, tx, fromID, intoID); err != nil {
		return err
	}
	if err := mergeProvenance(ctx, tx, fromID, intoID); err != nil {
		return err
	}
	if !hasOwner {
		if err := moveMemberships(ctx, tx, fromID, intoID); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(ctx, `UPDATE businesses SET merged_into = $2 WHERE id = $1`,
		toPgUUID(fromID), toPgUUID(intoID)); err != nil {
		return fmt.Errorf("publish: set merge redirect on %s: %w", fromID, err)
	}

	var candidate pgtype.Int8
	if candidateID != nil {
		candidate = pgtype.Int8{Int64: *candidateID, Valid: true}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO business_merges (
			from_business_id, into_business_id, reason, match_candidate_id, merged_by, merged_at
		) VALUES ($1, $2, $3, $4, NULLIF($5, ''), now())`,
		toPgUUID(fromID), toPgUUID(intoID), reason, candidate, actor); err != nil {
		return fmt.Errorf("publish: write merge audit for %s -> %s: %w", fromID, intoID, err)
	}

	if p.cfg.MergeHook != nil {
		if err := p.cfg.MergeHook(ctx, tx, fromID, intoID); err != nil {
			return fmt.Errorf("publish: merge hook for %s -> %s: %w", fromID, intoID, err)
		}
	}
	return nil
}

// ConfirmCandidate applies a pending review candidate by merging the left
// source record's business into the candidate business, then marks the
// candidate confirmed in the same transaction.
func (p *Publisher) ConfirmCandidate(ctx context.Context, candidateID int64, actor string) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("publish: begin confirm candidate: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status, leftSource, leftKey string
	var businessID pgtype.UUID
	err = tx.QueryRow(ctx, `
		SELECT status, business_id, left_source, left_key
		FROM business_match_candidates
		WHERE id = $1
		FOR UPDATE`, candidateID).Scan(&status, &businessID, &leftSource, &leftKey)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("publish: match candidate %d not found: %w", candidateID, err)
		}
		return fmt.Errorf("publish: read match candidate %d: %w", candidateID, err)
	}
	if status != "pending" {
		return fmt.Errorf("publish: match candidate %d is %q, not pending", candidateID, status)
	}
	if !businessID.Valid {
		return fmt.Errorf("publish: match candidate %d has no candidate business", candidateID)
	}

	var leftID pgtype.UUID
	err = tx.QueryRow(ctx, `
		SELECT business_id
		FROM business_source_records
		WHERE source = $1 AND external_key = $2 AND business_id IS NOT NULL
		ORDER BY id
		LIMIT 1`, leftSource, leftKey).Scan(&leftID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("publish: left source record %s/%s has no business: %w", leftSource, leftKey, err)
		}
		return fmt.Errorf("publish: read left source record %s/%s: %w", leftSource, leftKey, err)
	}

	fromID := fromPgUUID(leftID)
	intoID := fromPgUUID(businessID)
	if fromID != intoID {
		if err := p.Merge(ctx, tx, fromID, intoID, "review_confirmed", &candidateID, actor); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE business_match_candidates
		SET status = 'confirmed',
		    reviewed_by = NULLIF($2, ''),
		    reviewed_at = now(),
		    updated_at = now()
		WHERE id = $1`, candidateID, actor); err != nil {
		return fmt.Errorf("publish: confirm match candidate %d: %w", candidateID, err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("publish: commit confirmed candidate %d: %w", candidateID, err)
	}
	return nil
}

// RejectCandidate records a review decision without touching either business.
func (p *Publisher) RejectCandidate(ctx context.Context, candidateID int64, actor string) error {
	tag, err := p.pool.Exec(ctx, `
		UPDATE business_match_candidates
		SET status = 'rejected',
		    reviewed_by = NULLIF($2, ''),
		    reviewed_at = now(),
		    updated_at = now()
		WHERE id = $1`, candidateID, actor)
	if err != nil {
		return fmt.Errorf("publish: reject match candidate %d: %w", candidateID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("publish: match candidate %d not found: %w", candidateID, pgx.ErrNoRows)
	}
	return nil
}

// lockMergePair locks both rows in UUID order so opposite-direction merges
// cannot deadlock. Single-row publishers take one lock at a time, so this
// ordering is compatible with Publish.
func lockMergePair(ctx context.Context, tx pgx.Tx, fromID, intoID uuid.UUID) (mergeBusiness, mergeBusiness, error) {
	firstID, secondID := fromID, intoID
	if firstID.String() > secondID.String() {
		firstID, secondID = secondID, firstID
	}

	first, err := lockBusinessForMerge(ctx, tx, firstID)
	if err != nil {
		return mergeBusiness{}, mergeBusiness{}, err
	}
	second, err := lockBusinessForMerge(ctx, tx, secondID)
	if err != nil {
		return mergeBusiness{}, mergeBusiness{}, err
	}
	if firstID == fromID {
		return first, second, nil
	}
	return second, first, nil
}

func lockBusinessForMerge(ctx context.Context, tx pgx.Tx, id uuid.UUID) (mergeBusiness, error) {
	var tin string
	var mergedInto pgtype.UUID
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(tin::text, ''), merged_into
		FROM businesses
		WHERE id = $1
		FOR UPDATE`, toPgUUID(id)).Scan(&tin, &mergedInto)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return mergeBusiness{}, fmt.Errorf("publish: business %s not found: %w", id, err)
		}
		return mergeBusiness{}, fmt.Errorf("publish: lock business %s for merge: %w", id, err)
	}
	return mergeBusiness{id: id, tin: tin, mergedInto: mergedInto}, nil
}

func mergeTIN(ctx context.Context, tx pgx.Tx, from, into mergeBusiness) error {
	if from.tin == "" {
		return nil
	}

	switch {
	case into.tin == "":
		// Move the only TIN: clear the loser first, then assign the survivor,
		// so the unique live-TIN index never sees two copies.
		if _, err := tx.Exec(ctx, `UPDATE businesses SET tin = NULL WHERE id = $1`, toPgUUID(from.id)); err != nil {
			return fmt.Errorf("publish: clear merged TIN on %s: %w", from.id, err)
		}
		if _, err := tx.Exec(ctx, `UPDATE businesses SET tin = $2 WHERE id = $1`,
			toPgUUID(into.id), from.tin); err != nil {
			return fmt.Errorf("publish: move TIN to %s: %w", into.id, err)
		}
	case from.tin == into.tin:
		// Duplicate TIN: the survivor keeps it, the redirect releases it.
		if _, err := tx.Exec(ctx, `UPDATE businesses SET tin = NULL WHERE id = $1`, toPgUUID(from.id)); err != nil {
			return fmt.Errorf("publish: clear duplicate merged TIN on %s: %w", from.id, err)
		}
	default:
		// Different TINs are both real values; the merge must not destroy the
		// loser's TIN.
	}
	return nil
}

func survivorHasOwner(ctx context.Context, tx pgx.Tx, businessID uuid.UUID) (bool, error) {
	var hasOwner bool
	err := tx.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM memberships WHERE business_id = $1 AND role = 'owner')
			OR EXISTS (SELECT 1 FROM business_sources WHERE business_id = $1 AND source = 'owner')
			OR EXISTS (SELECT 1 FROM membership_claims WHERE business_id = $1 AND status = 'approved')`,
		toPgUUID(businessID)).Scan(&hasOwner)
	if err != nil {
		return false, fmt.Errorf("publish: read owner state for %s: %w", businessID, err)
	}
	return hasOwner, nil
}

func repointSourceRecords(ctx context.Context, tx pgx.Tx, fromID, intoID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `
		UPDATE business_source_records
		SET business_id = $2, publish_status = 'merged'
		WHERE business_id = $1`, toPgUUID(fromID), toPgUUID(intoID)); err != nil {
		return fmt.Errorf("publish: repoint source records %s -> %s: %w", fromID, intoID, err)
	}
	return nil
}

func mergeBusinessSources(ctx context.Context, tx pgx.Tx, fromID, intoID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO business_sources (
			business_id, source, trust_rank_at_link, link_method, confidence,
			first_linked_at, last_synced_at, status
		)
		SELECT $2, source, trust_rank_at_link, link_method, confidence,
		       first_linked_at, last_synced_at, status
		FROM business_sources
		WHERE business_id = $1
		ON CONFLICT (business_id, source) DO UPDATE SET
			trust_rank_at_link = LEAST(business_sources.trust_rank_at_link, EXCLUDED.trust_rank_at_link),
			confidence = GREATEST(business_sources.confidence, EXCLUDED.confidence),
			first_linked_at = LEAST(business_sources.first_linked_at, EXCLUDED.first_linked_at),
			last_synced_at = GREATEST(business_sources.last_synced_at, EXCLUDED.last_synced_at),
			status = CASE
				WHEN business_sources.status = 'active' OR EXCLUDED.status = 'active' THEN 'active'
				ELSE business_sources.status
			END`,
		toPgUUID(fromID), toPgUUID(intoID)); err != nil {
		return fmt.Errorf("publish: merge business sources %s -> %s: %w", fromID, intoID, err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM business_sources WHERE business_id = $1`, toPgUUID(fromID)); err != nil {
		return fmt.Errorf("publish: delete merged business sources for %s: %w", fromID, err)
	}
	return nil
}

func (p *Publisher) mergePhones(ctx context.Context, tx pgx.Tx, fromID, intoID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO business_phones (
			business_id, source, kind, number, normalized, is_primary, created_at, updated_at
		)
		SELECT $2, source, kind, number, normalized, false, created_at, updated_at
		FROM business_phones
		WHERE business_id = $1
		ON CONFLICT (business_id, source, kind, normalized) DO UPDATE SET
			created_at = LEAST(business_phones.created_at, EXCLUDED.created_at),
			updated_at = GREATEST(business_phones.updated_at, EXCLUDED.updated_at)`,
		toPgUUID(fromID), toPgUUID(intoID)); err != nil {
		return fmt.Errorf("publish: merge phones %s -> %s: %w", fromID, intoID, err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM business_phones WHERE business_id = $1`, toPgUUID(fromID)); err != nil {
		return fmt.Errorf("publish: delete merged phones for %s: %w", fromID, err)
	}
	return p.recomputePrimaryPhone(ctx, tx, intoID)
}

func mergeCategories(ctx context.Context, tx pgx.Tx, fromID, intoID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO business_categories (
			business_id, source, sector_id, sector_slug, category_slug, sector_label, category_label, created_at
		)
		SELECT $2, source, sector_id, sector_slug, category_slug, sector_label, category_label, created_at
		FROM business_categories
		WHERE business_id = $1
		ON CONFLICT (business_id, source, sector_slug, category_slug) DO UPDATE SET
			created_at = LEAST(business_categories.created_at, EXCLUDED.created_at)`,
		toPgUUID(fromID), toPgUUID(intoID)); err != nil {
		return fmt.Errorf("publish: merge categories %s -> %s: %w", fromID, intoID, err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM business_categories WHERE business_id = $1`, toPgUUID(fromID)); err != nil {
		return fmt.Errorf("publish: delete merged categories for %s: %w", fromID, err)
	}
	return nil
}

// mergeAttributes moves the loser's captured fields to the survivor. The
// survivor's value wins for a key both rows carry.
func mergeAttributes(ctx context.Context, tx pgx.Tx, fromID, intoID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO business_attributes (
			business_id, source, key, label, value, raw, source_record_id, created_at, updated_at
		)
		SELECT $2, source, key, label, value, raw, source_record_id, created_at, updated_at
		FROM business_attributes
		WHERE business_id = $1
		ON CONFLICT (business_id, source, key) DO UPDATE SET
			updated_at = GREATEST(business_attributes.updated_at, EXCLUDED.updated_at)`,
		toPgUUID(fromID), toPgUUID(intoID)); err != nil {
		return fmt.Errorf("publish: merge attributes %s -> %s: %w", fromID, intoID, err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM business_attributes WHERE business_id = $1`, toPgUUID(fromID)); err != nil {
		return fmt.Errorf("publish: delete merged attributes for %s: %w", fromID, err)
	}
	return nil
}

func mergeProvenance(ctx context.Context, tx pgx.Tx, fromID, intoID uuid.UUID) error {
	// The survivor's own provenance wins for a field it already owns; the
	// loser only fills gaps.
	if _, err := tx.Exec(ctx, `
		INSERT INTO business_field_provenance (
			business_id, field, source, source_record_id, value_hash, chosen_at
		)
		SELECT $2, field, source, source_record_id, value_hash, chosen_at
		FROM business_field_provenance
		WHERE business_id = $1
		ON CONFLICT (business_id, field) DO NOTHING`,
		toPgUUID(fromID), toPgUUID(intoID)); err != nil {
		return fmt.Errorf("publish: merge provenance %s -> %s: %w", fromID, intoID, err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM business_field_provenance WHERE business_id = $1`, toPgUUID(fromID)); err != nil {
		return fmt.Errorf("publish: delete merged provenance for %s: %w", fromID, err)
	}
	return nil
}

func moveMemberships(ctx context.Context, tx pgx.Tx, fromID, intoID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `
		UPDATE memberships
		SET business_id = $2
		WHERE business_id = $1
		  AND NOT EXISTS (
			  SELECT 1 FROM memberships AS existing
			  WHERE existing.business_id = $2 AND existing.user_id = memberships.user_id
		  )`, toPgUUID(fromID), toPgUUID(intoID)); err != nil {
		return fmt.Errorf("publish: move memberships %s -> %s: %w", fromID, intoID, err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE membership_claims AS claim
		SET business_id = $2
		WHERE claim.business_id = $1
		  AND (
			  claim.status NOT IN ('pending', 'approved')
			  OR NOT EXISTS (
				  SELECT 1 FROM membership_claims AS existing
				  WHERE existing.business_id = $2 AND existing.status IN ('pending', 'approved')
			  )
		  )`, toPgUUID(fromID), toPgUUID(intoID)); err != nil {
		return fmt.Errorf("publish: move membership claims %s -> %s: %w", fromID, intoID, err)
	}
	return nil
}

func (p *Publisher) recomputePrimaryPhone(ctx context.Context, tx pgx.Tx, businessID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `
		UPDATE business_phones SET is_primary = false
		WHERE business_id = $1 AND is_primary`, toPgUUID(businessID)); err != nil {
		return fmt.Errorf("publish: clear primary phone for %s: %w", businessID, err)
	}

	var id pgtype.UUID
	var number, source string
	err := tx.QueryRow(ctx, `
		SELECT bp.id, bp.number, bp.source
		FROM business_phones AS bp
		LEFT JOIN business_sources AS bs
			ON bs.business_id = bp.business_id AND bs.source = bp.source
		WHERE bp.business_id = $1
		ORDER BY (bp.source = 'owner') DESC,
		         COALESCE(bs.trust_rank_at_link, 999) ASC,
		         CASE bp.kind
		             WHEN 'mobile' THEN 0
		             WHEN 'office' THEN 1
		             WHEN 'fax' THEN 2
		             ELSE 3
		         END,
		         bp.updated_at DESC NULLS LAST,
		         bp.id
		LIMIT 1`, toPgUUID(businessID)).Scan(&id, &number, &source)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// No phone rows: keep any legacy contact_phone rather than erasing
			// a manually entered value.
			return nil
		}
		return fmt.Errorf("publish: select primary phone for %s: %w", businessID, err)
	}

	if _, err := tx.Exec(ctx, `UPDATE business_phones SET is_primary = true WHERE id = $1`, id); err != nil {
		return fmt.Errorf("publish: set primary phone for %s: %w", businessID, err)
	}
	if _, err := tx.Exec(ctx, `UPDATE businesses SET contact_phone = $2, source_synced_at = now() WHERE id = $1`,
		toPgUUID(businessID), number); err != nil {
		return fmt.Errorf("publish: update contact phone for %s: %w", businessID, err)
	}
	if err := p.upsertMergedPhoneProvenance(ctx, tx, businessID, source, number); err != nil {
		return err
	}
	return nil
}

func (p *Publisher) upsertMergedPhoneProvenance(ctx context.Context, tx pgx.Tx, businessID uuid.UUID, source, number string) error {
	return p.store.upsertProvenanceFor(ctx, p.queries.WithTx(tx), businessID, "contact_phone", source, pgtype.Int8{}, number)
}
