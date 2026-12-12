-- +goose Up

-- Two more standard folders. "scheduled" holds messages waiting for a
-- scheduled send (they move to Sent once they go out, or back to Drafts
-- when the send is cancelled); "snoozed" holds messages snoozed out of the
-- Inbox until a chosen time. Both are JMAP mailbox roles.
ALTER TABLE folders DROP CONSTRAINT folders_role_check;
ALTER TABLE folders ADD CONSTRAINT folders_role_check
  CHECK (role IN ('inbox', 'sent', 'drafts', 'trash', 'junk', 'archive', 'scheduled', 'snoozed'));

INSERT INTO folders (id, tenant_id, mailbox_id, name, role, sort_order)
SELECT gen_random_uuid(), b.tenant_id, b.id, r.name, r.role, r.sort_order
FROM mailboxes b
CROSS JOIN (VALUES ('Scheduled', 'scheduled', 6), ('Snoozed', 'snoozed', 7)) AS r (name, role, sort_order)
ON CONFLICT (mailbox_id, role) WHERE role IS NOT NULL DO NOTHING;

-- When a snoozed message comes back to the Inbox. The message carries the
-- $snoozed keyword while it has a row here.
CREATE TABLE snoozes (
  message_id uuid PRIMARY KEY REFERENCES messages (id) ON DELETE CASCADE,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  mailbox_id uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  until      timestamptz NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX snoozes_until_idx ON snoozes (until);
CREATE INDEX snoozes_tenant_idx ON snoozes (tenant_id);

-- Saved messages to start from in the composer. user_id is the owner of a
-- personal template; NULL makes it the workspace's shared template, which
-- only admins change.
CREATE TABLE mail_templates (
  id         uuid PRIMARY KEY,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  user_id    uuid REFERENCES users (id) ON DELETE CASCADE,
  name       text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
  subject    text NOT NULL DEFAULT '' CHECK (length(subject) <= 998),
  body       text NOT NULL DEFAULT '' CHECK (length(body) <= 100000),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX mail_templates_owner_idx ON mail_templates (tenant_id, user_id);

-- +goose StatementBegin
DO $$
DECLARE
  t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['snoozes', 'mail_templates']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id())', t);
    EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO mailsail_app', t);
  END LOOP;
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE mail_templates, snoozes;
-- Scheduled messages go back to Drafts and snoozed ones to the Inbox
-- before their folders are removed.
UPDATE messages m SET folder_id = d.id
FROM folders f, folders d
WHERE m.folder_id = f.id AND f.role = 'scheduled' AND d.mailbox_id = f.mailbox_id AND d.role = 'drafts';
UPDATE messages m SET folder_id = i.id
FROM folders f, folders i
WHERE m.folder_id = f.id AND f.role = 'snoozed' AND i.mailbox_id = f.mailbox_id AND i.role = 'inbox';
DELETE FROM folders WHERE role IN ('scheduled', 'snoozed');
ALTER TABLE folders DROP CONSTRAINT folders_role_check;
ALTER TABLE folders ADD CONSTRAINT folders_role_check
  CHECK (role IN ('inbox', 'sent', 'drafts', 'trash', 'junk', 'archive'));
