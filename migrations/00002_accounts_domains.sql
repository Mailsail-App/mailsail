-- +goose Up

-- Tenant isolation. Every business table carries tenant_id and a row-level
-- security policy that only admits rows of the tenant named by the
-- app.tenant_id setting. The application runs tenant-scoped work as the
-- unprivileged role mailsail_app (SET LOCAL ROLE), so the policies apply even
-- when the connection user owns the tables or is a superuser.

-- +goose StatementBegin
DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'mailsail_app') THEN
    CREATE ROLE mailsail_app NOLOGIN;
  END IF;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
DO $$
BEGIN
  -- Lets the connection user switch to the role. Superusers need no grant.
  IF NOT (SELECT rolsuper FROM pg_roles WHERE rolname = current_user) THEN
    EXECUTE format('GRANT mailsail_app TO %I', current_user);
  END IF;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION app_tenant_id() RETURNS uuid
LANGUAGE sql STABLE AS $$
  SELECT NULLIF(current_setting('app.tenant_id', true), '')::uuid
$$;
-- +goose StatementEnd

-- tenants is the one table without tenant_id; mailsail_app gets no access.
CREATE TABLE tenants (
  id                  uuid PRIMARY KEY,
  name                text NOT NULL,
  plan                text NOT NULL DEFAULT 'self_hosted',
  status              text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended', 'read_only')),
  quota_users         integer,
  quota_storage_bytes bigint,
  created_at          timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE users (
  id                uuid PRIMARY KEY,
  tenant_id         uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  email             text NOT NULL CHECK (email = lower(email)),
  display_name      text NOT NULL DEFAULT '',
  role              text NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
  password_hash     text NOT NULL,
  totp_secret_enc   bytea,
  totp_enabled_at   timestamptz,
  totp_last_counter bigint NOT NULL DEFAULT 0,
  status            text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended')),
  created_at        timestamptz NOT NULL DEFAULT now(),
  updated_at        timestamptz NOT NULL DEFAULT now()
);
-- Login is by email alone, so an email identifies one user across all tenants.
CREATE UNIQUE INDEX users_email_key ON users (email);
CREATE INDEX users_tenant_idx ON users (tenant_id);

CREATE TABLE credentials (
  id           uuid PRIMARY KEY,
  tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  kind         text NOT NULL CHECK (kind IN ('passkey', 'app_password', 'api_key', 'device_key')),
  name         text NOT NULL,
  -- SHA-256 of the secret for app passwords, API keys and device keys.
  secret_hash  bytea,
  scopes       text[] NOT NULL DEFAULT '{}',
  -- WebAuthn credential ID and the stored credential record, for passkeys.
  external_id  bytea,
  data         jsonb,
  last_used_at timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX credentials_user_idx ON credentials (user_id, kind);
CREATE UNIQUE INDEX credentials_secret_hash_key ON credentials (secret_hash) WHERE secret_hash IS NOT NULL;
CREATE UNIQUE INDEX credentials_external_id_key ON credentials (external_id) WHERE external_id IS NOT NULL;

CREATE TABLE sessions (
  id           uuid PRIMARY KEY,
  tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  token_hash   bytea NOT NULL UNIQUE,
  expires_at   timestamptz NOT NULL,
  ip           text NOT NULL DEFAULT '',
  user_agent   text NOT NULL DEFAULT '',
  created_at   timestamptz NOT NULL DEFAULT now(),
  last_seen_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sessions_user_idx ON sessions (user_id);
CREATE INDEX sessions_expires_idx ON sessions (expires_at);

CREATE TABLE domains (
  id                   uuid PRIMARY KEY,
  tenant_id            uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  name                 text NOT NULL CHECK (name = lower(name)),
  status               text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'active', 'failing')),
  verified_at          timestamptz,
  dkim_selector        text NOT NULL,
  dkim_private_key_enc bytea NOT NULL,
  dkim_public_key      text NOT NULL,
  last_checked_at      timestamptz,
  created_at           timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, name)
);
-- Several tenants may add the same domain, but only one can ever verify it.
CREATE UNIQUE INDEX domains_verified_name_key ON domains (name) WHERE verified_at IS NOT NULL;

CREATE TABLE domain_dns_checks (
  domain_id   uuid NOT NULL REFERENCES domains (id) ON DELETE CASCADE,
  tenant_id   uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  record_type text NOT NULL CHECK (record_type IN ('mx', 'spf', 'dkim', 'dmarc')),
  host        text NOT NULL,
  expected    text NOT NULL,
  observed    text NOT NULL DEFAULT '',
  ok          boolean NOT NULL DEFAULT false,
  status      text NOT NULL CHECK (status IN ('pass', 'missing', 'mismatch', 'error')),
  checked_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (domain_id, record_type)
);

CREATE TABLE mailboxes (
  id           uuid PRIMARY KEY,
  tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  domain_id    uuid NOT NULL REFERENCES domains (id) ON DELETE RESTRICT,
  address      text NOT NULL CHECK (address = lower(address)),
  display_name text NOT NULL DEFAULT '',
  type         text NOT NULL CHECK (type IN ('personal', 'shared')),
  quota_bytes  bigint,
  created_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (domain_id, address)
);
CREATE INDEX mailboxes_tenant_idx ON mailboxes (tenant_id);

CREATE TABLE mailbox_members (
  mailbox_id uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  permission text NOT NULL CHECK (permission IN ('owner', 'write', 'read')),
  PRIMARY KEY (mailbox_id, user_id)
);
CREATE INDEX mailbox_members_user_idx ON mailbox_members (user_id);

CREATE TABLE aliases (
  id           uuid PRIMARY KEY,
  tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  mailbox_id   uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  domain_id    uuid NOT NULL REFERENCES domains (id) ON DELETE RESTRICT,
  -- A catch-all is stored as "*@domain".
  address      text NOT NULL CHECK (address = lower(address)),
  is_catch_all boolean NOT NULL DEFAULT false,
  created_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (domain_id, address)
);
CREATE UNIQUE INDEX aliases_catch_all_key ON aliases (domain_id) WHERE is_catch_all;
CREATE INDEX aliases_mailbox_idx ON aliases (mailbox_id);

CREATE TABLE audit_logs (
  id         uuid PRIMARY KEY,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  actor_id   uuid,
  action     text NOT NULL,
  target     text NOT NULL DEFAULT '',
  detail     jsonb NOT NULL DEFAULT '{}',
  ip         text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_logs_tenant_idx ON audit_logs (tenant_id, id DESC);

-- Row-level security: one identical policy per table.
-- +goose StatementBegin
DO $$
DECLARE
  t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['users', 'credentials', 'sessions', 'domains', 'domain_dns_checks',
                           'mailboxes', 'mailbox_members', 'aliases', 'audit_logs']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id())', t);
    EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO mailsail_app', t);
  END LOOP;
END
$$;
-- +goose StatementEnd

-- The audit log is append-only for the application role.
REVOKE UPDATE, DELETE ON audit_logs FROM mailsail_app;

-- +goose Down
DROP TABLE audit_logs, aliases, mailbox_members, mailboxes, domain_dns_checks, domains, sessions, credentials, users, tenants;
DROP FUNCTION app_tenant_id();
