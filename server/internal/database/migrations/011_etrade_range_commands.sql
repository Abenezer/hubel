-- +goose Up
-- Range mutations and surveys are journaled in crawl_commands. The API writes
-- range_* rows already consumed (they are audit entries, not worker work); the
-- worker consumes survey rows.
ALTER TABLE crawl_commands DROP CONSTRAINT IF EXISTS crawl_commands_command_check;
ALTER TABLE crawl_commands ADD CONSTRAINT crawl_commands_command_check
    CHECK (command IN ('start', 'pause', 'stop', 'retry', 'reindex',
                       'range_add', 'range_update', 'range_delete', 'survey'));

-- +goose Down
DELETE FROM crawl_commands
WHERE command IN ('range_add', 'range_update', 'range_delete', 'survey');
ALTER TABLE crawl_commands DROP CONSTRAINT IF EXISTS crawl_commands_command_check;
ALTER TABLE crawl_commands ADD CONSTRAINT crawl_commands_command_check
    CHECK (command IN ('start', 'pause', 'stop', 'retry', 'reindex'));
