-- name: ResolveDomain :one
-- System scope. Mail is only accepted for verified domains, and at most one
-- tenant can have a given name verified. Deleted workspaces receive nothing.
SELECT d.id, d.tenant_id, d.name, d.alias_of FROM domains d JOIN tenants t ON t.id = d.tenant_id
WHERE d.name = $1 AND d.verified_at IS NOT NULL AND t.status <> 'deleted';

-- name: ResolveAliasTarget :one
-- System scope. The domain a domain alias stands for, while it is verified.
SELECT id, name FROM domains WHERE id = $1 AND verified_at IS NOT NULL;

-- name: ResolveAddress :one
-- System scope. A mailbox address wins over an alias.
SELECT m.id AS mailbox_id FROM mailboxes m WHERE m.domain_id = $1 AND m.address = $2
UNION ALL
SELECT a.mailbox_id FROM aliases a WHERE a.domain_id = $1 AND a.address = $2 AND NOT a.is_catch_all
LIMIT 1;

-- name: ResolveSender :one
-- The mailbox that may send as address at a domain: the mailbox or alias
-- with that address, else, at a domain alias, the one with the same local
-- part at the verified domain it stands for. Catch-alls send as nobody.
SELECT x.mailbox_id FROM (
  SELECT m.id AS mailbox_id, 0 AS ord FROM mailboxes m WHERE m.domain_id = @domain_id AND m.address = @address::text
  UNION ALL
  SELECT a.mailbox_id, 1 FROM aliases a WHERE a.domain_id = @domain_id AND a.address = @address::text AND NOT a.is_catch_all
  UNION ALL
  SELECT m.id, 2 FROM domains d JOIN domains t ON t.id = d.alias_of AND t.verified_at IS NOT NULL
    JOIN mailboxes m ON m.domain_id = t.id AND m.address = split_part(@address::text, '@', 1) || '@' || t.name
  WHERE d.id = @domain_id
  UNION ALL
  SELECT a.mailbox_id, 3 FROM domains d JOIN domains t ON t.id = d.alias_of AND t.verified_at IS NOT NULL
    JOIN aliases a ON a.domain_id = t.id AND NOT a.is_catch_all AND a.address = split_part(@address::text, '@', 1) || '@' || t.name
  WHERE d.id = @domain_id
) x ORDER BY x.ord LIMIT 1;

-- name: ResolveGroup :one
-- System scope. A group's address; mailboxes and aliases come first.
SELECT id FROM groups WHERE domain_id = $1 AND address = $2;

-- name: GroupSenderMailbox :one
-- The personal mailbox of a member of the group with this address, when the
-- group lets members send as it: mail sent as the group is filed there.
SELECT mm.mailbox_id FROM groups g
JOIN group_members gm ON gm.group_id = g.id
JOIN mailbox_members mm ON mm.user_id = gm.user_id AND mm.permission = 'owner'
JOIN mailboxes m ON m.id = mm.mailbox_id AND m.type = 'personal'
WHERE g.domain_id = @domain_id AND g.address = @address::text AND g.members_send
  AND gm.user_id = @user_id AND (sqlc.narg(mailbox_id)::uuid IS NULL OR mm.mailbox_id = sqlc.narg(mailbox_id)::uuid)
ORDER BY m.created_at LIMIT 1;

-- name: ResolveCatchAll :one
SELECT mailbox_id FROM aliases WHERE domain_id = $1 AND is_catch_all;

-- name: UpsertBlob :one
-- Takes one reference on the blob, creating its row if needed.
INSERT INTO blobs (id, tenant_id, storage_key, size, sha256, ref_count)
VALUES ($1, $2, $3, $4, $5, 1)
ON CONFLICT (tenant_id, sha256) DO UPDATE SET ref_count = blobs.ref_count + 1
RETURNING *;

-- name: ReleaseBlob :exec
UPDATE blobs SET ref_count = ref_count - 1 WHERE id = $1 AND ref_count > 0;

-- name: GetBlob :one
SELECT * FROM blobs WHERE id = $1;

