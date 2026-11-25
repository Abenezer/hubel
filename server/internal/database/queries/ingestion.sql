-- name: ListBusinessSources :many
SELECT business_id, source
FROM business_sources
WHERE business_id = ANY($1::uuid[])
ORDER BY business_id, source;
