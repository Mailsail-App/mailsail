-- +goose Up
-- Single sign-on through the workspace's OpenID Connect identity
-- provider, and provisioning from its directory over SCIM 2.0.
CREATE TABLE sso_settings (
  tenant_id            uuid PRIMARY KEY REFERENCES tenants (id) ON DELETE CASCADE,
  issuer               text NOT NULL CHECK (length(issuer) <= 500),
  client_id            text NOT NULL CHECK (length(client_id) <= 500),
  -- Sealed with the master key; NULL for a public client (PKCE only).
  client_secret_sealed bytea,
  -- Password and passkey sign-in refused for everyone but owners.
  enforced             boolean NOT NULL DEFAULT false,
  -- Someone the provider vouches for, with an address on one of the
  -- workspace's domains, is added on first sign-in.
  auto_create          boolean NOT NULL DEFAULT false,
  -- The SCIM bearer token, hashed; NULL when provisioning is off.
  scim_token_hash      bytea UNIQUE,
  scim_token_hint      text NOT NULL DEFAULT '',
  created_at           timestamptz NOT NULL DEFAULT now(),
  updated_at           timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE sso_settings ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON sso_settings USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON sso_settings TO mailsail_app;

-- The identity provider's id for a user or group it provisioned.
ALTER TABLE users ADD COLUMN external_id text CHECK (length(external_id) <= 500);
ALTER TABLE groups ADD COLUMN external_id text CHECK (length(external_id) <= 500);
CREATE UNIQUE INDEX users_external_id_key ON users (tenant_id, external_id) WHERE external_id IS NOT NULL;
CREATE UNIQUE INDEX groups_external_id_key ON groups (tenant_id, external_id) WHERE external_id IS NOT NULL;

-- +goose Down
DROP INDEX groups_external_id_key;
DROP INDEX users_external_id_key;
ALTER TABLE groups DROP COLUMN external_id;
ALTER TABLE users DROP COLUMN external_id;
DROP TABLE sso_settings;