-- name: CreateDelivery :execrows
-- Affects no row when the relay already delivered this message.
INSERT INTO inbound_deliveries (id, tenant_id, raw_blob_id, source, provider_id, mail_from, helo, remote_ip, recipients, relay_verdicts, external_id, trace_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
ON CONFLICT (tenant_id, source, external_id) WHERE external_id IS NOT NULL DO NOTHING;

-- name: GetDelivery :one
SELECT * FROM inbound_deliveries WHERE id = $1;

-- name: MarkDeliveryProcessed :exec
UPDATE inbound_deliveries SET processed_at = now() WHERE id = $1 AND processed_at IS NULL;

-- name: CreateFolder :exec
INSERT INTO folders (id, tenant_id, mailbox_id, name, role, sort_order)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (mailbox_id, role) WHERE role IS NOT NULL DO NOTHING;

-- name: ListFolders :many
SELECT * FROM folders WHERE mailbox_id = $1 ORDER BY sort_order, name;

-- name: FolderByRole :one
SELECT * FROM folders WHERE mailbox_id = $1 AND role = $2;

-- name: GetFolder :one
SELECT * FROM folders WHERE id = $1;

-- name: FolderCounts :many
-- Kept up to date by triggers on messages (migration 00016).
SELECT c.folder_id, c.total, c.unread
FROM folder_counts c JOIN folders f ON f.id = c.folder_id WHERE f.mailbox_id = $1;

-- name: ThreadsReferencedBy :many
-- Threads of messages this message replies to (its In-Reply-To and
-- References), within one mailbox.
SELECT DISTINCT thread_id FROM messages
WHERE mailbox_id = $1 AND message_id_hdr <> '' AND message_id_hdr = ANY (@ids::text[]);

-- name: ThreadsReferencing :many
-- Threads of messages that arrived earlier but reply to this one.
SELECT DISTINCT thread_id FROM messages
WHERE mailbox_id = $1 AND (references_hdr @> ARRAY[@message_id::text] OR in_reply_to @> ARRAY[@message_id::text]);

-- name: CreateThread :exec
INSERT INTO threads (id, tenant_id, mailbox_id, subject_norm, last_message_at)
VALUES ($1, $2, $3, $4, $5);

-- name: TouchThread :exec
UPDATE threads SET last_message_at = greatest(last_message_at, @at::timestamptz) WHERE id = $1;

-- name: MergeThreads :exec
-- Moves the messages of the listed threads into the target and deletes them.
WITH moved AS (
  UPDATE messages SET thread_id = @target WHERE thread_id = ANY (@sources::uuid[]) RETURNING 1
)
DELETE FROM threads WHERE id = ANY (@sources::uuid[]);

-- name: InsertMessage :one
-- ON CONFLICT makes re-processing a delivery harmless. Returns no row when
-- the message already exists.
INSERT INTO messages (
  id, tenant_id, mailbox_id, folder_id, thread_id, delivery_id,
  message_id_hdr, in_reply_to, references_hdr, from_addr, from_name, to_addrs, cc_addrs, reply_to,
  subject, preview, size, has_attachment, keywords, sent_at, received_at, raw_blob_id,
  spf, dkim, dmarc, dmarc_policy, spam_score, auth_details, search_tsv, bcc_addrs, sent_at_offset
) VALUES (
  $1, $2, $3, $4, $5, $6,
  $7, $8, $9, $10, $11, $12, $13, $14,
  $15, $16, $17, $18, $19, $20, $21, $22,
  $23, $24, $25, $26, $27, $28, to_tsvector('simple', @search_text::text), @bcc_addrs, @sent_at_offset
)
ON CONFLICT (mailbox_id, delivery_id) DO NOTHING
RETURNING id;

-- name: MessageExists :one
SELECT EXISTS (SELECT 1 FROM messages WHERE mailbox_id = $1 AND delivery_id = $2)::boolean;

-- name: InsertAttachment :exec
INSERT INTO attachments (id, tenant_id, message_id, part_id, filename, content_type, content_id, size, blob_id, is_inline)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);

-- name: ListMessages :many
-- Newest first, keyset-paginated on (received_at, id).
SELECT id, mailbox_id, folder_id, thread_id, from_addr, from_name, to_addrs, subject, preview, size,
       has_attachment, keywords, sent_at, received_at, spf, dkim, dmarc, spam_score
FROM messages
WHERE folder_id = @folder_id
  AND (sqlc.narg(before_at)::timestamptz IS NULL OR (received_at, id) < (sqlc.narg(before_at)::timestamptz, sqlc.narg(before_id)::uuid))
ORDER BY received_at DESC, id DESC
LIMIT @lim;

-- name: SearchMessages :many
SELECT id, mailbox_id, folder_id, thread_id, from_addr, from_name, to_addrs, subject, preview, size,
       has_attachment, keywords, sent_at, received_at, spf, dkim, dmarc, spam_score
FROM messages
-- The search runs in search_message_ids so that it can use the text index
-- (see migration 00016); the rows are read here, under the policies.
WHERE id IN (SELECT s.id FROM search_message_ids(@mailbox_id::uuid, NULL, to_tsquery('simple', @query::text), @lim::int, 0) s)
ORDER BY received_at DESC, id DESC;

-- name: GetMessage :one
SELECT * FROM messages WHERE id = $1;

-- name: ListAttachments :many
SELECT * FROM attachments WHERE message_id = $1 ORDER BY part_id;

-- name: MailboxesForUser :many
SELECT m.*, mm.permission FROM mailboxes m
JOIN mailbox_members mm ON mm.mailbox_id = m.id
WHERE mm.user_id = $1
ORDER BY m.address;

-- name: MailboxPermission :one
SELECT permission FROM mailbox_members WHERE mailbox_id = $1 AND user_id = $2;

-- name: RetainBlob :exec
UPDATE blobs SET ref_count = ref_count + 1 WHERE id = $1;

-- name: LockMailbox :exec
-- Serialises thread assignment within one mailbox for the transaction.
SELECT pg_advisory_xact_lock(hashtextextended(@lock_key::text, 0));

-- name: ThreadLabelKeywords :many
-- The labels on a thread's messages, which a new message in it takes on.
SELECT DISTINCT l.keyword::text FROM mail_labels l
WHERE l.mailbox_id = $1
  AND EXISTS (SELECT 1 FROM messages m WHERE m.thread_id = $2 AND m.keywords @> ARRAY[l.keyword]);
