-- +goose Up
-- A mailbox's labels: names (and colours) for the keywords its messages
-- carry. A message may have any number of labels, and a label does not
-- move it out of its folder. The keyword is derived from the name, so
-- labels that came from an import or an IMAP client line up.
CREATE TABLE mail_labels (
  id         uuid PRIMARY KEY,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  mailbox_id uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  name       text NOT NULL,
  keyword    text NOT NULL,
  color      text NOT NULL DEFAULT 'gray',
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (mailbox_id, keyword)
);
CREATE INDEX mail_labels_tenant_idx ON mail_labels (tenant_id);
GRANT SELECT, INSERT, UPDATE, DELETE ON mail_labels TO mailsail_app;
ALTER TABLE mail_labels ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON mail_labels USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());

-- Finds the messages with a keyword (a label, starred) without reading
-- the whole mailbox.
CREATE INDEX messages_keywords_idx ON messages USING gin (keywords);

-- +goose Down
DROP INDEX messages_keywords_idx;
DROP TABLE mail_labels;
