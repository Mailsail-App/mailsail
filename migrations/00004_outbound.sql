-- +goose Up

-- A relay can receive (M2), send (M3) or both. is_default marks the relay
-- that sends the workspace's mail; only an outbound relay can be default.
ALTER TABLE sender_providers ADD COLUMN outbound boolean NOT NULL DEFAULT false;
ALTER TABLE sender_providers ADD CONSTRAINT sender_providers_default_outbound CHECK (NOT is_default OR outbound);

-- Recipients a workspace may send to per UTC day. NULL means the
-- installation default (MAILSAIL_SEND_DAILY_LIMIT; none on self-hosted
-- installs unless set).
ALTER TABLE tenants ADD COLUMN daily_send_limit integer CHECK (daily_send_limit > 0);

-- One submitted message on its way out through one relay. The job is the
-- unit of idempotency: once it is sent it is never sent again.
CREATE TABLE outbound_jobs (
  id              uuid PRIMARY KEY,
  tenant_id       uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  mailbox_id      uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  -- The copy in the sender's Sent folder (NULL once it is deleted).
  message_id      uuid REFERENCES messages (id) ON DELETE SET NULL,
  provider_id     uuid REFERENCES sender_providers (id) ON DELETE SET NULL,
  user_id         uuid REFERENCES users (id) ON DELETE SET NULL,
  mail_from       text NOT NULL,
  recipients      text[] NOT NULL CHECK (cardinality(recipients) BETWEEN 1 AND 50),
  raw_blob_id     uuid NOT NULL REFERENCES blobs (id),
  message_id_hdr  text NOT NULL,
  status          text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'sending', 'sent', 'failed', 'cancelled')),
  attempts        integer NOT NULL DEFAULT 0,
  next_attempt_at timestamptz,
  -- While status is 'sending', no other worker may send until the lease
  -- runs out (a worker that died mid-send).
  lease_until     timestamptz,
  provider_msg_id text,
  last_error      text NOT NULL DEFAULT '',
  trace_id        text NOT NULL DEFAULT '',
  created_at      timestamptz NOT NULL DEFAULT now(),
  sent_at         timestamptz,
  finished_at     timestamptz
);
CREATE INDEX outbound_jobs_tenant_day_idx ON outbound_jobs (tenant_id, created_at);
CREATE INDEX outbound_jobs_message_idx ON outbound_jobs (message_id);
CREATE UNIQUE INDEX outbound_jobs_provider_msg_key ON outbound_jobs (provider_id, provider_msg_id) WHERE provider_msg_id IS NOT NULL;

CREATE TABLE delivery_events (
  id              uuid PRIMARY KEY,
  tenant_id       uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  outbound_job_id uuid NOT NULL REFERENCES outbound_jobs (id) ON DELETE CASCADE,
  recipient       text NOT NULL,
  type            text NOT NULL CHECK (type IN ('delivered', 'bounced_hard', 'bounced_soft', 'complaint', 'deferred', 'failed')),
  detail          text NOT NULL DEFAULT '',
  -- The relay's id for the event; a repeated webhook is stored once.
  external_id     text,
  occurred_at     timestamptz NOT NULL,
  created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX delivery_events_job_idx ON delivery_events (outbound_job_id);
CREATE INDEX delivery_events_tenant_idx ON delivery_events (tenant_id);
CREATE UNIQUE INDEX delivery_events_external_key ON delivery_events (outbound_job_id, external_id) WHERE external_id IS NOT NULL;

-- Addresses the workspace no longer sends to. Stored lower-case.
CREATE TABLE suppressions (
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  address    text NOT NULL,
  reason     text NOT NULL CHECK (reason IN ('hard_bounce', 'complaint', 'manual')),
  source     text NOT NULL,
  detail     text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, address)
);

-- +goose StatementBegin
DO $$
DECLARE
  t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['outbound_jobs', 'delivery_events', 'suppressions']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id())', t);
    EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO mailsail_app', t);
  END LOOP;
END
$$;
-- +goose StatementEnd

-- What the default sending relay last said about each domain (Resend and
-- Postmark sign with their own DKIM key, so the domain must be verified
-- there): {"provider_id", "kind", "verified", "records": [...], "checked_at"}.
ALTER TABLE domains ADD COLUMN relay_status jsonb;

-- +goose Down
ALTER TABLE domains DROP COLUMN relay_status;
DROP TABLE suppressions, delivery_events, outbound_jobs;
ALTER TABLE tenants DROP COLUMN daily_send_limit;
ALTER TABLE sender_providers DROP CONSTRAINT sender_providers_default_outbound;
ALTER TABLE sender_providers DROP COLUMN outbound;
