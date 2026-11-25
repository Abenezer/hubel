package etrade

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// MergeBusiness is the publish.MergeHook for the etrade-owned child tables. It
// runs inside the shared merge transaction, so a failure rolls the merge back.
func MergeBusiness(ctx context.Context, tx pgx.Tx, fromID, intoID uuid.UUID) error {
	if fromID == intoID {
		return nil
	}

	// A licence or manager cannot collide across businesses in practice
	// (license_number and main_guid are globally unique), but repointing is
	// still guarded so a future relaxed index cannot break a merge.
	if _, err := tx.Exec(ctx, `
		DELETE FROM business_licenses l
		USING business_licenses k
		WHERE l.business_id = $1 AND k.business_id = $2
		  AND (
		      (l.license_number IS NOT NULL AND l.license_number = k.license_number)
		      OR (l.main_guid IS NOT NULL AND l.main_guid = k.main_guid)
		  )`, fromID, intoID); err != nil {
		return fmt.Errorf("etrade merge: dedupe licences: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE business_licenses SET business_id = $2, updated_at = now() WHERE business_id = $1`,
		fromID, intoID); err != nil {
		return fmt.Errorf("etrade merge: repoint licences: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE business_managers SET business_id = $2, updated_at = now() WHERE business_id = $1`,
		fromID, intoID); err != nil {
		return fmt.Errorf("etrade merge: repoint managers: %w", err)
	}
	return nil
}
