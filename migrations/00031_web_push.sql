-- +goose Up
-- Where to push a signed-in browser (Web Push, RFC 8030): one row per
-- browser subscription and web session, so signing that session out stops
-- its notifications. A browser signed in to several accounts has the same
-- endpoint once for each. p256dh and auth are the browser's keys (RFC
-- 8291); the payload is encrypted to them, so only the browser can read
-- it, not its push service.
CREATE TABLE web_push_subscriptions (
  id         uuid PRIMARY KEY,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  session_id uuid NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
  endpoint   text NOT NULL,
  p256dh     bytea NOT NULL,
  auth       bytea NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (session_id, endpoint)
);
CREATE INDEX web_push_subscriptions_user_idx ON web_push_subscriptions (user_id);
CREATE INDEX web_push_subscriptions_tenant_idx ON web_push_subscriptions (tenant_id);

ALTER TABLE web_push_subscriptions ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON web_push_subscriptions USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON web_push_subscriptions TO mailsail_app;

-- +goose Down
DROP TABLE web_push_subscriptions;
