-- +goose Up
-- Counts per folder, kept up to date by triggers, so that mailbox lists
-- and the message list's total do not count a million rows each time.
-- folder_threads holds how many messages (and unread ones) each thread has
-- in each folder; folder_counts sums it up.
CREATE TABLE folder_threads (
  folder_id uuid NOT NULL REFERENCES folders (id) ON DELETE CASCADE,
  thread_id uuid NOT NULL,
  tenant_id uuid NOT NULL,
  messages  integer NOT NULL,
  unread    integer NOT NULL,
  PRIMARY KEY (folder_id, thread_id)
);
CREATE INDEX folder_threads_tenant_idx ON folder_threads (tenant_id);

CREATE TABLE folder_counts (
  folder_id      uuid PRIMARY KEY REFERENCES folders (id) ON DELETE CASCADE,
  tenant_id      uuid NOT NULL,
  total          bigint NOT NULL DEFAULT 0,
  unread         bigint NOT NULL DEFAULT 0,
  threads        bigint NOT NULL DEFAULT 0,
  unread_threads bigint NOT NULL DEFAULT 0
);
CREATE INDEX folder_counts_tenant_idx ON folder_counts (tenant_id);

INSERT INTO folder_threads (folder_id, thread_id, tenant_id, messages, unread)
SELECT folder_id, thread_id, tenant_id, count(*), count(*) FILTER (WHERE NOT ('$seen' = ANY (keywords)))
FROM messages GROUP BY folder_id, thread_id, tenant_id;
INSERT INTO folder_counts (folder_id, tenant_id, total, unread, threads, unread_threads)
SELECT folder_id, tenant_id, sum(messages), sum(unread), count(*), count(*) FILTER (WHERE unread > 0)
FROM folder_threads GROUP BY folder_id, tenant_id;

-- Applies the changes one statement made to messages, given per folder
-- and thread: dm messages more (or fewer), du of them unread. It runs as
-- the owner (each row's tenant comes from the messages themselves) so that
-- cascaded deletes and system jobs keep the counts right too. Rows are
-- written in key order, so concurrent statements lock them in the same
-- order and do not deadlock on them.
-- +goose StatementBegin
CREATE FUNCTION folder_counts_merge(f uuid[], th uuid[], tn uuid[], dm integer[], du integer[]) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
  WITH d AS (
    SELECT x.folder_id, x.thread_id, x.tenant_id, x.dm, x.du
    FROM unnest(f, th, tn, dm, du) AS x (folder_id, thread_id, tenant_id, dm, du)
    WHERE EXISTS (SELECT 1 FROM folders WHERE folders.id = x.folder_id)
  ), up AS (
    INSERT INTO folder_threads AS ft (folder_id, thread_id, tenant_id, messages, unread)
    SELECT folder_id, thread_id, tenant_id, dm, du FROM d ORDER BY folder_id, thread_id
    ON CONFLICT (folder_id, thread_id) DO UPDATE
      SET messages = ft.messages + excluded.messages, unread = ft.unread + excluded.unread
    RETURNING ft.folder_id, ft.tenant_id, ft.thread_id, ft.messages, ft.unread
  ), per_folder AS (
    SELECT up.folder_id, up.tenant_id, sum(d.dm) AS dm, sum(d.du) AS du,
           sum((up.messages > 0)::int - (up.messages - d.dm > 0)::int) AS dt,
           sum((up.unread > 0)::int - (up.unread - d.du > 0)::int) AS dut
    FROM up JOIN d ON d.folder_id = up.folder_id AND d.thread_id = up.thread_id
    GROUP BY up.folder_id, up.tenant_id
  )
  INSERT INTO folder_counts AS fc (folder_id, tenant_id, total, unread, threads, unread_threads)
  SELECT folder_id, tenant_id, dm, du, dt, dut FROM per_folder ORDER BY folder_id
  ON CONFLICT (folder_id) DO UPDATE
    SET total = fc.total + excluded.total, unread = fc.unread + excluded.unread,
        threads = fc.threads + excluded.threads, unread_threads = fc.unread_threads + excluded.unread_threads;
  DELETE FROM folder_threads ft USING unnest(f, th) AS k (folder_id, thread_id)
  WHERE ft.folder_id = k.folder_id AND ft.thread_id = k.thread_id AND ft.messages <= 0;
$$;

CREATE FUNCTION folder_counts_inserted() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  PERFORM folder_counts_merge(array_agg(folder_id), array_agg(thread_id), array_agg(tenant_id), array_agg(dm), array_agg(du))
  FROM (SELECT folder_id, thread_id, tenant_id, count(*)::int AS dm, count(*) FILTER (WHERE NOT ('$seen' = ANY (keywords)))::int AS du
        FROM new_rows GROUP BY folder_id, thread_id, tenant_id) g
  HAVING count(*) > 0;
  RETURN NULL;
END $$;

CREATE FUNCTION folder_counts_deleted() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  PERFORM folder_counts_merge(array_agg(folder_id), array_agg(thread_id), array_agg(tenant_id), array_agg(dm), array_agg(du))
  FROM (SELECT folder_id, thread_id, tenant_id, -count(*)::int AS dm, -count(*) FILTER (WHERE NOT ('$seen' = ANY (keywords)))::int AS du
        FROM old_rows GROUP BY folder_id, thread_id, tenant_id) g
  HAVING count(*) > 0;
  RETURN NULL;
END $$;

-- An update counts only when it moves a message to another folder or
-- thread, or reads or unreads it.
CREATE FUNCTION folder_counts_updated() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  PERFORM folder_counts_merge(array_agg(folder_id), array_agg(thread_id), array_agg(tenant_id), array_agg(dm), array_agg(du))
  FROM (SELECT folder_id, thread_id, tenant_id, sum(dm)::int AS dm, sum(du)::int AS du FROM (
          SELECT folder_id, thread_id, tenant_id, 1 AS dm, (NOT ('$seen' = ANY (keywords)))::int AS du FROM new_rows
          UNION ALL
          SELECT folder_id, thread_id, tenant_id, -1, -(NOT ('$seen' = ANY (keywords)))::int FROM old_rows
        ) c GROUP BY folder_id, thread_id, tenant_id HAVING sum(dm) <> 0 OR sum(du) <> 0) g
  HAVING count(*) > 0;
  RETURN NULL;
END $$;
-- +goose StatementEnd

CREATE TRIGGER folder_counts_insert AFTER INSERT ON messages
  REFERENCING NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION folder_counts_inserted();
CREATE TRIGGER folder_counts_update AFTER UPDATE ON messages
  REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION folder_counts_updated();
CREATE TRIGGER folder_counts_delete AFTER DELETE ON messages
  REFERENCING OLD TABLE AS old_rows FOR EACH STATEMENT EXECUTE FUNCTION folder_counts_deleted();

ALTER TABLE folder_threads ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON folder_threads USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
ALTER TABLE folder_counts ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON folder_counts USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT ON folder_threads, folder_counts TO mailsail_app;

-- Full-text search. With row-level security PostgreSQL may not use the
-- text index (the match operator is not leakproof), so searching a large
-- mailbox for a rare word would read all of it. These functions run the
-- search as the owner, confined by hand to the caller's workspace (from
-- the same setting the policies use) and to one mailbox, and return only
-- ids and counts; reading the messages themselves still goes through the
-- policies. EXECUTE plans each search with its words, so a rare word uses
-- the index and a common one walks the date order.
-- +goose StatementBegin
CREATE FUNCTION search_message_ids(p_mailbox uuid, p_folder uuid, p_query tsquery, p_limit integer, p_offset integer)
RETURNS TABLE (id uuid, thread_id uuid)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  tenant uuid := app_tenant_id();
BEGIN
  IF tenant IS NULL THEN
    RETURN;
  END IF;
  RETURN QUERY EXECUTE
    'SELECT m.id, m.thread_id FROM messages m WHERE m.tenant_id = $1 AND m.mailbox_id = $2 AND m.search_tsv @@ $3'
    || CASE WHEN p_folder IS NULL THEN '' ELSE ' AND m.folder_id = $4' END
    || ' ORDER BY m.received_at DESC, m.id DESC LIMIT $5 OFFSET $6'
    USING tenant, p_mailbox, p_query, p_folder, p_limit, p_offset;
