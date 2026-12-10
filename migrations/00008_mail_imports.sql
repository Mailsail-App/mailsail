-- +goose Up
-- Mail imports into a mailbox: from an IMAP server, or from an mbox file
-- (Google Takeout) uploaded in parts. A background job copies the mail
-- and records how far it got in cursor, so it resumes after a restart.
CREATE TABLE mail_imports (
  id             uuid PRIMARY KEY,
  tenant_id      uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  mailbox_id     uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  created_by     uuid REFERENCES users (id) ON DELETE SET NULL,
  kind           text NOT NULL CHECK (kind IN ('imap', 'mbox')),
  status         text NOT NULL CHECK (status IN ('uploading', 'queued', 'running', 'done', 'failed', 'canceled')),
  -- mbox: the file's name and declared size.
  filename       text NOT NULL DEFAULT '',
  upload_size    bigint NOT NULL DEFAULT 0 CHECK (upload_size >= 0),
  -- IMAP: where to copy from. The password is sealed with the master key
  -- and erased when the import ends.
  imap_host      text NOT NULL DEFAULT '',
  imap_port      integer NOT NULL DEFAULT 0,
  imap_security  text NOT NULL DEFAULT '' CHECK (imap_security IN ('', 'tls', 'starttls')),
  imap_username  text NOT NULL DEFAULT '',
  imap_password  bytea,
  cursor         jsonb NOT NULL DEFAULT '{}',
  total          integer NOT NULL DEFAULT 0,
  imported       integer NOT NULL DEFAULT 0,
  skipped        integer NOT NULL DEFAULT 0,
  failed         integer NOT NULL DEFAULT 0,
  bytes_done     bigint NOT NULL DEFAULT 0,
  error          text NOT NULL DEFAULT '',
  -- A run holds the import until lease_until; another run waits.
  lease_until    timestamptz,
  created_at     timestamptz NOT NULL DEFAULT now(),
  started_at     timestamptz,
  finished_at    timestamptz
);
CREATE INDEX mail_imports_tenant_idx ON mail_imports (tenant_id);
-- One unfinished import per mailbox at a time.
CREATE UNIQUE INDEX mail_imports_active_key ON mail_imports (mailbox_id) WHERE status IN ('uploading', 'queued', 'running');

CREATE TABLE mail_import_parts (
  import_id   uuid NOT NULL REFERENCES mail_imports (id) ON DELETE CASCADE,
  n           integer NOT NULL CHECK (n >= 0),
  tenant_id   uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  storage_key text NOT NULL,
  size        bigint NOT NULL CHECK (size > 0),
  PRIMARY KEY (import_id, n)
);
CREATE INDEX mail_import_parts_tenant_idx ON mail_import_parts (tenant_id);

-- +goose StatementBegin
DO $$
DECLARE
  t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['mail_imports', 'mail_import_parts']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id())', t);
    EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO mailsail_app', t);
  END LOOP;
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE mail_import_parts, mail_imports;
