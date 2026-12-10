-- +goose Up
-- Change recording in batches. Row-level triggers updated an account's
-- jmap_state row once per changed message; within one transaction each
-- update has to find the newest of all earlier versions of that row, so a
-- bulk insert (an import) took quadratic time. messages and threads now
-- record each statement's changes at once: one jmap_state update per
-- account reserves a block of modseqs for the statement.

-- +goose StatementBegin
CREATE FUNCTION jmap_record_batch(p_tenant uuid[], p_mailbox uuid[], p_type text[], p_object uuid[], p_change char[], p_counts boolean[])
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
  mb uuid;
BEGIN
  -- Rows for accounts still there, in order; repeated updates of one
  -- object in one statement are recorded once, at the last position.
  CREATE TEMP TABLE IF NOT EXISTS jmap_batch (
    tenant_id uuid, mailbox_id uuid, type text, object_id uuid, change char(1), counts_only boolean, rn bigint
  ) ON COMMIT DROP;
  TRUNCATE jmap_batch;
  INSERT INTO jmap_batch
  SELECT tenant_id, mailbox_id, type, object_id, change, counts_only,
         row_number() OVER (PARTITION BY mailbox_id ORDER BY ord)
  FROM (
    SELECT DISTINCT ON (u.mailbox_id, u.type, u.object_id, u.change) u.*
    FROM unnest(p_tenant, p_mailbox, p_type, p_object, p_change, p_counts) WITH ORDINALITY
         AS u(tenant_id, mailbox_id, type, object_id, change, counts_only, ord)
    WHERE EXISTS (SELECT 1 FROM mailboxes m WHERE m.id = u.mailbox_id)
    ORDER BY u.mailbox_id, u.type, u.object_id, u.change, u.ord DESC
  ) d;

  INSERT INTO jmap_state (mailbox_id, tenant_id)
  SELECT DISTINCT mailbox_id, tenant_id FROM jmap_batch
  ON CONFLICT (mailbox_id) DO NOTHING;

  -- Reserve n modseqs per account: rows get old modseq + rn, and each
  -- type's state becomes the modseq of its last row.
  WITH n AS (
    SELECT mailbox_id, count(*) AS cnt,
           max(rn) FILTER (WHERE type = 'Mailbox') AS mb,
           max(rn) FILTER (WHERE type = 'Email') AS em,
           max(rn) FILTER (WHERE type = 'Thread') AS th,
           max(rn) FILTER (WHERE type = 'Identity') AS id,
           max(rn) FILTER (WHERE type = 'EmailSubmission') AS sub,
           max(rn) FILTER (WHERE type = 'VacationResponse') AS vac
    FROM jmap_batch GROUP BY mailbox_id
  ), up AS (
    UPDATE jmap_state s SET
      modseq           = s.modseq + n.cnt,
      mailbox_state    = coalesce(s.modseq + n.mb, s.mailbox_state),
      email_state      = coalesce(s.modseq + n.em, s.email_state),
      thread_state     = coalesce(s.modseq + n.th, s.thread_state),
      identity_state   = coalesce(s.modseq + n.id, s.identity_state),
      submission_state = coalesce(s.modseq + n.sub, s.submission_state),
      vacation_state   = coalesce(s.modseq + n.vac, s.vacation_state)
    FROM n WHERE s.mailbox_id = n.mailbox_id
    RETURNING s.mailbox_id, s.modseq - n.cnt AS base
  )
  INSERT INTO jmap_changes (mailbox_id, modseq, tenant_id, type, object_id, change, counts_only)
  SELECT b.mailbox_id, up.base + b.rn, b.tenant_id, b.type, b.object_id, b.change, b.counts_only
  FROM jmap_batch b JOIN up ON up.mailbox_id = b.mailbox_id;

  -- Delivered at commit; identical payloads in one transaction are sent once.
  FOR mb IN SELECT DISTINCT mailbox_id FROM jmap_batch LOOP
    PERFORM pg_notify('jmap', mb::text);
  END LOOP;
  TRUNCATE jmap_batch;
END
$$;

-- One change, for the row-level triggers of the other tables.
CREATE OR REPLACE FUNCTION jmap_record(p_tenant uuid, p_mailbox uuid, p_type text, p_object uuid, p_change char, p_counts boolean)
RETURNS void LANGUAGE plpgsql AS $$
BEGIN
  PERFORM jmap_record_batch(ARRAY[p_tenant], ARRAY[p_mailbox], ARRAY[p_type], ARRAY[p_object], ARRAY[p_change], ARRAY[p_counts]);
END
$$;

CREATE FUNCTION jmap_messages_inserted() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM jmap_record_batch(array_agg(tenant_id ORDER BY o, k), array_agg(mailbox_id ORDER BY o, k), array_agg(type ORDER BY o, k),
                            array_agg(object_id ORDER BY o, k), array_agg(change ORDER BY o, k), array_agg(counts ORDER BY o, k))
  FROM (
    SELECT n.o, k, n.tenant_id, n.mailbox_id, c.type, c.object_id, c.change, c.counts
    FROM (SELECT *, row_number() OVER () AS o FROM new_rows) n
    CROSS JOIN LATERAL (VALUES
      (1, 'Email', n.id, 'c'::char, false),
      (2, 'Thread', n.thread_id, 'u'::char, false),
      (3, 'Mailbox', n.folder_id, 'u'::char, true)
    ) AS c(k, type, object_id, change, counts)
  ) x HAVING count(*) > 0;
  RETURN NULL;
END
$$;

