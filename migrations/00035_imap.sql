-- +goose Up
-- IMAP numbers the messages of each folder: a UID that only ever grows
-- (a message moved into a folder gets a new one there), and a MODSEQ that
-- grows whenever a message arrives in the folder or its keywords change.
-- Each comes from its own counter per folder (UIDNEXT may only move when
-- mail arrives). A transaction that writes to a
-- folder holds its counter row until it commits, so UIDs become visible in
-- the order they were handed out: a client that has seen UID n never sees
-- a new message below it.
CREATE SEQUENCE imap_uidvalidity_seq;
SELECT setval('imap_uidvalidity_seq', extract(epoch FROM now())::bigint);

CREATE TABLE imap_folder_uids (
  folder_id   uuid PRIMARY KEY REFERENCES folders (id) ON DELETE CASCADE,
  tenant_id   uuid NOT NULL,
  -- The next UID and MODSEQ to hand out.
  uid_next    bigint NOT NULL DEFAULT 1,
  modseq_next bigint NOT NULL DEFAULT 1,
  -- Changes when a folder's UIDs start over; a new folder gets a value no
  -- folder had before.
  uidvalidity bigint NOT NULL DEFAULT nextval('imap_uidvalidity_seq')
);
CREATE INDEX imap_folder_uids_tenant_idx ON imap_folder_uids (tenant_id);
ALTER TABLE imap_folder_uids ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON imap_folder_uids USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT ON imap_folder_uids TO mailsail_app;

ALTER TABLE messages ADD COLUMN uid bigint, ADD COLUMN modseq bigint;

-- Existing messages are numbered in the order they arrived. The change log
-- and the counts do not need to hear about it.
ALTER TABLE messages DISABLE TRIGGER jmap_messages_update;
ALTER TABLE messages DISABLE TRIGGER folder_counts_update;
UPDATE messages m SET uid = n.rn, modseq = n.rn
FROM (SELECT id, row_number() OVER (PARTITION BY folder_id ORDER BY received_at, id) AS rn FROM messages) n
WHERE n.id = m.id;
ALTER TABLE messages ENABLE TRIGGER jmap_messages_update;
ALTER TABLE messages ENABLE TRIGGER folder_counts_update;

INSERT INTO imap_folder_uids (folder_id, tenant_id, uid_next, modseq_next)
SELECT f.id, f.tenant_id, n, n
FROM folders f, LATERAL (SELECT coalesce(max(uid), 0) + 1 AS n FROM messages WHERE folder_id = f.id) m;

ALTER TABLE messages ALTER COLUMN uid SET NOT NULL, ALTER COLUMN modseq SET NOT NULL;
CREATE UNIQUE INDEX messages_folder_uid_key ON messages (folder_id, uid);

-- Hands out the next UID (modseq false) or MODSEQ (modseq true) of folder
-- f. Numbers are reserved in blocks (1, 2, 4, … up to 1024 per
-- transaction, folder and kind), and the rest of the block is kept in a
-- setting local to the transaction, so a statement that files 100 000
-- messages updates the counter row 100-odd times, not once per message.
-- Numbers left over in a block are never used.
-- +goose StatementBegin
CREATE FUNCTION imap_next(f uuid, tn uuid, modseq boolean) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  k   text := 'mailsail_imap.' || CASE WHEN modseq THEN 'm' ELSE 'u' END || replace(f::text, '-', '');
  cur text := current_setting(k, true);
  nxt bigint;
  lst bigint;
  sz  bigint := 1;
BEGIN
  IF cur IS NOT NULL AND cur <> '' THEN
    nxt := split_part(cur, ',', 1)::bigint;
    lst := split_part(cur, ',', 2)::bigint;
    IF nxt <= lst THEN
      PERFORM set_config(k, (nxt + 1) || ',' || lst || ',' || split_part(cur, ',', 3), true);
      RETURN nxt;
    END IF;
    sz := least(split_part(cur, ',', 3)::bigint * 2, 1024);
  END IF;
  IF modseq THEN
    INSERT INTO imap_folder_uids AS u (folder_id, tenant_id, modseq_next) VALUES (f, tn, 1 + sz)
    ON CONFLICT (folder_id) DO UPDATE SET modseq_next = u.modseq_next + sz
    RETURNING u.modseq_next - sz INTO nxt;
  ELSE
    INSERT INTO imap_folder_uids AS u (folder_id, tenant_id, uid_next) VALUES (f, tn, 1 + sz)
    ON CONFLICT (folder_id) DO UPDATE SET uid_next = u.uid_next + sz
    RETURNING u.uid_next - sz INTO nxt;
  END IF;
  PERFORM set_config(k, (nxt + 1) || ',' || (nxt + sz - 1) || ',' || sz, true);
  RETURN nxt;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION imap_messages_number() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' OR NEW.folder_id IS DISTINCT FROM OLD.folder_id THEN
    NEW.uid := imap_next(NEW.folder_id, NEW.tenant_id, false);
    NEW.modseq := imap_next(NEW.folder_id, NEW.tenant_id, true);
  ELSIF NEW.keywords IS DISTINCT FROM OLD.keywords THEN
    NEW.modseq := imap_next(NEW.folder_id, NEW.tenant_id, true);
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd

CREATE TRIGGER imap_messages_number BEFORE INSERT OR UPDATE OF folder_id, keywords ON messages
  FOR EACH ROW EXECUTE FUNCTION imap_messages_number();

-- Every folder has a counter from the start, so an empty folder already
-- has its UIDVALIDITY.
-- +goose StatementBegin
CREATE FUNCTION imap_folders_created() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  INSERT INTO imap_folder_uids (folder_id, tenant_id) VALUES (NEW.id, NEW.tenant_id) ON CONFLICT DO NOTHING;
  RETURN NULL;
END $$;
-- +goose StatementEnd

CREATE TRIGGER imap_folders_created AFTER INSERT ON folders FOR EACH ROW EXECUTE FUNCTION imap_folders_created();

-- +goose Down
DROP TRIGGER imap_folders_created ON folders;
DROP FUNCTION imap_folders_created();
DROP TRIGGER imap_messages_number ON messages;
DROP FUNCTION imap_messages_number();
DROP FUNCTION imap_next(uuid, uuid, boolean);
DROP INDEX messages_folder_uid_key;
ALTER TABLE messages DROP COLUMN uid, DROP COLUMN modseq;
DROP TABLE imap_folder_uids;
DROP SEQUENCE imap_uidvalidity_seq;
