-- +goose Up
-- Create memberships table for business ownership and roles
CREATE TABLE memberships (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL,
    user_id TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('owner', 'admin', 'editor', 'viewer')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Foreign key constraint
ALTER TABLE memberships
ADD CONSTRAINT fk_memberships_business_id
FOREIGN KEY (business_id) REFERENCES businesses(id);

-- Unique constraint on (business_id, user_id)
ALTER TABLE memberships
ADD CONSTRAINT uk_memberships_business_user
UNIQUE (business_id, user_id);

-- Index for business lookups (owner verification)
CREATE INDEX idx_memberships_business_id
ON memberships (business_id);

-- Index for user lookups
CREATE INDEX idx_memberships_user_id
ON memberships (user_id);

-- Index for role filtering
CREATE INDEX idx_memberships_role
ON memberships (role);

-- +goose Down
DROP INDEX IF EXISTS idx_memberships_role;
DROP INDEX IF EXISTS idx_memberships_user_id;
DROP INDEX IF EXISTS idx_memberships_business_id;
ALTER TABLE memberships DROP CONSTRAINT IF EXISTS uk_memberships_business_user;
ALTER TABLE memberships DROP CONSTRAINT IF EXISTS fk_memberships_business_id;
DROP TABLE IF EXISTS memberships;