CREATE FUNCTION jmap_messages_deleted() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM jmap_record_batch(array_agg(tenant_id ORDER BY o, k), array_agg(mailbox_id ORDER BY o, k), array_agg(type ORDER BY o, k),
                            array_agg(object_id ORDER BY o, k), array_agg(change ORDER BY o, k), array_agg(counts ORDER BY o, k))
  FROM (
    SELECT n.o, k, n.tenant_id, n.mailbox_id, c.type, c.object_id, c.change, c.counts
    FROM (SELECT *, row_number() OVER () AS o FROM old_rows) n
    CROSS JOIN LATERAL (VALUES
      (1, 'Email', n.id, 'd'::char, false),
      (2, 'Thread', n.thread_id, 'u'::char, false),
      (3, 'Mailbox', n.folder_id, 'u'::char, true)
    ) AS c(k, type, object_id, change, counts)
  ) x HAVING count(*) > 0;
  RETURN NULL;
END
$$;

CREATE FUNCTION jmap_messages_updated() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM jmap_record_batch(array_agg(tenant_id ORDER BY o, k), array_agg(mailbox_id ORDER BY o, k), array_agg(type ORDER BY o, k),
                            array_agg(object_id ORDER BY o, k), array_agg(change ORDER BY o, k), array_agg(counts ORDER BY o, k))
  FROM (
    SELECT n.o, c.k, n.tenant_id, n.mailbox_id, c.type, c.object_id, 'u'::char AS change, c.counts
    FROM (
      SELECT nr.*, orow.folder_id AS old_folder, orow.thread_id AS old_thread, orow.keywords AS old_keywords,
             row_number() OVER () AS o
      FROM new_rows nr JOIN old_rows orow ON orow.id = nr.id
    ) n
    CROSS JOIN LATERAL (VALUES
      (1, 'Email', n.id, false,
         n.folder_id IS DISTINCT FROM n.old_folder OR n.keywords IS DISTINCT FROM n.old_keywords OR n.thread_id IS DISTINCT FROM n.old_thread),
      (2, 'Mailbox', n.old_folder, true, n.folder_id IS DISTINCT FROM n.old_folder),
      (3, 'Mailbox', n.folder_id, true,
         n.folder_id IS DISTINCT FROM n.old_folder OR ('$seen' = ANY (n.keywords)) IS DISTINCT FROM ('$seen' = ANY (n.old_keywords))),
      (4, 'Thread', n.old_thread, false, n.thread_id IS DISTINCT FROM n.old_thread),
      (5, 'Thread', n.thread_id, false, n.thread_id IS DISTINCT FROM n.old_thread)
    ) AS c(k, type, object_id, counts, applies)
    WHERE c.applies
  ) x HAVING count(*) > 0;
  RETURN NULL;
END
$$;

CREATE FUNCTION jmap_threads_inserted() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM jmap_record_batch(array_agg(tenant_id), array_agg(mailbox_id), array_agg('Thread'::text), array_agg(id),
                            array_agg('c'::char), array_agg(false))
  FROM new_rows HAVING count(*) > 0;
  RETURN NULL;
END
$$;

CREATE FUNCTION jmap_threads_deleted() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM jmap_record_batch(array_agg(tenant_id), array_agg(mailbox_id), array_agg('Thread'::text), array_agg(id),
                            array_agg('d'::char), array_agg(false))
  FROM old_rows HAVING count(*) > 0;
  RETURN NULL;
END
$$;
-- +goose StatementEnd

DROP TRIGGER jmap_messages ON messages;
DROP TRIGGER jmap_threads ON threads;
DROP FUNCTION jmap_messages_changed(), jmap_threads_changed();
CREATE TRIGGER jmap_messages_insert AFTER INSERT ON messages REFERENCING NEW TABLE AS new_rows
  FOR EACH STATEMENT EXECUTE FUNCTION jmap_messages_inserted();
CREATE TRIGGER jmap_messages_update AFTER UPDATE ON messages REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows
  FOR EACH STATEMENT EXECUTE FUNCTION jmap_messages_updated();
CREATE TRIGGER jmap_messages_delete AFTER DELETE ON messages REFERENCING OLD TABLE AS old_rows
  FOR EACH STATEMENT EXECUTE FUNCTION jmap_messages_deleted();
CREATE TRIGGER jmap_threads_insert AFTER INSERT ON threads REFERENCING NEW TABLE AS new_rows
  FOR EACH STATEMENT EXECUTE FUNCTION jmap_threads_inserted();
CREATE TRIGGER jmap_threads_delete AFTER DELETE ON threads REFERENCING OLD TABLE AS old_rows
  FOR EACH STATEMENT EXECUTE FUNCTION jmap_threads_deleted();

-- +goose Down
DROP TRIGGER jmap_threads_delete ON threads;
DROP TRIGGER jmap_threads_insert ON threads;
DROP TRIGGER jmap_messages_delete ON messages;
DROP TRIGGER jmap_messages_update ON messages;
DROP TRIGGER jmap_messages_insert ON messages;
DROP FUNCTION jmap_threads_deleted(), jmap_threads_inserted(), jmap_messages_updated(), jmap_messages_deleted(), jmap_messages_inserted();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jmap_record(p_tenant uuid, p_mailbox uuid, p_type text, p_object uuid, p_change char, p_counts boolean)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
  m bigint;
BEGIN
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
-- +goose StatementEnd

CREATE TRIGGER jmap_messages AFTER INSERT OR UPDATE OR DELETE ON messages FOR EACH ROW EXECUTE FUNCTION jmap_messages_changed();
CREATE TRIGGER jmap_threads AFTER INSERT OR DELETE ON threads FOR EACH ROW EXECUTE FUNCTION jmap_threads_changed();
DROP FUNCTION jmap_record_batch(uuid[], uuid[], text[], uuid[], char[], boolean[]);
