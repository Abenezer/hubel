-- +goose Up
-- Pre-spine manual rows keep their only phone in businesses.contact_phone.
-- Backfill it into business_phones so identity blocking and source updates can
-- see it, and make sure the corresponding manual/owner link exists.

WITH candidates AS (
    SELECT b.id,
           btrim(b.contact_phone) AS number,
           regexp_replace(b.contact_phone, '\D', '', 'g') AS normalized,
           CASE
               WHEN EXISTS (
                   SELECT 1 FROM memberships m
                   WHERE m.business_id = b.id AND m.role = 'owner'
               ) THEN 'owner'
               ELSE 'manual'
           END AS source
    FROM businesses b
    WHERE b.contact_phone IS NOT NULL
      AND btrim(b.contact_phone) <> ''
      AND regexp_replace(b.contact_phone, '\D', '', 'g') <> ''
      AND NOT EXISTS (
          SELECT 1 FROM business_phones p
          WHERE p.business_id = b.id
            AND (
                regexp_replace(COALESCE(p.normalized, ''), '\D', '', 'g')
                    = regexp_replace(b.contact_phone, '\D', '', 'g')
                OR (
                    length(regexp_replace(b.contact_phone, '\D', '', 'g')) >= 9
                    AND right(regexp_replace(COALESCE(p.normalized, ''), '\D', '', 'g'), 9)
                        = right(regexp_replace(b.contact_phone, '\D', '', 'g'), 9)
                )
            )
      )
)
INSERT INTO business_phones (
    business_id, source, kind, number, normalized, is_primary, created_at, updated_at
)
SELECT c.id,
       c.source,
       'other',
       c.number,
       c.normalized,
       NOT EXISTS (
           SELECT 1 FROM business_phones p
           WHERE p.business_id = c.id AND p.is_primary
       ),
       now(),
       now()
FROM candidates c
ON CONFLICT DO NOTHING;

WITH linked_businesses AS (
    SELECT b.id,
           CASE
               WHEN EXISTS (
                   SELECT 1 FROM memberships m
                   WHERE m.business_id = b.id AND m.role = 'owner'
               ) THEN 'owner'
               ELSE 'manual'
           END AS source
    FROM businesses b
    WHERE b.contact_phone IS NOT NULL
      AND btrim(b.contact_phone) <> ''
      AND regexp_replace(b.contact_phone, '\D', '', 'g') <> ''
      AND (
          b.data_source = 'manual'
          OR EXISTS (
              SELECT 1 FROM memberships m
              WHERE m.business_id = b.id AND m.role = 'owner'
          )
      )
)
INSERT INTO business_sources (
    business_id, source, trust_rank_at_link, link_method, first_linked_at,
    last_synced_at, status
)
SELECT lb.id, lb.source, sr.trust_rank, 'manual', now(), now(), 'active'
FROM linked_businesses lb
JOIN source_registry sr ON sr.source = lb.source
ON CONFLICT (business_id, source) DO NOTHING;

-- +goose Down
-- Remove only the rows this migration could have created: a manual/owner
-- business_phones row whose number and normalized value still match the
-- business's contact_phone. Source-link rows are left in place; they remain
-- valid attribution and migration 005 owns their lifecycle.
DELETE FROM business_phones p
USING businesses b
WHERE p.business_id = b.id
  AND p.source IN ('owner', 'manual')
  AND p.kind = 'other'
  AND b.contact_phone IS NOT NULL
  AND p.number = btrim(b.contact_phone)
  AND p.normalized = regexp_replace(b.contact_phone, '\D', '', 'g');