END $$;

CREATE FUNCTION search_message_count(p_mailbox uuid, p_folder uuid, p_query tsquery, p_threads boolean)
RETURNS bigint
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = public, pg_temp SET work_mem = '64MB' AS $$
DECLARE
  tenant uuid := app_tenant_id();
  n bigint;
BEGIN
  IF tenant IS NULL THEN
    RETURN 0;
  END IF;
  EXECUTE
    'SELECT ' || CASE WHEN p_threads THEN 'count(DISTINCT m.thread_id)' ELSE 'count(*)' END
    || ' FROM messages m WHERE m.tenant_id = $1 AND m.mailbox_id = $2 AND m.search_tsv @@ $3'
    || CASE WHEN p_folder IS NULL THEN '' ELSE ' AND m.folder_id = $4' END
    INTO n USING tenant, p_mailbox, p_query, p_folder;
  RETURN n;
END $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION search_message_ids(uuid, uuid, tsquery, integer, integer) FROM PUBLIC;
REVOKE ALL ON FUNCTION search_message_count(uuid, uuid, tsquery, boolean) FROM PUBLIC;
REVOKE ALL ON FUNCTION folder_counts_merge(uuid[], uuid[], uuid[], integer[], integer[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION search_message_ids(uuid, uuid, tsquery, integer, integer) TO mailsail_app;
GRANT EXECUTE ON FUNCTION search_message_count(uuid, uuid, tsquery, boolean) TO mailsail_app;

-- +goose Down
DROP FUNCTION search_message_count(uuid, uuid, tsquery, boolean);
DROP FUNCTION search_message_ids(uuid, uuid, tsquery, integer, integer);
DROP TRIGGER folder_counts_delete ON messages;
DROP TRIGGER folder_counts_update ON messages;
DROP TRIGGER folder_counts_insert ON messages;
DROP FUNCTION folder_counts_inserted(), folder_counts_deleted(), folder_counts_updated();
DROP FUNCTION folder_counts_merge(uuid[], uuid[], uuid[], integer[], integer[]);
DROP TABLE folder_counts, folder_threads;
