-- +goose Up
CREATE TABLE businesses (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tin VARCHAR(50) NOT NULL,
    registered_name VARCHAR(255) NOT NULL,
    trade_name VARCHAR(255),
    business_type VARCHAR(50) NOT NULL,
    operational_status VARCHAR(20) NOT NULL DEFAULT 'active',
    registration_date DATE NOT NULL,
    address TEXT NOT NULL,
    contact_phone VARCHAR(20),
    contact_email VARCHAR(100),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ,

    CONSTRAINT chk_business_type CHECK (
        business_type IN (
            'sole_proprietorship',
            'partnership',
            'private_limited_company',
            'cooperative',
            'ngo',
            'government_entity'
        )
    ),
    CONSTRAINT chk_operational_status CHECK (
        operational_status IN ('active', 'inactive', 'suspended', 'closed')
    ),
    CONSTRAINT chk_contact_method CHECK (
        contact_phone IS NOT NULL OR contact_email IS NOT NULL
    )
);

CREATE UNIQUE INDEX idx_businesses_tin
    ON businesses(tin)
    WHERE deleted_at IS NULL;

CREATE INDEX idx_businesses_operational_status
    ON businesses(operational_status)
    WHERE deleted_at IS NULL;

CREATE INDEX idx_businesses_created_at
    ON businesses(created_at);

CREATE INDEX idx_businesses_registration_date
    ON businesses(registration_date);

CREATE OR REPLACE FUNCTION update_updated_at_column() RETURNS TRIGGER AS 'BEGIN NEW.updated_at = NOW(); RETURN NEW; END;' LANGUAGE plpgsql;

CREATE TRIGGER update_businesses_updated_at
    BEFORE UPDATE ON businesses
    FOR EACH ROW
    EXECUTE FUNCTION update_updated_at_column();

-- +goose Down
DROP TRIGGER IF EXISTS update_businesses_updated_at ON businesses;
DROP FUNCTION IF EXISTS update_updated_at_column;
DROP TABLE IF EXISTS businesses;