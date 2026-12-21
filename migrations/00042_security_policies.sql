-- +goose Up

-- A workspace's security policies. No row means the defaults: nothing
-- required, links and delegation allowed, no outbound content rules.
CREATE TABLE security_policies (
  tenant_id      uuid PRIMARY KEY REFERENCES tenants (id) ON DELETE CASCADE,
  require_2fa    boolean NOT NULL DEFAULT false,
  external_links boolean NOT NULL DEFAULT true,
  delegation     boolean NOT NULL DEFAULT true,
  dlp_rules      jsonb NOT NULL DEFAULT '[]',
  updated_at     timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE security_policies ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON security_policies USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON security_policies TO mailsail_app;

-- How a session was signed in (password, passkey, sso, ...): a session
-- from the workspace's identity provider has its second factor there.
ALTER TABLE sessions ADD COLUMN method text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE sessions DROP COLUMN method;
DROP TABLE security_policies;
