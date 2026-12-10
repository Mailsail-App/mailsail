-- +goose Up
-- Senders whose mail a mailbox files straight to Junk: a full address or
-- "@domain" for a whole domain, lowercased.
CREATE TABLE blocked_senders (
  id          uuid PRIMARY KEY,
  tenant_id   uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  mailbox_id  uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  address     text NOT NULL CHECK (address = lower(address) AND address LIKE '%@%' AND length(address) <= 254),
  created_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (mailbox_id, address)
);

ALTER TABLE blocked_senders ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON blocked_senders USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON blocked_senders TO mailsail_app;

-- +goose Down
DROP TABLE blocked_senders;
