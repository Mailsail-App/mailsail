-- +goose Up
-- Outgoing webhooks: HTTPS addresses a workspace's admins subscribe to
-- events. Secrets are sealed with the master key; they are needed in the
-- clear to sign each request.
CREATE TABLE webhook_endpoints (
  id                     uuid PRIMARY KEY,
  tenant_id              uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  url                    text NOT NULL CHECK (length(url) <= 2000),
  description            text NOT NULL DEFAULT '' CHECK (length(description) <= 200),
  events                 text[] NOT NULL CHECK (cardinality(events) BETWEEN 1 AND 20),
  -- Empty: message events of every mailbox.
  mailbox_ids            uuid[] NOT NULL DEFAULT '{}',
  -- Adds the text and HTML body to message.received.
  include_body           boolean NOT NULL DEFAULT false,
  secret_sealed          bytea NOT NULL,
  -- After a rotation the old secret also signs, until previous_until.
  previous_secret_sealed bytea,
  previous_until         timestamptz,
  enabled                boolean NOT NULL DEFAULT true,
  disabled_reason        text NOT NULL DEFAULT '',
  disabled_at            timestamptz,
  -- Failed attempts since the last success.
  consecutive_failures   integer NOT NULL DEFAULT 0,
  last_success_at        timestamptz,
  last_failure_at        timestamptz,
  created_by             uuid REFERENCES users (id) ON DELETE SET NULL,
  created_at             timestamptz NOT NULL DEFAULT now(),
  updated_at             timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX webhook_endpoints_tenant_idx ON webhook_endpoints (tenant_id) WHERE enabled;

-- One event sent (or being sent) to one endpoint. A redelivery is a new
-- row with the same event_id.
CREATE TABLE webhook_deliveries (
  id              uuid PRIMARY KEY,
  tenant_id       uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  endpoint_id     uuid NOT NULL REFERENCES webhook_endpoints (id) ON DELETE CASCADE,
  event_id        uuid NOT NULL,
  event_type      text NOT NULL,
  -- The event's data object; never message content.
  data            jsonb NOT NULL,
  mailbox_id      uuid,
  status          text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'succeeded', 'failed', 'cancelled')),
  attempts        integer NOT NULL DEFAULT 0,
  response_status integer,
  response_body   text NOT NULL DEFAULT '',
  error           text NOT NULL DEFAULT '',
  duration_ms     integer,
  next_attempt_at timestamptz,
  redelivery_of   uuid,
  occurred_at     timestamptz NOT NULL,
  created_at      timestamptz NOT NULL DEFAULT now(),
  finished_at     timestamptz
);
CREATE INDEX webhook_deliveries_endpoint_idx ON webhook_deliveries (endpoint_id, created_at DESC);
CREATE INDEX webhook_deliveries_created_idx ON webhook_deliveries (created_at);

ALTER TABLE webhook_endpoints ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON webhook_endpoints USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON webhook_endpoints TO mailsail_app;

ALTER TABLE webhook_deliveries ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON webhook_deliveries USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON webhook_deliveries TO mailsail_app;

-- +goose Down
DROP TABLE webhook_deliveries;
DROP TABLE webhook_endpoints;
