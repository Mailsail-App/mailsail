-- +goose Up
-- A deleted workspace can be restored for 30 days, then everything in it
-- is purged. While deleted nobody can sign in and its mail is refused.
ALTER TABLE tenants DROP CONSTRAINT tenants_status_check;
ALTER TABLE tenants ADD CONSTRAINT tenants_status_check
  CHECK (status IN ('active', 'suspended', 'read_only', 'deleted'));
ALTER TABLE tenants ADD COLUMN deleted_at timestamptz;

-- Exports of all of a workspace's data, kept for 7 days.
CREATE TABLE exports (
  id           uuid PRIMARY KEY,
  tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  requested_by uuid REFERENCES users (id) ON DELETE SET NULL,
  status       text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'done', 'failed')),
  storage_key  text,
  size         bigint NOT NULL DEFAULT 0,
  error        text NOT NULL DEFAULT '',
  created_at   timestamptz NOT NULL DEFAULT now(),
  finished_at  timestamptz,
  expires_at   timestamptz
);
CREATE INDEX exports_tenant_idx ON exports (tenant_id, created_at DESC);
-- One export at a time per workspace.
CREATE UNIQUE INDEX exports_active_key ON exports (tenant_id) WHERE status IN ('queued', 'running');

ALTER TABLE exports ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON exports USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON exports TO mailsail_app;

-- +goose Down
DROP TABLE exports;
ALTER TABLE tenants DROP COLUMN deleted_at;
ALTER TABLE tenants DROP CONSTRAINT tenants_status_check;
ALTER TABLE tenants ADD CONSTRAINT tenants_status_check CHECK (status IN ('active', 'suspended', 'read_only'));
