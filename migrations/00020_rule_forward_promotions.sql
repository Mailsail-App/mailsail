-- +goose Up
-- What rules did with mail that left or never reached the mailbox:
-- forwarded copies and rejected (discarded) messages, with the reason.
-- It is the audit trail for forwarding and the daily forwarding cap
-- counts its rows.
CREATE TABLE mail_rule_events (
  id           uuid PRIMARY KEY,
  tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  mailbox_id   uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  delivery_id  uuid,
  kind         text NOT NULL CHECK (kind IN ('forward', 'reject')),
  -- forwarded: queued on the relay; skipped: a forward that was not sent
  -- (see reason); rejected: the message was not stored.
  status       text NOT NULL CHECK (status IN ('forwarded', 'skipped', 'rejected')),
  rule_name    text NOT NULL,
  -- For forwards: where the copy went.
  target       text NOT NULL DEFAULT '',
  sender       text NOT NULL DEFAULT '',
  subject      text NOT NULL DEFAULT '',
  reason       text NOT NULL DEFAULT '',
  created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX mail_rule_events_mailbox_idx ON mail_rule_events (mailbox_id, created_at DESC);
CREATE INDEX mail_rule_events_tenant_idx ON mail_rule_events (tenant_id);

ALTER TABLE mail_rule_events ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON mail_rule_events USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON mail_rule_events TO mailsail_app;

-- A mailbox's built-in sorting. Without a row, newsletters and promotions
-- go to the Promotions folder.
CREATE TABLE mailbox_sorting (
  mailbox_id           uuid PRIMARY KEY REFERENCES mailboxes (id) ON DELETE CASCADE,
  tenant_id            uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  promotions           boolean NOT NULL DEFAULT true,
  -- The folder made for them; recreated if the user deletes it.
  promotions_folder_id uuid REFERENCES folders (id) ON DELETE SET NULL,
  updated_at           timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX mailbox_sorting_tenant_idx ON mailbox_sorting (tenant_id);

ALTER TABLE mailbox_sorting ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON mailbox_sorting USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON mailbox_sorting TO mailsail_app;

-- Senders whose mail offers a way to unsubscribe (List-Unsubscribe), one
-- row per mailbox and sender address, from mail received since this
-- migration.
CREATE TABLE mail_subscriptions (
  id               uuid PRIMARY KEY,
  tenant_id        uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  mailbox_id       uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  sender           text NOT NULL CHECK (sender = lower(sender)),
  sender_name      text NOT NULL DEFAULT '',
  list_id          text NOT NULL DEFAULT '',
  -- From the latest message: an https address, a mailto address, and
  -- whether the https one takes an RFC 8058 one-click POST (only when a
  -- valid DKIM signature covered the headers' domain).
  unsubscribe_url  text NOT NULL DEFAULT '',
  unsubscribe_mail text NOT NULL DEFAULT '',
  one_click        boolean NOT NULL DEFAULT false,
  messages         integer NOT NULL DEFAULT 1,
  last_subject     text NOT NULL DEFAULT '',
  last_seen_at     timestamptz NOT NULL DEFAULT now(),
  unsubscribed_at  timestamptz,
  -- How the last unsubscribe went: post, mail or browser.
  unsubscribe_method text NOT NULL DEFAULT '',
  created_at       timestamptz NOT NULL DEFAULT now(),
  UNIQUE (mailbox_id, sender)
);
CREATE INDEX mail_subscriptions_mailbox_idx ON mail_subscriptions (mailbox_id, last_seen_at DESC);
CREATE INDEX mail_subscriptions_tenant_idx ON mail_subscriptions (tenant_id);

ALTER TABLE mail_subscriptions ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON mail_subscriptions USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON mail_subscriptions TO mailsail_app;

-- +goose Down
DROP TABLE mail_subscriptions;
DROP TABLE mailbox_sorting;
DROP TABLE mail_rule_events;
