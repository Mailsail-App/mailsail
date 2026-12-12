-- +goose Up
-- An upload import may be several files sent as one stream (.mbox, .eml,
-- .zip such as Google Takeout, .ics, .vcf): files lists their names and
-- sizes in order. Besides mail, a Takeout zip brings calendar events,
-- contacts and Drive files; counts holds how many of each were imported,
-- skipped and failed.
ALTER TABLE mail_imports
  ADD COLUMN files  jsonb NOT NULL DEFAULT '[]',
  ADD COLUMN counts jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE mail_imports DROP COLUMN files, DROP COLUMN counts;
