-- name: CreateMembershipClaim :one
INSERT INTO membership_claims (
    business_id,
    requester_user_id,
    status,
    requested_at
) VALUES (
    $1, $2, $3, $4
) RETURNING *;

-- name: GetMembershipClaimByID :one
SELECT * FROM membership_claims
WHERE id = $1;

-- name: GetMembershipClaimByBusinessID :one
SELECT * FROM membership_claims
WHERE business_id = $1 AND status IN ('pending', 'approved')
ORDER BY requested_at DESC
LIMIT 1;

-- name: GetMembershipClaimsByRequester :many
SELECT * FROM membership_claims
WHERE requester_user_id = $1
ORDER BY requested_at DESC;

-- name: GetMembershipClaimsByStatus :many
SELECT * FROM membership_claims
WHERE status = $1
ORDER BY requested_at DESC;

-- name: UpdateMembershipClaimStatus :one
UPDATE membership_claims
SET
    status = $2,
    reviewed_at = $3,
    reviewed_by_user_id = $4,
    rejection_reason = $5,
    updated_at = NOW()
WHERE id = $1
RETURNING *;

-- name: RevokeMembershipClaim :one
UPDATE membership_claims
SET
    status = 'revoked',
    revoked_at = NOW(),
    updated_at = NOW()
WHERE id = $1
RETURNING *;

-- name: DeleteMembershipClaim :exec
DELETE FROM membership_claims
WHERE id = $1;