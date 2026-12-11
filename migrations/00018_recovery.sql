-- +goose Up
-- A personal address outside the workspace for password recovery and
-- notices. It counts only once its owner has followed the link sent to it.
ALTER TABLE users
  ADD COLUMN recovery_email             text CHECK (recovery_email = lower(recovery_email) AND recovery_email LIKE '%@%' AND length(recovery_email) <= 254),
  ADD COLUMN recovery_email_verified_at timestamptz;

-- How many people the workspace's team has, as given at sign-up ("1",
-- "2-10", …); for the operators' information only.
ALTER TABLE tenants ADD COLUMN team_size text CHECK (length(team_size) <= 20);

-- One-time links: confirming a recovery address, and resetting a password.
-- Only the SHA-256 of the token is kept.
CREATE TABLE recovery_tokens (
  id          uuid PRIMARY KEY,
  tenant_id   uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  kind        text NOT NULL CHECK (kind IN ('verify', 'reset')),
  token_hash  bytea NOT NULL UNIQUE,
  -- For "verify": the address being confirmed.
  email       text NOT NULL,
  expires_at  timestamptz NOT NULL,
  used_at     timestamptz,
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX recovery_tokens_user_idx ON recovery_tokens (user_id, kind, created_at);

ALTER TABLE recovery_tokens ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON recovery_tokens USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON recovery_tokens TO mailsail_app;

-- +goose Down
DROP TABLE recovery_tokens;
ALTER TABLE tenants DROP COLUMN team_size;
ALTER TABLE users DROP COLUMN recovery_email_verified_at, DROP COLUMN recovery_email;
