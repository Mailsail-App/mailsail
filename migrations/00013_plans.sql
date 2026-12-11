-- +goose Up
-- A workspace's sending can be paused: automatically, when its bounce or
-- complaint rate threatens the relays' reputation, or by an operator.
-- Only an operator (or, on a self-hosted install, an admin) resumes it.
ALTER TABLE tenants
  ADD COLUMN sending_paused_at     timestamptz,
  ADD COLUMN sending_paused_reason text NOT NULL DEFAULT '',
  -- Rates are measured from here after sending is resumed, so mail sent
  -- before the pause does not pause it again at once.
  ADD COLUMN sending_resumed_at    timestamptz;

-- Per-user counts for the limit on new workspaces.
CREATE INDEX outbound_jobs_user_day_idx ON outbound_jobs (user_id, created_at);
-- Bounce and complaint rates over the last week.
CREATE INDEX delivery_events_tenant_time_idx ON delivery_events (tenant_id, occurred_at);

-- +goose Down
DROP INDEX delivery_events_tenant_time_idx;
DROP INDEX outbound_jobs_user_day_idx;
ALTER TABLE tenants DROP COLUMN sending_resumed_at, DROP COLUMN sending_paused_reason, DROP COLUMN sending_paused_at;
