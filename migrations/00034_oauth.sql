-- +goose Up
-- Apps that connect to the MCP endpoint by signing in (OAuth 2.1) instead
-- of with an API key. Apps register themselves (RFC 7591), so a name here
-- is only what the app calls itself; no workspace owns the row.
CREATE TABLE oauth_clients (
  id            uuid PRIMARY KEY,
  name          text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
  redirect_uris text[] NOT NULL CHECK (cardinality(redirect_uris) BETWEEN 1 AND 10),
  -- none (a public client), client_secret_post or client_secret_basic.
  auth_method   text NOT NULL CHECK (auth_method IN ('none', 'client_secret_post', 'client_secret_basic')),
  secret_hash   bytea,
  created_at    timestamptz NOT NULL DEFAULT now(),
  -- When somebody last approved it; apps nobody did are deleted.
  last_used_at  timestamptz,
  CHECK ((auth_method = 'none') = (secret_hash IS NULL))
);

-- An approved app is a credential of kind 'oauth': its scopes are what the
-- user allowed, and deleting it ends every token below.
ALTER TABLE credentials DROP CONSTRAINT credentials_kind_check;
ALTER TABLE credentials ADD CONSTRAINT credentials_kind_check
  CHECK (kind IN ('passkey', 'app_password', 'api_key', 'device_key', 'oauth'));
ALTER TABLE credentials ADD COLUMN oauth_client_id uuid REFERENCES oauth_clients (id) ON DELETE CASCADE;
CREATE INDEX credentials_oauth_client_idx ON credentials (oauth_client_id) WHERE oauth_client_id IS NOT NULL;

-- One-time codes, access tokens and refresh tokens; only SHA-256 hashes.
CREATE TABLE oauth_codes (
  id             uuid PRIMARY KEY,
  tenant_id      uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  user_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  client_id      uuid NOT NULL REFERENCES oauth_clients (id) ON DELETE CASCADE,
  code_hash      bytea NOT NULL UNIQUE,
  redirect_uri   text NOT NULL,
  code_challenge text NOT NULL,
  scopes         text[] NOT NULL,
  expires_at     timestamptz NOT NULL,
  -- Set once exchanged, so that a code used twice ends what it gave.
  used_at        timestamptz,
  credential_id  uuid REFERENCES credentials (id) ON DELETE CASCADE,
  created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX oauth_codes_expires_idx ON oauth_codes (expires_at);

CREATE TABLE oauth_tokens (
  id            uuid PRIMARY KEY,
  tenant_id     uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  credential_id uuid NOT NULL REFERENCES credentials (id) ON DELETE CASCADE,
  kind          text NOT NULL CHECK (kind IN ('access', 'refresh')),
  token_hash    bytea NOT NULL UNIQUE,
  expires_at    timestamptz NOT NULL,
  -- For refresh tokens: when it was exchanged for the next one.
  used_at       timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX oauth_tokens_credential_idx ON oauth_tokens (credential_id);
CREATE INDEX oauth_tokens_expires_idx ON oauth_tokens (expires_at);

ALTER TABLE oauth_codes ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON oauth_codes USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON oauth_codes TO mailsail_app;
ALTER TABLE oauth_tokens ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON oauth_tokens USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON oauth_tokens TO mailsail_app;

-- +goose Down
DROP TABLE oauth_tokens;
DROP TABLE oauth_codes;
DELETE FROM credentials WHERE kind = 'oauth';
ALTER TABLE credentials DROP COLUMN oauth_client_id;
ALTER TABLE credentials DROP CONSTRAINT credentials_kind_check;
ALTER TABLE credentials ADD CONSTRAINT credentials_kind_check
  CHECK (kind IN ('passkey', 'app_password', 'api_key', 'device_key'));
DROP TABLE oauth_clients;
