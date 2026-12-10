-- +goose Up

-- JMAP (RFC 8620/8621). Every Mailsail mailbox is one JMAP account; its
-- folders, messages and threads are the account's Mailbox, Email and
-- Thread objects.
--
-- modseq counts every change in an account. Each type's state string is
-- the modseq of its latest change; min_modseqs holds, per type, the oldest
-- state from which changes can still be calculated (older change rows are
-- pruned).
-- No foreign key to mailboxes: rows are written by triggers while a
-- mailbox's contents are being deleted with it.
CREATE TABLE jmap_state (
  mailbox_id       uuid PRIMARY KEY,
  tenant_id        uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  modseq           bigint NOT NULL DEFAULT 0,
  min_modseqs      jsonb NOT NULL DEFAULT '{}',
  mailbox_state    bigint NOT NULL DEFAULT 0,
  email_state      bigint NOT NULL DEFAULT 0,
  thread_state     bigint NOT NULL DEFAULT 0,
  identity_state   bigint NOT NULL DEFAULT 0,
  submission_state bigint NOT NULL DEFAULT 0,
  vacation_state   bigint NOT NULL DEFAULT 0
);
CREATE INDEX jmap_state_tenant_idx ON jmap_state (tenant_id);

-- change: c(reated), u(pdated), d(estroyed). counts_only marks Mailbox
-- updates that only changed its message counts.
CREATE TABLE jmap_changes (
  mailbox_id  uuid NOT NULL,
  modseq      bigint NOT NULL,
  tenant_id   uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  type        text NOT NULL,
  object_id   uuid NOT NULL,
  change      char(1) NOT NULL CHECK (change IN ('c', 'u', 'd')),
  counts_only boolean NOT NULL DEFAULT false,
  created_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (mailbox_id, modseq)
);
CREATE INDEX jmap_changes_type_idx ON jmap_changes (mailbox_id, type, modseq);
CREATE INDEX jmap_changes_tenant_idx ON jmap_changes (tenant_id);
CREATE INDEX jmap_changes_age_idx ON jmap_changes (created_at);

-- +goose StatementBegin
CREATE FUNCTION jmap_record(p_tenant uuid, p_mailbox uuid, p_type text, p_object uuid, p_change char, p_counts boolean)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
  m bigint;
BEGIN
  -- The mailbox itself is being deleted: nothing left to sync.
  IF NOT EXISTS (SELECT 1 FROM mailboxes WHERE id = p_mailbox) THEN
    RETURN;
  END IF;
  INSERT INTO jmap_state AS s (mailbox_id, tenant_id, modseq,
      mailbox_state, email_state, thread_state, identity_state, submission_state, vacation_state)
  VALUES (p_mailbox, p_tenant, 1,
      (p_type = 'Mailbox')::int, (p_type = 'Email')::int, (p_type = 'Thread')::int,
      (p_type = 'Identity')::int, (p_type = 'EmailSubmission')::int, (p_type = 'VacationResponse')::int)
  ON CONFLICT (mailbox_id) DO UPDATE SET
    modseq           = s.modseq + 1,
    mailbox_state    = CASE WHEN p_type = 'Mailbox' THEN s.modseq + 1 ELSE s.mailbox_state END,
    email_state      = CASE WHEN p_type = 'Email' THEN s.modseq + 1 ELSE s.email_state END,
    thread_state     = CASE WHEN p_type = 'Thread' THEN s.modseq + 1 ELSE s.thread_state END,
    identity_state   = CASE WHEN p_type = 'Identity' THEN s.modseq + 1 ELSE s.identity_state END,
    submission_state = CASE WHEN p_type = 'EmailSubmission' THEN s.modseq + 1 ELSE s.submission_state END,
    vacation_state   = CASE WHEN p_type = 'VacationResponse' THEN s.modseq + 1 ELSE s.vacation_state END
  RETURNING modseq INTO m;
  INSERT INTO jmap_changes (mailbox_id, modseq, tenant_id, type, object_id, change, counts_only)
  VALUES (p_mailbox, m, p_tenant, p_type, p_object, p_change, p_counts);
  -- Delivered at commit; identical payloads in one transaction are sent once.
  PERFORM pg_notify('jmap', p_mailbox::text);
