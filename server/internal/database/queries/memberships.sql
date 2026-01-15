-- name: CreateMembership :one
INSERT INTO memberships (
    business_id,
    user_id,
    role
) VALUES (
    $1, $2, $3
) RETURNING *;

-- name: GetMembershipByID :one
SELECT * FROM memberships
WHERE id = $1;

-- name: GetMembershipByBusinessAndUser :one
SELECT * FROM memberships
WHERE business_id = $1 AND user_id = $2;

-- name: GetMembershipsByBusiness :many
SELECT * FROM memberships
WHERE business_id = $1
ORDER BY created_at DESC;

-- name: GetMembershipsByUser :many
SELECT * FROM memberships
WHERE user_id = $1
ORDER BY created_at DESC;

-- name: GetMembershipsByBusinessAndRole :many
SELECT * FROM memberships
WHERE business_id = $1 AND role = $2
ORDER BY created_at DESC;

-- name: UpdateMembershipRole :one
UPDATE memberships
SET role = $2
WHERE id = $1
RETURNING *;

-- name: DeleteMembership :exec
DELETE FROM memberships
WHERE id = $1;

-- name: DeleteMembershipsByBusiness :exec
DELETE FROM memberships
WHERE business_id = $1;