package publish

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func insertMembershipRaw(t *testing.T, businessID uuid.UUID, userID, role string) {
	t.Helper()
	_, err := testPool.Exec(context.Background(), `
		INSERT INTO memberships (business_id, user_id, role) VALUES ($1, $2, $3)`,
		businessID, userID, role)
	require.NoError(t, err)
}

func insertClaimRaw(t *testing.T, businessID uuid.UUID, requester, status string) {
	t.Helper()
	_, err := testPool.Exec(context.Background(), `
		INSERT INTO membership_claims (business_id, requester_user_id, status, requested_at)
		VALUES ($1, $2, $3, now())`, businessID, requester, status)
	require.NoError(t, err)
}

func insertCandidateRaw(t *testing.T, leftSource, leftKey, rightSource, rightKey string, businessID uuid.UUID, status string) int64 {
	t.Helper()
	var id int64
	require.NoError(t, testPool.QueryRow(context.Background(), `
		INSERT INTO business_match_candidates (
			left_source, left_key, right_source, right_key, business_id, score, features, status,
			created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, 0.8, '{}'::jsonb, $6, now(), now())
		RETURNING id`,
		leftSource, leftKey, rightSource, rightKey, businessID, status).Scan(&id))
	return id
}

func mergeInTx(t *testing.T, p *Publisher, fromID, intoID uuid.UUID, reason string, candidateID *int64, actor string) error {
	t.Helper()
	ctx := context.Background()
	tx, err := testPool.Begin(ctx)
	require.NoError(t, err)

	if err := p.Merge(ctx, tx, fromID, intoID, reason, candidateID, actor); err != nil {
		_ = tx.Rollback(ctx)
		return err
	}
	require.NoError(t, tx.Commit(ctx))
	return nil
}

