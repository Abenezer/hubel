-- +goose Up
-- Create profiles table for business onboarding profile data
CREATE TABLE profiles (
    business_id UUID PRIMARY KEY,
    publish_status TEXT NOT NULL CHECK (publish_status IN ('draft', 'published')) DEFAULT 'draft',
    published_at TIMESTAMPTZ,

    -- Profile content fields
    headline TEXT,
    description TEXT,
    website_url TEXT,
    public_phone TEXT,
    public_email TEXT,
    public_address TEXT,
    service_categories TEXT[],
    opening_hours JSONB,

    -- Completion snapshot fields
    completion_percent INT NOT NULL DEFAULT 0 CHECK (completion_percent >= 0 AND completion_percent <= 100),
    completion_sections_completed TEXT[] NOT NULL DEFAULT '{}',
    completion_updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    -- Timestamps
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Foreign key constraint (1:1 relationship with businesses)
ALTER TABLE profiles
ADD CONSTRAINT fk_profiles_business_id
FOREIGN KEY (business_id) REFERENCES businesses(id);

-- Index for publish status filtering
CREATE INDEX idx_profiles_publish_status
ON profiles (publish_status);

-- Index for completion percent (for publish gating queries)
CREATE INDEX idx_profiles_completion_percent
ON profiles (completion_percent);

-- Index for updated_at (for retention/cleanup)
CREATE INDEX idx_profiles_updated_at
ON profiles (updated_at);

-- +goose Down
DROP INDEX IF EXISTS idx_profiles_updated_at;
DROP INDEX IF EXISTS idx_profiles_completion_percent;
DROP INDEX IF EXISTS idx_profiles_publish_status;
ALTER TABLE profiles DROP CONSTRAINT IF EXISTS fk_profiles_business_id;
DROP TABLE IF EXISTS profiles;