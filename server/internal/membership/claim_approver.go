package membership

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"hubel/server/internal/database"
)

// ClaimApprover performs the writes of an approved claim in one transaction:
// the owner membership, the claim status, the owner source link, and the owner
// phone row derived from the business's existing contact_phone. Keeping this
// behind an interface lets the review service stay storage-agnostic.
type ClaimApprover interface {
	ApproveClaim(ctx context.Context, claim *Claim, reviewedByUserID string) error
}

// PostgresClaimApprover is the transactional claim approval implementation.
type PostgresClaimApprover struct {
	pool *pgxpool.Pool
}

// NewPostgresClaimApprover creates a claim approver over the shared pool.
func NewPostgresClaimApprover(pool *pgxpool.Pool) *PostgresClaimApprover {
	return &PostgresClaimApprover{pool: pool}
}

var _ ClaimApprover = (*PostgresClaimApprover)(nil)

// ApproveClaim commits every approval write atomically. The owner source link
// and phone are idempotent so re-approval cannot duplicate or downgrade them.
func (a *PostgresClaimApprover) ApproveClaim(ctx context.Context, claim *Claim, reviewedByUserID string) error {
	if claim == nil {
		return fmt.Errorf("approve claim: nil claim")
	}

	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("approve claim %s: begin: %w", claim.ID, err)
	}
	defer func() {
		_ = tx.Rollback(ctx) // best-effort rollback
	}()

	q := database.New(tx)
	businessID := pgtype.UUID{Bytes: claim.BusinessID, Valid: true}

	if _, err := q.CreateMembership(ctx, database.CreateMembershipParams{
		BusinessID: businessID,
		UserID:     claim.RequesterUserID,
		Role:       string(RoleOwner),
	}); err != nil {
		return fmt.Errorf("approve claim %s: create membership: %w", claim.ID, err)
	}

	reviewer := pgtype.Text{}
	if reviewedByUserID != "" {
		reviewer = pgtype.Text{String: reviewedByUserID, Valid: true}
	}
	if _, err := q.UpdateMembershipClaimStatus(ctx, database.UpdateMembershipClaimStatusParams{
		ID:               pgtype.UUID{Bytes: claim.ID, Valid: true},
		Status:           "approved",
		ReviewedAt:       pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true},
		ReviewedByUserID: reviewer,
		RejectionReason:  pgtype.Text{},
	}); err != nil {
		return fmt.Errorf("approve claim %s: update status: %w", claim.ID, err)
	}

	if err := q.UpsertOwnerClaimSource(ctx, businessID); err != nil {
		return fmt.Errorf("approve claim %s: link owner source: %w", claim.ID, err)
	}
	if err := q.EnsureOwnerPhone(ctx, businessID); err != nil {
		return fmt.Errorf("approve claim %s: ensure owner phone: %w", claim.ID, err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("approve claim %s: commit: %w", claim.ID, err)
	}
	return nil
}
