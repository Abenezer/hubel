-- +goose Up
-- Create membership_claims table for business claim requests
CREATE TABLE membership_claims (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL,
    requester_user_id TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending', 'approved', 'rejected', 'revoked')),
    requested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    reviewed_at TIMESTAMPTZ,
    reviewed_by_user_id TEXT,
    rejection_reason TEXT,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Foreign key constraint
ALTER TABLE membership_claims
ADD CONSTRAINT fk_membership_claims_business_id
FOREIGN KEY (business_id) REFERENCES businesses(id);

-- Unique index for active claims (only one active claim per business)
CREATE UNIQUE INDEX idx_membership_claims_active_business
ON membership_claims (business_id)
WHERE status IN ('pending', 'approved');

-- Index for requester lookups
CREATE INDEX idx_membership_claims_requester_user_id
ON membership_claims (requester_user_id);

-- Index for status filtering
CREATE INDEX idx_membership_claims_status
ON membership_claims (status);

-- Index for business lookups
CREATE INDEX idx_membership_claims_business_id
ON membership_claims (business_id);

-- +goose Down
DROP INDEX IF EXISTS idx_membership_claims_business_id;
DROP INDEX IF EXISTS idx_membership_claims_status;
DROP INDEX IF EXISTS idx_membership_claims_requester_user_id;
DROP INDEX IF EXISTS idx_membership_claims_active_business;
ALTER TABLE membership_claims DROP CONSTRAINT IF EXISTS fk_membership_claims_business_id;
DROP TABLE IF EXISTS membership_claims;