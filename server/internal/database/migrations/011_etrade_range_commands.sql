-- +goose Up
-- Range mutations and surveys are journaled in crawl_commands. The API writes
-- range_* rows already consumed (they are audit entries, not worker work); the
-- worker consumes survey rows.
ALTER TABLE crawl_commands DROP CONSTRAINT IF EXISTS crawl_commands_command_check;
ALTER TABLE crawl_commands ADD CONSTRAINT crawl_commands_command_check
    CHECK (command IN ('start', 'pause', 'stop', 'retry', 'reindex',
                       'range_add', 'range_update', 'range_delete', 'survey'));

-- A range name is the idempotency key for seeding; concurrent creates must not
-- both succeed.
CREATE UNIQUE INDEX IF NOT EXISTS idx_etrade_crawl_ranges_name
    ON etrade_crawl_ranges (name);

-- +goose Down
DROP INDEX IF EXISTS idx_etrade_crawl_ranges_name;
DELETE FROM crawl_commands
WHERE command IN ('range_add', 'range_update', 'range_delete', 'survey');
ALTER TABLE crawl_commands DROP CONSTRAINT IF EXISTS crawl_commands_command_check;
ALTER TABLE crawl_commands ADD CONSTRAINT crawl_commands_command_check
    CHECK (command IN ('start', 'pause', 'stop', 'retry', 'reindex'));
