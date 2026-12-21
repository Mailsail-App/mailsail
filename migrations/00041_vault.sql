-- +goose Up

-- Retention rules delete mail older than a number of days. A rule with no
-- mailbox is the workspace's default; a mailbox's own rule replaces it.
CREATE TABLE retention_rules (
  id         uuid PRIMARY KEY,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  mailbox_id uuid REFERENCES mailboxes (id) ON DELETE CASCADE,
  days       integer NOT NULL CHECK (days BETWEEN 1 AND 36500),
  created_by uuid REFERENCES users (id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX retention_rules_default_key ON retention_rules (tenant_id) WHERE mailbox_id IS NULL;
CREATE UNIQUE INDEX retention_rules_mailbox_key ON retention_rules (mailbox_id) WHERE mailbox_id IS NOT NULL;

-- A legal hold keeps a mailbox's mail (or, with no mailbox, the whole
-- workspace's) from being destroyed while it is active: retention skips
-- it, and anything deleted is kept in held_messages for export. The
-- mailbox is not a foreign key: a hold outlives the mailbox it covers.
CREATE TABLE legal_holds (
  id              uuid PRIMARY KEY,
  tenant_id       uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  name            text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
  mailbox_id      uuid,
  mailbox_address text NOT NULL DEFAULT '',
  created_by      uuid REFERENCES users (id) ON DELETE SET NULL,
  created_at      timestamptz NOT NULL DEFAULT now(),
  released_at     timestamptz,
  released_by     uuid REFERENCES users (id) ON DELETE SET NULL
);
CREATE INDEX legal_holds_tenant_idx ON legal_holds (tenant_id);
CREATE INDEX legal_holds_active_idx ON legal_holds (tenant_id, mailbox_id) WHERE released_at IS NULL;

-- Messages deleted while on hold. The raw message stays referenced (its
-- blob's ref_count counts this row) until no active hold covers it.
CREATE TABLE held_messages (
  id              uuid PRIMARY KEY,
  tenant_id       uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  mailbox_id      uuid NOT NULL,
  mailbox_address text NOT NULL DEFAULT '',
  raw_blob_id     uuid NOT NULL,
  subject         text NOT NULL DEFAULT '',
  from_addr       text NOT NULL DEFAULT '',
  size            bigint NOT NULL DEFAULT 0,
  received_at     timestamptz NOT NULL,
  deleted_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX held_messages_mailbox_idx ON held_messages (tenant_id, mailbox_id, received_at);

-- +goose StatementBegin
DO $$
DECLARE
  t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['retention_rules', 'legal_holds', 'held_messages']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id())', t);
    EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO mailsail_app', t);
  END LOOP;
END
$$;
-- +goose StatementEnd

-- Keeps a message deleted under an active hold, whichever path deleted it
-- (the apps, IMAP, a rule, deleting the mailbox or its owner). It runs
-- after the deleting statement, so the blob count it raises is not the
-- one that statement lowered. A workspace being deleted keeps nothing.
-- +goose StatementBegin
CREATE FUNCTION hold_deleted_message() RETURNS trigger
  LANGUAGE plpgsql SECURITY DEFINER SET search_path = public AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM legal_holds h WHERE h.tenant_id = OLD.tenant_id AND h.released_at IS NULL
                 AND (h.mailbox_id IS NULL OR h.mailbox_id = OLD.mailbox_id)) THEN
    RETURN NULL;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM tenants WHERE id = OLD.tenant_id) THEN
    RETURN NULL;
  END IF;
  INSERT INTO held_messages (id, tenant_id, mailbox_id, mailbox_address, raw_blob_id, subject, from_addr, size, received_at)
  VALUES (OLD.id, OLD.tenant_id, OLD.mailbox_id,
          coalesce((SELECT address FROM mailboxes WHERE id = OLD.mailbox_id),
                   (SELECT h.mailbox_address FROM legal_holds h WHERE h.tenant_id = OLD.tenant_id AND h.mailbox_id = OLD.mailbox_id LIMIT 1), ''),
          OLD.raw_blob_id, OLD.subject, OLD.from_addr, OLD.size, OLD.received_at)
  ON CONFLICT (id) DO NOTHING;
  IF FOUND THEN
    UPDATE blobs SET ref_count = ref_count + 1 WHERE id = OLD.raw_blob_id;
  END IF;
  RETURN NULL;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER hold_deleted_message AFTER DELETE ON messages FOR EACH ROW EXECUTE FUNCTION hold_deleted_message();

-- +goose Down
DROP TRIGGER hold_deleted_message ON messages;
DROP FUNCTION hold_deleted_message();
DROP TABLE held_messages;
DROP TABLE legal_holds;
DROP TABLE retention_rules;
