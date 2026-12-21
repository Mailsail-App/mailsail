-- +goose Up
-- Groups: a set of the workspace's people. A group with an address is a
-- mailing list: mail to it is filed in every member's personal mailbox. A
-- group without one only names people at once, for sharing files.
CREATE TABLE groups (
  id           uuid PRIMARY KEY,
  tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
  description  text NOT NULL DEFAULT '' CHECK (length(description) <= 500),
  -- Both set, or neither.
  domain_id    uuid REFERENCES domains (id) ON DELETE RESTRICT,
  address      text CHECK (address = lower(address)),
  -- Who may send to the address: anyone, people writing from one of the
  -- workspace's domains, or only the group's members. Senders other than
  -- "anyone" must pass SPF, DKIM or DMARC.
  who_can_post text NOT NULL DEFAULT 'workspace' CHECK (who_can_post IN ('anyone', 'workspace', 'members')),
  -- Members may send as the group's address.
  members_send boolean NOT NULL DEFAULT false,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  CHECK ((domain_id IS NULL) = (address IS NULL)),
  UNIQUE (domain_id, address)
);
CREATE INDEX groups_tenant_idx ON groups (tenant_id);

CREATE TABLE group_members (
  group_id   uuid NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
  user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  -- A manager may change the group's members without being an admin.
  role       text NOT NULL DEFAULT 'member' CHECK (role IN ('member', 'manager')),
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (group_id, user_id)
);
CREATE INDEX group_members_user_idx ON group_members (user_id);

ALTER TABLE groups ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON groups USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON groups TO mailsail_app;

ALTER TABLE group_members ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON group_members USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON group_members TO mailsail_app;

-- A group that members may send as is an identity of each member's
-- personal mailbox, with an id derived from the group's and the mailbox's.
-- +goose StatementBegin
CREATE FUNCTION jmap_group_identities(p_tenant uuid, p_group uuid, p_user uuid, p_change char) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
  r record;
BEGIN
  FOR r IN SELECT mm.mailbox_id FROM mailbox_members mm JOIN mailboxes m ON m.id = mm.mailbox_id AND m.type = 'personal'
           JOIN group_members gm ON gm.user_id = mm.user_id AND gm.group_id = p_group
           WHERE mm.permission = 'owner' AND (p_user IS NULL OR mm.user_id = p_user)
  LOOP
    PERFORM jmap_record(p_tenant, r.mailbox_id, 'Identity', domain_alias_identity_id(p_group, r.mailbox_id), p_change, false);
  END LOOP;
END
$$;

-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION jmap_group_members_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  r record;
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF EXISTS (SELECT 1 FROM groups WHERE id = NEW.group_id AND members_send AND address IS NOT NULL) THEN
      PERFORM jmap_group_identities(NEW.tenant_id, NEW.group_id, NEW.user_id, 'c');
    END IF;
    RETURN NEW;
  END IF;
  -- Deleted: the row is gone, so find the mailboxes without it.
  FOR r IN SELECT mm.mailbox_id FROM mailbox_members mm JOIN mailboxes m ON m.id = mm.mailbox_id AND m.type = 'personal'
           WHERE mm.user_id = OLD.user_id AND mm.permission = 'owner'
  LOOP
    PERFORM jmap_record(OLD.tenant_id, r.mailbox_id, 'Identity', domain_alias_identity_id(OLD.group_id, r.mailbox_id), 'd', false);
  END LOOP;
  RETURN OLD;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION jmap_groups_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  was boolean := OLD.members_send AND OLD.address IS NOT NULL;
  now_ boolean := NEW.members_send AND NEW.address IS NOT NULL;
BEGIN
  IF was OR now_ THEN
    PERFORM jmap_group_identities(NEW.tenant_id, NEW.id, NULL,
      CASE WHEN was AND now_ THEN 'u' WHEN now_ THEN 'c' ELSE 'd' END);
  END IF;
  RETURN NEW;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER jmap_group_members AFTER INSERT OR DELETE ON group_members FOR EACH ROW EXECUTE FUNCTION jmap_group_members_changed();
CREATE TRIGGER jmap_groups AFTER UPDATE OF name, address, members_send ON groups FOR EACH ROW EXECUTE FUNCTION jmap_groups_changed();

-- +goose Down
DROP TABLE group_members;
DROP TABLE groups;
DROP FUNCTION jmap_groups_changed();
DROP FUNCTION jmap_group_members_changed();
DROP FUNCTION jmap_group_identities(uuid, uuid, uuid, char);