END
$$;

CREATE FUNCTION jmap_messages_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Email', NEW.id, 'c', false);
    PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Thread', NEW.thread_id, 'u', false);
    PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Mailbox', NEW.folder_id, 'u', true);
  ELSIF TG_OP = 'UPDATE' THEN
    IF NEW.folder_id IS DISTINCT FROM OLD.folder_id OR NEW.keywords IS DISTINCT FROM OLD.keywords
       OR NEW.thread_id IS DISTINCT FROM OLD.thread_id THEN
      PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Email', NEW.id, 'u', false);
    END IF;
    IF NEW.folder_id IS DISTINCT FROM OLD.folder_id THEN
      PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Mailbox', OLD.folder_id, 'u', true);
      PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Mailbox', NEW.folder_id, 'u', true);
    ELSIF ('$seen' = ANY (NEW.keywords)) IS DISTINCT FROM ('$seen' = ANY (OLD.keywords)) THEN
      PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Mailbox', NEW.folder_id, 'u', true);
    END IF;
    IF NEW.thread_id IS DISTINCT FROM OLD.thread_id THEN
      PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Thread', OLD.thread_id, 'u', false);
      PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Thread', NEW.thread_id, 'u', false);
    END IF;
  ELSE
    PERFORM jmap_record(OLD.tenant_id, OLD.mailbox_id, 'Email', OLD.id, 'd', false);
    PERFORM jmap_record(OLD.tenant_id, OLD.mailbox_id, 'Thread', OLD.thread_id, 'u', false);
    PERFORM jmap_record(OLD.tenant_id, OLD.mailbox_id, 'Mailbox', OLD.folder_id, 'u', true);
  END IF;
  RETURN NULL;
END
$$;

CREATE FUNCTION jmap_threads_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Thread', NEW.id, 'c', false);
  ELSE
    PERFORM jmap_record(OLD.tenant_id, OLD.mailbox_id, 'Thread', OLD.id, 'd', false);
  END IF;
  RETURN NULL;
END
$$;

CREATE FUNCTION jmap_folders_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Mailbox', NEW.id, 'c', false);
  ELSIF TG_OP = 'UPDATE' THEN
    PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Mailbox', NEW.id, 'u', false);
  ELSE
    PERFORM jmap_record(OLD.tenant_id, OLD.mailbox_id, 'Mailbox', OLD.id, 'd', false);
  END IF;
  RETURN NULL;
END
$$;

-- Identities are the mailbox's own address (id = mailbox id) and its
-- aliases (id = alias id), with settings in identity_settings.
CREATE FUNCTION jmap_aliases_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' AND NOT NEW.is_catch_all THEN
    PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Identity', NEW.id, 'c', false);
  ELSIF TG_OP = 'DELETE' AND NOT OLD.is_catch_all THEN
    PERFORM jmap_record(OLD.tenant_id, OLD.mailbox_id, 'Identity', OLD.id, 'd', false);
  END IF;
  RETURN NULL;
END
$$;

CREATE FUNCTION jmap_mailboxes_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.display_name IS DISTINCT FROM OLD.display_name THEN
    PERFORM jmap_record(NEW.tenant_id, NEW.id, 'Identity', NEW.id, 'u', false);
  END IF;
  RETURN NULL;
END
$$;

CREATE FUNCTION jmap_identity_settings_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'DELETE' THEN
    RETURN NULL;
  END IF;
  PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Identity', NEW.id, 'u', false);
  RETURN NULL;
END
$$;

CREATE FUNCTION jmap_submissions_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'EmailSubmission', NEW.id, 'c', false);
  ELSIF TG_OP = 'UPDATE' THEN
    IF NEW.status IS DISTINCT FROM OLD.status OR NEW.send_at IS DISTINCT FROM OLD.send_at THEN
      PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'EmailSubmission', NEW.id, 'u', false);
    END IF;
  ELSE
    PERFORM jmap_record(OLD.tenant_id, OLD.mailbox_id, 'EmailSubmission', OLD.id, 'd', false);
  END IF;
  RETURN NULL;
