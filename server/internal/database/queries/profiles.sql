-- name: CreateProfile :one
INSERT INTO profiles (
    business_id,
    publish_status,
    headline,
    description,
    website_url,
    public_phone,
    public_email,
    public_address,
    service_categories,
    opening_hours,
    completion_percent,
    completion_sections_completed,
    completion_updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13
) RETURNING *;

-- name: GetProfileByBusinessID :one
SELECT * FROM profiles
WHERE business_id = $1;

-- name: UpsertProfile :one
INSERT INTO profiles (
    business_id,
    publish_status,
    headline,
    description,
    website_url,
    public_phone,
    public_email,
    public_address,
    service_categories,
    opening_hours,
    completion_percent,
    completion_sections_completed,
    completion_updated_at,
    updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, NOW()
) ON CONFLICT (business_id) DO UPDATE SET
    publish_status = EXCLUDED.publish_status,
    published_at = CASE WHEN EXCLUDED.publish_status = 'published' AND profiles.publish_status = 'draft' THEN NOW() ELSE profiles.published_at END,
    headline = EXCLUDED.headline,
    description = EXCLUDED.description,
    website_url = EXCLUDED.website_url,
    public_phone = EXCLUDED.public_phone,
    public_email = EXCLUDED.public_email,
    public_address = EXCLUDED.public_address,
    service_categories = EXCLUDED.service_categories,
    opening_hours = EXCLUDED.opening_hours,
    completion_percent = EXCLUDED.completion_percent,
    completion_sections_completed = EXCLUDED.completion_sections_completed,
    completion_updated_at = EXCLUDED.completion_updated_at,
    updated_at = NOW()
RETURNING *;

-- name: UpdateProfilePublishStatus :one
UPDATE profiles
SET
    publish_status = $2,
    published_at = CASE WHEN $2 = 'published' AND publish_status = 'draft' THEN NOW() ELSE published_at END,
    updated_at = NOW()
WHERE business_id = $1
RETURNING *;

-- name: UpdateProfileCompletion :one
UPDATE profiles
SET
    completion_percent = $2,
    completion_sections_completed = $3,
    completion_updated_at = NOW(),
    updated_at = NOW()
WHERE business_id = $1
RETURNING *;

-- name: DeleteProfile :exec
DELETE FROM profiles
WHERE business_id = $1;

-- name: GetPublishedProfiles :many
SELECT * FROM profiles
WHERE publish_status = 'published'
ORDER BY published_at DESC;