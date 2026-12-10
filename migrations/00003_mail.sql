-- +goose Up

-- Relay accounts (SES, Resend, …). M2 uses them to receive mail through
-- webhooks; M3 adds sending. Every secret lives in config_enc, encrypted with
-- the master key (AES-256-GCM).
CREATE TABLE sender_providers (
  id         uuid PRIMARY KEY,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  kind       text NOT NULL CHECK (kind IN ('smtp', 'ses', 'resend', 'postmark')),
  name       text NOT NULL,
  config_enc bytea NOT NULL,
  inbound    boolean NOT NULL DEFAULT false,
  is_default boolean NOT NULL DEFAULT false,
  status     text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sender_providers_tenant_idx ON sender_providers (tenant_id);
CREATE UNIQUE INDEX sender_providers_default_key ON sender_providers (tenant_id) WHERE is_default;

-- Content-addressed objects in the object store, deduplicated per tenant.
-- ref_count counts the rows that point at a blob; a later sweep deletes
-- blobs whose count reached zero.
CREATE TABLE blobs (
  id          uuid PRIMARY KEY,
  tenant_id   uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  storage_key text NOT NULL,
  size        bigint NOT NULL CHECK (size >= 0),
  sha256      bytea NOT NULL CHECK (length(sha256) = 32),
  ref_count   integer NOT NULL DEFAULT 0 CHECK (ref_count >= 0),
  created_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, sha256)
);

-- One accepted message for one tenant, written in the same transaction as
-- the queue job that processes it. It is the durable record that a message
-- was acknowledged to the sender (SMTP 250 / webhook 200).
CREATE TABLE inbound_deliveries (
  id             uuid PRIMARY KEY,
  tenant_id      uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  raw_blob_id    uuid NOT NULL REFERENCES blobs (id),
  source         text NOT NULL CHECK (source IN ('smtp', 'ses', 'resend')),
  provider_id    uuid REFERENCES sender_providers (id) ON DELETE SET NULL,
  mail_from      text NOT NULL DEFAULT '',
  helo           text NOT NULL DEFAULT '',
  remote_ip      inet,
  -- [{"address": "...", "mailbox_id": "..."}]
  recipients     jsonb NOT NULL,
  -- Authentication and spam verdicts reported by a relay, if any.
  relay_verdicts jsonb,
  -- The relay's id for the message; a webhook delivered twice is stored once.
  external_id    text,
  trace_id       text NOT NULL DEFAULT '',
  received_at    timestamptz NOT NULL DEFAULT now(),
  processed_at   timestamptz
);
CREATE INDEX inbound_deliveries_tenant_idx ON inbound_deliveries (tenant_id, received_at);
CREATE UNIQUE INDEX inbound_deliveries_external_key ON inbound_deliveries (tenant_id, source, external_id) WHERE external_id IS NOT NULL;

-- Folders map to JMAP Mailbox objects. Every mailbox has one folder per role.
CREATE TABLE folders (
  id         uuid PRIMARY KEY,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  mailbox_id uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  parent_id  uuid REFERENCES folders (id) ON DELETE CASCADE,
  name       text NOT NULL,
  role       text CHECK (role IN ('inbox', 'sent', 'drafts', 'trash', 'junk', 'archive')),
  sort_order integer NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX folders_role_key ON folders (mailbox_id, role) WHERE role IS NOT NULL;
CREATE INDEX folders_tenant_idx ON folders (tenant_id);

CREATE TABLE threads (
  id              uuid PRIMARY KEY,
  tenant_id       uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  mailbox_id      uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  subject_norm    text NOT NULL DEFAULT '',
  last_message_at timestamptz NOT NULL
);
CREATE INDEX threads_mailbox_idx ON threads (mailbox_id, last_message_at DESC);
CREATE INDEX threads_tenant_idx ON threads (tenant_id);

CREATE TABLE messages (
  id             uuid PRIMARY KEY,
  tenant_id      uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  mailbox_id     uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  folder_id      uuid NOT NULL REFERENCES folders (id) ON DELETE CASCADE,
  thread_id      uuid NOT NULL REFERENCES threads (id) ON DELETE CASCADE,
  -- The inbound delivery that created this message; makes re-processing a
  -- delivery a no-op (one message per mailbox per delivery).
  delivery_id    uuid,
  message_id_hdr text NOT NULL DEFAULT '',
  in_reply_to    text[] NOT NULL DEFAULT '{}',
  references_hdr text[] NOT NULL DEFAULT '{}',
  from_addr      text NOT NULL DEFAULT '',
  from_name      text NOT NULL DEFAULT '',
  to_addrs       jsonb NOT NULL DEFAULT '[]',
  cc_addrs       jsonb NOT NULL DEFAULT '[]',
  reply_to       jsonb NOT NULL DEFAULT '[]',
  subject        text NOT NULL DEFAULT '',
  preview        text NOT NULL DEFAULT '',
  size           bigint NOT NULL,
  has_attachment boolean NOT NULL DEFAULT false,
  keywords       text[] NOT NULL DEFAULT '{}',
  sent_at        timestamptz,
  received_at    timestamptz NOT NULL,
  raw_blob_id    uuid NOT NULL REFERENCES blobs (id),
  -- Authentication results: pass, fail, softfail, neutral, none, temperror,
  -- permerror. dmarc_policy is the sender domain's published policy.
  spf            text NOT NULL DEFAULT 'none',
  dkim           text NOT NULL DEFAULT 'none',
  dmarc          text NOT NULL DEFAULT 'none',
  dmarc_policy   text NOT NULL DEFAULT '',
  spam_score     real NOT NULL DEFAULT 0,
  -- Details: SPF/DKIM domains, spam rule hits, relay verdicts.
  auth_details   jsonb NOT NULL DEFAULT '{}',
  search_tsv     tsvector NOT NULL,
  created_at     timestamptz NOT NULL DEFAULT now(),
  UNIQUE (mailbox_id, delivery_id)
);
CREATE INDEX messages_folder_idx ON messages (folder_id, received_at DESC, id DESC);
CREATE INDEX messages_thread_idx ON messages (thread_id);
CREATE INDEX messages_msgid_idx ON messages (mailbox_id, message_id_hdr) WHERE message_id_hdr <> '';
CREATE INDEX messages_refs_idx ON messages USING gin (references_hdr);
CREATE INDEX messages_irt_idx ON messages USING gin (in_reply_to);
CREATE INDEX messages_search_idx ON messages USING gin (search_tsv);
CREATE INDEX messages_subject_trgm_idx ON messages USING gin (subject gin_trgm_ops);
CREATE INDEX messages_tenant_idx ON messages (tenant_id);

CREATE TABLE attachments (
  id           uuid PRIMARY KEY,
  tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  message_id   uuid NOT NULL REFERENCES messages (id) ON DELETE CASCADE,
  part_id      text NOT NULL,
  filename     text NOT NULL DEFAULT '',
  content_type text NOT NULL,
  content_id   text NOT NULL DEFAULT '',
  size         bigint NOT NULL,
  blob_id      uuid NOT NULL REFERENCES blobs (id),
  is_inline    boolean NOT NULL DEFAULT false
);
CREATE INDEX attachments_message_idx ON attachments (message_id);
CREATE INDEX attachments_tenant_idx ON attachments (tenant_id);

-- +goose StatementBegin
DO $$
DECLARE
  t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['sender_providers', 'blobs', 'inbound_deliveries', 'folders',
                           'threads', 'messages', 'attachments']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id())', t);
    EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO mailsail_app', t);
  END LOOP;
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE attachments, messages, threads, folders, inbound_deliveries, blobs, sender_providers;
