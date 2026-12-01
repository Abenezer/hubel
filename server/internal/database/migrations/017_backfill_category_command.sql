-- +goose Up
-- The crawler page's Update data button queues a category rebuild for the
-- etrade worker, so the journal constraint must accept it.
ALTER TABLE crawl_commands DROP CONSTRAINT IF EXISTS crawl_commands_command_check;
ALTER TABLE crawl_commands ADD CONSTRAINT crawl_commands_command_check
    CHECK (command IN ('start', 'pause', 'stop', 'retry', 'reindex',
                       'range_add', 'range_update', 'range_delete', 'survey',
                       'backfill_categories'));

-- +goose Down
DELETE FROM crawl_commands WHERE command = 'backfill_categories';
ALTER TABLE crawl_commands DROP CONSTRAINT IF EXISTS crawl_commands_command_check;
ALTER TABLE crawl_commands ADD CONSTRAINT crawl_commands_command_check
    CHECK (command IN ('start', 'pause', 'stop', 'retry', 'reindex',
                       'range_add', 'range_update', 'range_delete', 'survey'));
