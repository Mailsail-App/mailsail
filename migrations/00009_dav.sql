-- +goose Up
-- Calendars and address books (M5). Each belongs to a user; calendars can
-- be shared with others in the workspace. Objects keep the client's iCalendar
-- or vCard text as sent, with a few columns pulled out for queries.

CREATE TABLE calendars (
  id              uuid PRIMARY KEY,
  tenant_id       uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  owner_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  -- The last path segment in CalDAV URLs, unique per owner.
  slug            text NOT NULL CHECK (slug ~ '^[A-Za-z0-9._-]{1,128}$'),
  name            text NOT NULL,
  description     text NOT NULL DEFAULT '',
  color           text NOT NULL DEFAULT '',
  -- IANA zone used for floating times and all-day events.
  time_zone       text NOT NULL DEFAULT '',
  components      text[] NOT NULL DEFAULT '{VEVENT,VTODO}',
  sort_order      integer NOT NULL DEFAULT 0,
  is_default      boolean NOT NULL DEFAULT false,
  -- A subscription mirrors an external .ics URL and is read-only.
  source_url      text NOT NULL DEFAULT '',
  fetched_at      timestamptz,
  fetch_error     text NOT NULL DEFAULT '',
  -- Change counter behind sync tokens and the ctag.
  sync_seq        bigint NOT NULL DEFAULT 0,
  -- WebDAV properties clients set that Mailsail does not interpret, as
  -- {"{namespace}name": "<inner XML>"}.
  dead_props      jsonb NOT NULL DEFAULT '{}',
  created_at      timestamptz NOT NULL DEFAULT now(),
  UNIQUE (owner_id, slug)
);
CREATE INDEX calendars_tenant_idx ON calendars (tenant_id);
CREATE UNIQUE INDEX calendars_default_key ON calendars (owner_id) WHERE is_default;
CREATE INDEX calendars_subscription_idx ON calendars (fetched_at) WHERE source_url <> '';

CREATE TABLE calendar_shares (
  calendar_id uuid NOT NULL REFERENCES calendars (id) ON DELETE CASCADE,
  user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  tenant_id   uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  access      text NOT NULL CHECK (access IN ('read', 'write')),
  created_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (calendar_id, user_id)
);
CREATE INDEX calendar_shares_user_idx ON calendar_shares (user_id);
CREATE INDEX calendar_shares_tenant_idx ON calendar_shares (tenant_id);

CREATE TABLE calendar_objects (
  id           uuid PRIMARY KEY,
  tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  calendar_id  uuid NOT NULL REFERENCES calendars (id) ON DELETE CASCADE,
  -- The resource name in the collection, e.g. "<uid>.ics".
  name         text NOT NULL,
  uid          text NOT NULL,
  etag         text NOT NULL,
  ics          text NOT NULL,
  component    text NOT NULL CHECK (component IN ('VEVENT', 'VTODO', 'VJOURNAL')),
  summary      text NOT NULL DEFAULT '',
  -- The span the object covers, for time-range queries: from its first
  -- start to its last end; last_end is NULL for endless recurrences.
  first_start  timestamptz,
  last_end     timestamptz,
  recurring    boolean NOT NULL DEFAULT false,
  organizer    text NOT NULL DEFAULT '',
  size         integer NOT NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (calendar_id, name),
  UNIQUE (calendar_id, uid)
);
CREATE INDEX calendar_objects_tenant_idx ON calendar_objects (tenant_id);
CREATE INDEX calendar_objects_range_idx ON calendar_objects (calendar_id, first_start, last_end);

CREATE TABLE addressbooks (
  id          uuid PRIMARY KEY,
  tenant_id   uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  owner_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  slug        text NOT NULL CHECK (slug ~ '^[A-Za-z0-9._-]{1,128}$'),
  name        text NOT NULL,
  description text NOT NULL DEFAULT '',
  is_default  boolean NOT NULL DEFAULT false,
  sync_seq    bigint NOT NULL DEFAULT 0,
  dead_props  jsonb NOT NULL DEFAULT '{}',
  created_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (owner_id, slug)
);
CREATE INDEX addressbooks_tenant_idx ON addressbooks (tenant_id);
CREATE UNIQUE INDEX addressbooks_default_key ON addressbooks (owner_id) WHERE is_default;

CREATE TABLE contacts (
  id             uuid PRIMARY KEY,
  tenant_id      uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  addressbook_id uuid NOT NULL REFERENCES addressbooks (id) ON DELETE CASCADE,
  name           text NOT NULL,
  uid            text NOT NULL,
  etag           text NOT NULL,
  vcard          text NOT NULL,
  -- FN, and every EMAIL lowercased, for lists and address completion.
  full_name      text NOT NULL DEFAULT '',
  emails         text[] NOT NULL DEFAULT '{}',
  size           integer NOT NULL,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  UNIQUE (addressbook_id, name),
  UNIQUE (addressbook_id, uid)
);
CREATE INDEX contacts_tenant_idx ON contacts (tenant_id);
CREATE INDEX contacts_emails_idx ON contacts USING gin (emails);

-- Every change to a collection, numbered by the collection's sync_seq, for
-- WebDAV sync (RFC 6578). collection_id is a calendar or an address book.
CREATE TABLE dav_changes (
  collection_id uuid NOT NULL,
  seq           bigint NOT NULL,
  tenant_id     uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  name          text NOT NULL,
  deleted       boolean NOT NULL,
  changed_at    timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (collection_id, seq)
);
CREATE INDEX dav_changes_tenant_idx ON dav_changes (tenant_id);
CREATE INDEX dav_changes_age_idx ON dav_changes (changed_at);

-- +goose StatementBegin
DO $$
DECLARE
  t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['calendars', 'calendar_shares', 'calendar_objects', 'addressbooks', 'contacts', 'dav_changes']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id())', t);
    EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO mailsail_app', t);
  END LOOP;
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE dav_changes, contacts, addressbooks, calendar_objects, calendar_shares, calendars;
