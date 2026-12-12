-- +goose Up
-- One-time links that sign a new workspace's owner in straight after
-- sign-up. Only the SHA-256 of the token is kept.
CREATE TABLE sign_in_links (
  id          uuid PRIMARY KEY,
  tenant_id   uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  token_hash  bytea NOT NULL UNIQUE,
  expires_at  timestamptz NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sign_in_links_user_idx ON sign_in_links (user_id);

ALTER TABLE sign_in_links ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON sign_in_links USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON sign_in_links TO mailsail_app;

-- +goose Down
DROP TABLE sign_in_links;
