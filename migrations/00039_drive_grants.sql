-- +goose Up
-- Sharing inside the workspace: a person or a group may view, or edit, a
-- file or a folder and everything in it. What an editor adds to someone
-- else's folder belongs to the folder's owner, like the rest of it.
CREATE TABLE drive_grants (
  id         uuid PRIMARY KEY,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  item_id    uuid NOT NULL REFERENCES drive_items (id) ON DELETE CASCADE,
  user_id    uuid REFERENCES users (id) ON DELETE CASCADE,
  group_id   uuid REFERENCES groups (id) ON DELETE CASCADE,
  role       text NOT NULL CHECK (role IN ('viewer', 'editor')),
  created_by uuid REFERENCES users (id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK ((user_id IS NULL) <> (group_id IS NULL))
);
CREATE UNIQUE INDEX drive_grants_user_key ON drive_grants (item_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX drive_grants_group_key ON drive_grants (item_id, group_id) WHERE group_id IS NOT NULL;
CREATE INDEX drive_grants_user_idx ON drive_grants (user_id) WHERE user_id IS NOT NULL;
CREATE INDEX drive_grants_group_idx ON drive_grants (group_id) WHERE group_id IS NOT NULL;
CREATE INDEX drive_grants_tenant_idx ON drive_grants (tenant_id);

ALTER TABLE drive_grants ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON drive_grants USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON drive_grants TO mailsail_app;

-- +goose Down
DROP TABLE drive_grants;
