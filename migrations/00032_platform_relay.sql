-- +goose Up
-- A hosted server can send every workspace's mail through one relay of its
-- own (MAILSAIL_PLATFORM_SES_*). Each workspace has a row for it, so jobs
-- and domains refer to it like any relay, but its settings are the
-- server's: config_enc is empty.
ALTER TABLE sender_providers ADD COLUMN platform boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX sender_providers_platform_key ON sender_providers (tenant_id) WHERE platform;

-- Its delivery events come to one webhook for all workspaces and are
-- matched by the relay's message id alone.
CREATE INDEX outbound_jobs_provider_msg_id_idx ON outbound_jobs (provider_msg_id) WHERE provider_msg_id IS NOT NULL;

-- +goose Down
DROP INDEX outbound_jobs_provider_msg_id_idx;
DELETE FROM sender_providers WHERE platform;
ALTER TABLE sender_providers DROP COLUMN platform;
