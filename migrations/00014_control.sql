-- +goose Up
-- Billing as the hosted service's control plane reports it. A workspace
-- unpaid for 14 days becomes read-only (read_only_reason 'unpaid') and
-- turns active again once paid.
ALTER TABLE tenants
  ADD COLUMN billing_status   text NOT NULL DEFAULT 'none'
    CHECK (billing_status IN ('none', 'trialing', 'active', 'past_due', 'canceled')),
  ADD COLUMN trial_ends_at    timestamptz,
  ADD COLUMN unpaid_since     timestamptz,
  ADD COLUMN status_reason    text NOT NULL DEFAULT '',
  ADD COLUMN hosted_subdomain text UNIQUE;

-- What operators did through the control plane. Kept when a workspace is
-- deleted, so there is no foreign key; never readable by the app role.
CREATE TABLE operator_actions (
  id         uuid PRIMARY KEY,
  operator   text NOT NULL,
  action     text NOT NULL,
  tenant_id  uuid,
  detail     jsonb NOT NULL DEFAULT '{}',
  ip         text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX operator_actions_tenant_idx ON operator_actions (tenant_id, created_at DESC);
CREATE INDEX operator_actions_time_idx ON operator_actions (created_at DESC);

-- Signed control-plane requests seen recently, so none can be replayed.
CREATE TABLE control_nonces (
  nonce   text PRIMARY KEY,
  seen_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE control_nonces;
DROP TABLE operator_actions;
ALTER TABLE tenants
  DROP COLUMN hosted_subdomain, DROP COLUMN status_reason, DROP COLUMN unpaid_since,
  DROP COLUMN trial_ends_at, DROP COLUMN billing_status;
