-- +goose Up
-- One-time codes the web client shows as a QR code to sign a phone in.
CREATE TABLE device_pairings (
  id          uuid PRIMARY KEY,
  tenant_id   uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  -- SHA-256 of the code; the code itself is shown once.
  code_hash   bytea NOT NULL UNIQUE,
  expires_at  timestamptz NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX device_pairings_user_idx ON device_pairings (user_id);

ALTER TABLE device_pairings ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON device_pairings USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON device_pairings TO mailsail_app;

-- Where to push a signed-in device: one row per device key. token is the
-- push relay's sealed handle, never the raw APNs / FCM token; previews are
-- encrypted to public_key (X25519, HPKE) before they leave the server.
CREATE TABLE push_registrations (
  id            uuid PRIMARY KEY,
  tenant_id     uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  credential_id uuid NOT NULL UNIQUE REFERENCES credentials (id) ON DELETE CASCADE,
  user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  platform      text NOT NULL CHECK (platform IN ('apns', 'fcm', 'unifiedpush')),
  token         text NOT NULL CHECK (length(token) <= 4096),
  relay_url     text NOT NULL,
  public_key    bytea NOT NULL CHECK (length(public_key) = 32),
  environment   text NOT NULL DEFAULT 'production' CHECK (environment IN ('production', 'sandbox')),
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX push_registrations_user_idx ON push_registrations (user_id);

ALTER TABLE push_registrations ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON push_registrations USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON push_registrations TO mailsail_app;

-- +goose Down
DROP TABLE push_registrations;
DROP TABLE device_pairings;
