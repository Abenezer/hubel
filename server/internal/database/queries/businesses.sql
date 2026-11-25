-- name: CreateBusiness :one
INSERT INTO businesses (
    tin,
    registered_name,
    trade_name,
    business_type,
    operational_status,
    registration_date,
    address,
    contact_phone,
    contact_email
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
) RETURNING id, tin, registered_name, trade_name, business_type, operational_status, registration_date, address, contact_phone, contact_email, created_at, updated_at, deleted_at, website, data_source, source_synced_at, quality_flags, merged_into, normalized_name, registered_name_am, source_reg_no, paid_up_capital;

-- name: SetBusinessNormalizedName :exec
UPDATE businesses
SET normalized_name = NULLIF(@normalized_name::text, '')
WHERE id = @id;

-- name: GetBusinessByID :one
SELECT id, tin, registered_name, trade_name, business_type, operational_status, registration_date, address, contact_phone, contact_email, created_at, updated_at, deleted_at, website, data_source, source_synced_at, quality_flags, merged_into, normalized_name, registered_name_am, source_reg_no, paid_up_capital
FROM businesses
WHERE id = $1 AND deleted_at IS NULL;

-- name: GetBusinessByTIN :one
SELECT id, tin, registered_name, trade_name, business_type, operational_status, registration_date, address, contact_phone, contact_email, created_at, updated_at, deleted_at, website, data_source, source_synced_at, quality_flags, merged_into, normalized_name, registered_name_am, source_reg_no, paid_up_capital
FROM businesses
WHERE tin = $1 AND tin IS NOT NULL AND deleted_at IS NULL;

-- name: UpdateBusiness :one
UPDATE businesses
SET
    registered_name = $2,
    trade_name = $3,
    business_type = $4,
    operational_status = $5,
    registration_date = $6,
    address = $7,
    contact_phone = $8,
    contact_email = $9,
    updated_at = NOW()
WHERE id = $1 AND updated_at = $10 AND deleted_at IS NULL
RETURNING id, tin, registered_name, trade_name, business_type, operational_status, registration_date, address, contact_phone, contact_email, created_at, updated_at, deleted_at, website, data_source, source_synced_at, quality_flags, merged_into, normalized_name, registered_name_am, source_reg_no, paid_up_capital;

-- name: SoftDeleteBusiness :exec
UPDATE businesses
SET deleted_at = NOW(), updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL;

-- name: ListBusinesses :many
SELECT id, tin, registered_name, trade_name, business_type, operational_status, registration_date, address, contact_phone, contact_email, created_at, updated_at, deleted_at, website, data_source, source_synced_at, quality_flags, merged_into, normalized_name, registered_name_am, source_reg_no, paid_up_capital
FROM businesses
WHERE
    (@include_deleted::boolean OR deleted_at IS NULL) AND
    merged_into IS NULL AND
    (@operational_status::text IS NULL OR @operational_status = '' OR operational_status = @operational_status)
ORDER BY created_at DESC
LIMIT $1 OFFSET $2;

-- name: CountBusinesses :one
SELECT COUNT(*)
FROM businesses
WHERE
    (@include_deleted::boolean OR deleted_at IS NULL) AND
    merged_into IS NULL AND
    (@operational_status::text IS NULL OR @operational_status = '' OR operational_status = @operational_status);

-- name: BulkCreateBusinesses :copyfrom
INSERT INTO businesses (
    tin,
    registered_name,
    trade_name,
    business_type,
    operational_status,
    registration_date,
    address,
    contact_phone,
    contact_email
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9);