func TestConfirmedMergeMovesRowsAndLeavesRedirect(t *testing.T) {
	p := setupPublisher(t, "addisbiz")
	ctx := context.Background()

	survivor := insertBusinessRaw(t, "addisbiz", "AARAN HOTEL", "aaran hotel", "", "", false)
	loser := insertBusinessRaw(t, "addisbiz", "AARAN HOTEL DUPLICATE", "aaran hotel duplicate", "", "", false)

	insertBusinessSourceRaw(t, survivor, "addisbiz", 40, "manual")
	insertBusinessSourceRaw(t, loser, "addisbiz", 40, "manual")
	insertBusinessSourceRaw(t, loser, "manual", 30, "manual")

	insertSourceRecordRaw(t, "addisbiz", "listing", "merge-survivor", "", survivor)
	insertSourceRecordRaw(t, "addisbiz", "listing", "merge-loser", "", loser)

	// Duplicate phone and category rows must merge into the survivor's rows.
	insertPhoneRaw(t, survivor, "addisbiz", "mobile", "+251911234567")
	insertPhoneRaw(t, loser, "addisbiz", "mobile", "+251911234567")
	insertPhoneRaw(t, loser, "addisbiz", "office", "+251111234567")

	insertCategoryRaw(t, survivor, "addisbiz", "hospitality", "hotels")
	insertCategoryRaw(t, loser, "addisbiz", "hospitality", "hotels")
	insertCategoryRaw(t, loser, "addisbiz", "food", "restaurants")

	insertAttributeRaw(t, survivor, "addisbiz", "employee_range", "survivor")
	insertAttributeRaw(t, loser, "addisbiz", "employee_range", "loser")
	insertAttributeRaw(t, loser, "addisbiz", "loser_only", "kept")

	insertProvenanceRaw(t, loser, "registered_name", "addisbiz", nil, "AARAN HOTEL DUPLICATE")

	candidateID := insertCandidateRaw(t, "addisbiz", "merge-loser", "addisbiz", "merge-survivor", survivor, "pending")

	require.NoError(t, p.ConfirmCandidate(ctx, candidateID, "tester"))

	mergedLoser := mustBusiness(t, loser)
	require.True(t, mergedLoser.MergedInto.Valid)
	assert.Equal(t, survivor, uuid.UUID(mergedLoser.MergedInto.Bytes))
	assert.False(t, mergedLoser.DeletedAt.Valid, "the loser is redirected, never deleted")
	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM businesses`))

	assert.Equal(t, 1, scalarInt(t, `
		SELECT count(*) FROM business_merges
		WHERE from_business_id = $1 AND into_business_id = $2
		  AND reason = 'review_confirmed' AND match_candidate_id = $3 AND merged_by = 'tester'`,
		loser, survivor, candidateID))

	assert.Equal(t, "confirmed", scalarString(t, `
		SELECT status FROM business_match_candidates WHERE id = $1`, candidateID))
	assert.True(t, scalarInt(t, `
		SELECT count(*) FROM business_match_candidates WHERE id = $1 AND reviewed_at IS NOT NULL`, candidateID) == 1)

	assert.Equal(t, 2, scalarInt(t, `
		SELECT count(*) FROM business_source_records WHERE business_id = $1`, survivor))
	assert.Equal(t, 0, scalarInt(t, `
		SELECT count(*) FROM business_source_records WHERE business_id = $1`, loser))
	assert.Equal(t, "merged", scalarString(t, `
		SELECT publish_status FROM business_source_records
		WHERE source = 'addisbiz' AND external_key = 'merge-loser'`))
	assert.Equal(t, "linked", scalarString(t, `
		SELECT publish_status FROM business_source_records
		WHERE source = 'addisbiz' AND external_key = 'merge-survivor'`))

	assert.Equal(t, 2, scalarInt(t, `
		SELECT count(*) FROM business_sources WHERE business_id = $1`, survivor))
	assert.Equal(t, 0, scalarInt(t, `
		SELECT count(*) FROM business_sources WHERE business_id = $1`, loser))

	assert.Equal(t, 2, scalarInt(t, `
		SELECT count(*) FROM business_phones WHERE business_id = $1`, survivor))
	assert.Equal(t, 1, scalarInt(t, `
		SELECT count(*) FROM business_phones
		WHERE business_id = $1 AND kind = 'mobile' AND normalized = '+251911234567'`, survivor))
	assert.Equal(t, 1, scalarInt(t, `
		SELECT count(*) FROM business_phones WHERE business_id = $1 AND is_primary`, survivor))
	assert.Equal(t, 0, scalarInt(t, `
		SELECT count(*) FROM business_phones WHERE business_id = $1`, loser))

	assert.Equal(t, 2, scalarInt(t, `
		SELECT count(*) FROM business_categories WHERE business_id = $1`, survivor))
	assert.Equal(t, 0, scalarInt(t, `
		SELECT count(*) FROM business_categories WHERE business_id = $1`, loser))

	assert.Equal(t, 1, scalarInt(t, `
		SELECT count(*) FROM business_attributes WHERE business_id = $1 AND key = 'employee_range'`, survivor))
	assert.Equal(t, "survivor", scalarString(t, `
		SELECT value FROM business_attributes WHERE business_id = $1 AND key = 'employee_range'`, survivor))
	assert.Equal(t, 1, scalarInt(t, `
		SELECT count(*) FROM business_attributes WHERE business_id = $1 AND key = 'loser_only'`, survivor))
	assert.Equal(t, 0, scalarInt(t, `
		SELECT count(*) FROM business_attributes WHERE business_id = $1`, loser))

	assert.Equal(t, "addisbiz", scalarString(t, `
		SELECT source FROM business_field_provenance
		WHERE business_id = $1 AND field = 'registered_name'`, survivor))
	assert.Equal(t, 0, scalarInt(t, `
		SELECT count(*) FROM business_field_provenance WHERE business_id = $1`, loser))
}

func TestMergeDoesNotMoveClaimsWhenSurvivorHasOwner(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	survivor := insertBusinessRaw(t, "addisbiz", "AARAN HOTEL", "aaran hotel", "", "", false)
	loser := insertBusinessRaw(t, "addisbiz", "AARAN HOTEL DUPLICATE", "aaran hotel duplicate", "", "", false)

	insertBusinessSourceRaw(t, survivor, "owner", 10, "claim")
	insertMembershipRaw(t, survivor, "survivor-owner", "owner")
	insertMembershipRaw(t, loser, "loser-owner", "owner")
	insertClaimRaw(t, loser, "loser-requester", "pending")

	require.NoError(t, mergeInTx(t, p, loser, survivor, "admin", nil, "tester"))

	assert.Equal(t, 1, scalarInt(t, `
		SELECT count(*) FROM memberships WHERE business_id = $1 AND user_id = 'survivor-owner'`, survivor))
	assert.Equal(t, 1, scalarInt(t, `
		SELECT count(*) FROM memberships WHERE business_id = $1 AND user_id = 'loser-owner'`, loser),
		"the loser keeps its own memberships when the survivor already has an owner")
	assert.Equal(t, 0, scalarInt(t, `
		SELECT count(*) FROM memberships WHERE business_id = $1 AND user_id = 'loser-owner'`, survivor))

	assert.Equal(t, 1, scalarInt(t, `
		SELECT count(*) FROM membership_claims
		WHERE business_id = $1 AND requester_user_id = 'loser-requester' AND status = 'pending'`, loser),
		"the loser keeps its claims when the survivor already has an owner")
	assert.Equal(t, 0, scalarInt(t, `
		SELECT count(*) FROM membership_claims WHERE business_id = $1`, survivor))
}

func TestMergeHookRunsInTransactionAndRollsBack(t *testing.T) {
	ctx := context.Background()

	var hookCalled bool
	var sawMoved int
	hook := func(_ context.Context, tx pgx.Tx, fromID, intoID uuid.UUID) error {
		hookCalled = true
		assert.NotEqual(t, uuid.Nil, fromID)
		return tx.QueryRow(ctx, `
			SELECT count(*) FROM business_source_records WHERE business_id = $1`, intoID).Scan(&sawMoved)
	}

	p := setupPublisherConfig(t, "addisbiz", Config{MergeHook: hook})

	survivor := insertBusinessRaw(t, "addisbiz", "AARAN HOTEL", "aaran hotel", "", "", false)
	loser := insertBusinessRaw(t, "addisbiz", "AARAN HOTEL DUPLICATE", "aaran hotel duplicate", "", "", false)
	insertSourceRecordRaw(t, "addisbiz", "listing", "hook-loser", "", loser)

	require.NoError(t, mergeInTx(t, p, loser, survivor, "admin", nil, "tester"))
	assert.True(t, hookCalled, "the merge hook must run")
	assert.Equal(t, 1, sawMoved, "the hook runs after the shared tables are repointed, inside the caller's tx")

	// A hook error rolls back every repoint the merge made.
	errBoom := errors.New("hook failed")
	failing := newTestPublisher(t, "addisbiz", Config{
		MergeHook: func(context.Context, pgx.Tx, uuid.UUID, uuid.UUID) error { return errBoom },
	})

	survivor2 := insertBusinessRaw(t, "addisbiz", "SURVIVOR TWO", "survivor two", "", "", false)
	loser2 := insertBusinessRaw(t, "addisbiz", "LOSER TWO", "loser two", "", "", false)
	insertSourceRecordRaw(t, "addisbiz", "listing", "hook-loser-2", "", loser2)
	insertPhoneRaw(t, loser2, "addisbiz", "mobile", "+251911111111")

	tx, err := testPool.Begin(ctx)
	require.NoError(t, err)
	err = failing.Merge(ctx, tx, loser2, survivor2, "admin", nil, "tester")
	require.ErrorIs(t, err, errBoom)
	require.NoError(t, tx.Rollback(ctx))

	rolledBack := mustBusiness(t, loser2)
	assert.False(t, rolledBack.MergedInto.Valid, "merged_into must roll back with the hook error")
	assert.Equal(t, 1, scalarInt(t, `
		SELECT count(*) FROM business_source_records WHERE business_id = $1`, loser2))
	assert.Equal(t, 1, scalarInt(t, `
		SELECT count(*) FROM business_phones WHERE business_id = $1`, loser2))
	assert.Equal(t, 0, scalarInt(t, `
		SELECT count(*) FROM business_merges WHERE from_business_id = $1`, loser2))
}

func TestMergeKeepsDistinctTINs(t *testing.T) {
	p := setupPublisher(t, "addisbiz")

	survivor := insertBusinessRaw(t, "manual", "SURVIVOR", "survivor", "0011111111", "", false)
	loser := insertBusinessRaw(t, "manual", "LOSER", "loser", "0022222222", "", false)

	require.NoError(t, mergeInTx(t, p, loser, survivor, "admin", nil, "tester"))

	survivorRow := mustBusiness(t, survivor)
	require.True(t, survivorRow.Tin.Valid)
	assert.Equal(t, "0011111111", survivorRow.Tin.String, "the survivor keeps its own TIN")

	loserRow := mustBusiness(t, loser)
	require.True(t, loserRow.Tin.Valid, "a different TIN on the loser must survive the merge")
	assert.Equal(t, "0022222222", loserRow.Tin.String)
	require.True(t, loserRow.MergedInto.Valid)
}

func TestRejectedCandidateIsNotReproposed(t *testing.T) {
	p := setupPublisher(t, "addisbiz")
	ctx := context.Background()

	a := directoryRecord("reject-a", "AARAN HOTEL")
	a.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	first := publishRecord(t, p, a)
	require.True(t, first.Created)

	b := directoryRecord("reject-b", "AARAN HOTEL")
	b.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
	second := publishRecord(t, p, b)
	require.True(t, second.Created)
	assert.NotEqual(t, first.BusinessID, second.BusinessID)

	var candidateID int64
	require.NoError(t, testPool.QueryRow(ctx, `
		SELECT id FROM business_match_candidates
		WHERE left_source = 'addisbiz' AND left_key = 'reject-b'`).Scan(&candidateID))

	require.NoError(t, p.RejectCandidate(ctx, candidateID, "tester"))

	var status string
	var reviewedAt pgtype.Timestamptz
	require.NoError(t, testPool.QueryRow(ctx, `
		SELECT status, reviewed_at FROM business_match_candidates WHERE id = $1`, candidateID).
		Scan(&status, &reviewedAt))
	assert.Equal(t, "rejected", status)
	assert.True(t, reviewedAt.Valid)

	scored, err := p.scoreCandidates(ctx, testQueries, b)
	require.NoError(t, err)
	for _, candidate := range scored {
		assert.NotEqual(t, first.BusinessID, fromPgUUID(candidate.row.ID),
			"a rejected pair is not re-proposed inside the 90-day memory window")
	}
}

func insertAttributeRaw(t *testing.T, businessID uuid.UUID, source, key, value string) {
	t.Helper()
	_, err := testPool.Exec(context.Background(), `
		INSERT INTO business_attributes (business_id, source, key, label, value, raw)
		VALUES ($1, $2, $3, $3, $4, '{}')`, businessID, source, key, value)
	require.NoError(t, err)
}
