-- +goose Up
-- Supporting indexes for the shared publisher's identity blocking.
--
-- The blocking predicates must be indexable on their own. Combining them in a
-- single OR (the pre-fix query) forces a sequential scan of businesses for every
-- record, so the publisher runs exact phone and domain blocking separately from
-- trigram name blocking.

-- Exact-phone blocking compares the last nine digits of a stored number.
CREATE INDEX IF NOT EXISTS idx_business_phones_normalized_last9
    ON business_phones (right(normalized, 9));

-- Exact-domain blocking strips the scheme, "www.", path, and query in SQL. The
-- expression must match the query exactly for the planner to use the index.
CREATE INDEX IF NOT EXISTS idx_businesses_website_domain
    ON businesses (split_part(split_part(lower(regexp_replace(website, '^https?://(www\.)?', '')), '/', 1), '?', 1));

-- The live TIN lookup uses the existing partial unique index. Deleted rows are
-- outside that index, so the rare deleted-TIN probe needs its own support.
CREATE INDEX IF NOT EXISTS idx_businesses_tin_lookup
    ON businesses (tin);

-- +goose Down
DROP INDEX IF EXISTS idx_businesses_tin_lookup;
DROP INDEX IF EXISTS idx_businesses_website_domain;
DROP INDEX IF EXISTS idx_business_phones_normalized_last9;