END
$$;

CREATE FUNCTION jmap_vacation_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'VacationResponse', NEW.mailbox_id, 'u', false);
  RETURN NULL;
END
$$;

CREATE FUNCTION jmap_delivery_events_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  j outbound_jobs%ROWTYPE;
BEGIN
  SELECT * INTO j FROM outbound_jobs WHERE id = NEW.outbound_job_id;
  IF FOUND THEN
    PERFORM jmap_record(j.tenant_id, j.mailbox_id, 'EmailSubmission', j.id, 'u', false);
  END IF;
  RETURN NULL;
END
$$;
-- +goose StatementEnd

-- Settings of an identity (a mailbox address or alias, same id).
CREATE TABLE identity_settings (
  id             uuid PRIMARY KEY,
  tenant_id      uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  mailbox_id     uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  name           text NOT NULL DEFAULT '',
  reply_to       jsonb,
  bcc            jsonb,
  text_signature text NOT NULL DEFAULT '',
  html_signature text NOT NULL DEFAULT '',
  updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX identity_settings_mailbox_idx ON identity_settings (mailbox_id);
CREATE INDEX identity_settings_tenant_idx ON identity_settings (tenant_id);

-- The auto-reply (JMAP VacationResponse) of a mailbox, and whom it has
-- answered lately (each sender at most once every few days).
CREATE TABLE vacation_responses (
  mailbox_id uuid PRIMARY KEY REFERENCES mailboxes (id) ON DELETE CASCADE,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  is_enabled boolean NOT NULL DEFAULT false,
  from_date  timestamptz,
  to_date    timestamptz,
  subject    text,
  text_body  text,
  html_body  text,
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX vacation_responses_tenant_idx ON vacation_responses (tenant_id);

CREATE TABLE vacation_replies (
  mailbox_id uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  address    text NOT NULL,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  sent_at    timestamptz NOT NULL,
  PRIMARY KEY (mailbox_id, address)
);
CREATE INDEX vacation_replies_tenant_idx ON vacation_replies (tenant_id);

-- Incoming-mail rules of a mailbox, applied in position order when a
-- message is filed. conditions: [{"field", "op", "value"}]; actions:
-- [{"type", "folder_id"?, "keyword"?}].
CREATE TABLE mail_rules (
  id         uuid PRIMARY KEY,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  mailbox_id uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  name       text NOT NULL,
  position   integer NOT NULL DEFAULT 0,
  enabled    boolean NOT NULL DEFAULT true,
  match_all  boolean NOT NULL DEFAULT true,
  conditions jsonb NOT NULL,
  actions    jsonb NOT NULL,
  stop       boolean NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX mail_rules_mailbox_idx ON mail_rules (mailbox_id, position);
CREATE INDEX mail_rules_tenant_idx ON mail_rules (tenant_id);

-- Blobs uploaded through JMAP, for one account; unused ones expire.
CREATE TABLE jmap_uploads (
  blob_id    uuid NOT NULL REFERENCES blobs (id) ON DELETE CASCADE,
  mailbox_id uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  type       text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (mailbox_id, blob_id)
);
CREATE INDEX jmap_uploads_tenant_idx ON jmap_uploads (tenant_id);
CREATE INDEX jmap_uploads_age_idx ON jmap_uploads (created_at);

-- Submissions (JMAP EmailSubmission) are outbound jobs. send_at delays
-- sending (undo send); until then the submission can be cancelled.
ALTER TABLE outbound_jobs ADD COLUMN identity_id uuid;
ALTER TABLE outbound_jobs ADD COLUMN send_at timestamptz;
CREATE INDEX outbound_jobs_mailbox_idx ON outbound_jobs (mailbox_id, created_at);

-- Drafts keep their Bcc; Email/query without a folder walks this index.
ALTER TABLE messages ADD COLUMN bcc_addrs jsonb NOT NULL DEFAULT '[]';
CREATE INDEX messages_mailbox_received_idx ON messages (mailbox_id, received_at DESC, id DESC);
-- Blob downloads check that the account holds the blob.
CREATE INDEX messages_raw_blob_idx ON messages (raw_blob_id);
CREATE INDEX attachments_blob_idx ON attachments (blob_id);

-- Per-user preferences (undo-send delay, theme, …).
ALTER TABLE users ADD COLUMN preferences jsonb NOT NULL DEFAULT '{}';

CREATE TRIGGER jmap_messages AFTER INSERT OR UPDATE OR DELETE ON messages FOR EACH ROW EXECUTE FUNCTION jmap_messages_changed();
CREATE TRIGGER jmap_threads AFTER INSERT OR DELETE ON threads FOR EACH ROW EXECUTE FUNCTION jmap_threads_changed();
CREATE TRIGGER jmap_folders AFTER INSERT OR UPDATE OR DELETE ON folders FOR EACH ROW EXECUTE FUNCTION jmap_folders_changed();
CREATE TRIGGER jmap_aliases AFTER INSERT OR DELETE ON aliases FOR EACH ROW EXECUTE FUNCTION jmap_aliases_changed();
CREATE TRIGGER jmap_mailboxes AFTER UPDATE ON mailboxes FOR EACH ROW EXECUTE FUNCTION jmap_mailboxes_changed();
CREATE TRIGGER jmap_identity_settings AFTER INSERT OR UPDATE ON identity_settings FOR EACH ROW EXECUTE FUNCTION jmap_identity_settings_changed();
CREATE TRIGGER jmap_submissions AFTER INSERT OR UPDATE OR DELETE ON outbound_jobs FOR EACH ROW EXECUTE FUNCTION jmap_submissions_changed();
CREATE TRIGGER jmap_vacation AFTER INSERT OR UPDATE ON vacation_responses FOR EACH ROW EXECUTE FUNCTION jmap_vacation_changed();
CREATE TRIGGER jmap_delivery_events AFTER INSERT ON delivery_events FOR EACH ROW EXECUTE FUNCTION jmap_delivery_events_changed();

-- +goose StatementBegin
DO $$
DECLARE
  t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['jmap_state', 'jmap_changes', 'identity_settings', 'vacation_responses',
                           'vacation_replies', 'mail_rules', 'jmap_uploads']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id())', t);
    EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO mailsail_app', t);
  END LOOP;
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER jmap_delivery_events ON delivery_events;
DROP TRIGGER jmap_vacation ON vacation_responses;
DROP TRIGGER jmap_submissions ON outbound_jobs;
DROP TRIGGER jmap_identity_settings ON identity_settings;
DROP TRIGGER jmap_mailboxes ON mailboxes;
DROP TRIGGER jmap_aliases ON aliases;
DROP TRIGGER jmap_folders ON folders;
DROP TRIGGER jmap_threads ON threads;
DROP TRIGGER jmap_messages ON messages;
ALTER TABLE users DROP COLUMN preferences;
DROP INDEX attachments_blob_idx;
DROP INDEX messages_raw_blob_idx;
DROP INDEX messages_mailbox_received_idx;
ALTER TABLE messages DROP COLUMN bcc_addrs;
DROP INDEX outbound_jobs_mailbox_idx;
ALTER TABLE outbound_jobs DROP COLUMN send_at;
ALTER TABLE outbound_jobs DROP COLUMN identity_id;
DROP TABLE jmap_uploads, mail_rules, vacation_replies, vacation_responses, identity_settings, jmap_changes, jmap_state;
DROP FUNCTION jmap_delivery_events_changed(), jmap_vacation_changed(), jmap_submissions_changed(),
  jmap_identity_settings_changed(), jmap_mailboxes_changed(), jmap_aliases_changed(), jmap_folders_changed(),
  jmap_threads_changed(), jmap_messages_changed(), jmap_record(uuid, uuid, text, uuid, char, boolean);
