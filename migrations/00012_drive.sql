-- +goose Up
-- The drive: each user's own files and folders. A file's content is the
-- parts it was uploaded in, stored as separate objects and read back in
-- order, so a 5 GB file never has to be copied into one object.
CREATE TABLE drive_items (
  id           uuid PRIMARY KEY,
  tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  owner_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  -- NULL is the top of the owner's drive.
  parent_id    uuid REFERENCES drive_items (id) ON DELETE CASCADE,
  kind         text NOT NULL CHECK (kind IN ('folder', 'file')),
  name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 255 AND name !~ '[/\x00-\x1f]' AND name NOT IN ('.', '..')),
  size         bigint NOT NULL DEFAULT 0 CHECK (size >= 0),
  content_type text NOT NULL DEFAULT '',
  -- Set on the item the user deleted; what it contains is in the trash
  -- with it. Purged 30 days later.
  trashed_at   timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX drive_items_tenant_idx ON drive_items (tenant_id);
CREATE INDEX drive_items_parent_idx ON drive_items (owner_id, parent_id);
CREATE INDEX drive_items_trashed_idx ON drive_items (trashed_at) WHERE trashed_at IS NOT NULL;
-- Names are unique in a folder, ignoring case, among items not in the trash.
CREATE UNIQUE INDEX drive_items_name_key ON drive_items
  (owner_id, COALESCE(parent_id, '00000000-0000-0000-0000-000000000000'::uuid), lower(name)) WHERE trashed_at IS NULL;

CREATE TABLE drive_file_parts (
  item_id     uuid NOT NULL REFERENCES drive_items (id) ON DELETE CASCADE,
  n           integer NOT NULL CHECK (n >= 0),
  tenant_id   uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  storage_key text NOT NULL,
  size        bigint NOT NULL CHECK (size > 0),
  PRIMARY KEY (item_id, n)
);
CREATE INDEX drive_file_parts_tenant_idx ON drive_file_parts (tenant_id);

-- A file being uploaded in parts; resumable until it is finished or
-- abandoned for 7 days. Its declared size counts against the quota.
CREATE TABLE drive_uploads (
  id           uuid PRIMARY KEY,
  tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  owner_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  parent_id    uuid REFERENCES drive_items (id) ON DELETE CASCADE,
  name         text NOT NULL,
  size         bigint NOT NULL CHECK (size > 0),
  content_type text NOT NULL DEFAULT '',
  created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX drive_uploads_tenant_idx ON drive_uploads (tenant_id);

CREATE TABLE drive_upload_parts (
  upload_id   uuid NOT NULL REFERENCES drive_uploads (id) ON DELETE CASCADE,
  n           integer NOT NULL CHECK (n >= 0),
  tenant_id   uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  storage_key text NOT NULL,
  size        bigint NOT NULL CHECK (size > 0),
  PRIMARY KEY (upload_id, n)
);
CREATE INDEX drive_upload_parts_tenant_idx ON drive_upload_parts (tenant_id);

-- Links that open a file or folder without signing in. Only the token's
-- hash is stored; the link is shown once, when it is made.
CREATE TABLE drive_shares (
  id            uuid PRIMARY KEY,
  tenant_id     uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  item_id       uuid NOT NULL REFERENCES drive_items (id) ON DELETE CASCADE,
  token_hash    bytea NOT NULL UNIQUE CHECK (length(token_hash) = 32),
  password_hash text,
  expires_at    timestamptz,
  created_by    uuid REFERENCES users (id) ON DELETE SET NULL,
  created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX drive_shares_tenant_idx ON drive_shares (tenant_id);
CREATE INDEX drive_shares_item_idx ON drive_shares (item_id);

-- +goose StatementBegin
DO $$
DECLARE
  t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['drive_items', 'drive_file_parts', 'drive_uploads', 'drive_upload_parts', 'drive_shares']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id())', t);
    EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO mailsail_app', t);
  END LOOP;
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE drive_shares, drive_upload_parts, drive_uploads, drive_file_parts, drive_items;
