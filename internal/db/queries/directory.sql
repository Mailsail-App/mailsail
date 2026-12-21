-- name: CreateMailbox :one
INSERT INTO mailboxes (id, tenant_id, domain_id, address, display_name, type, quota_bytes)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: GetMailbox :one
SELECT * FROM mailboxes WHERE id = $1;

-- name: ListMailboxes :many
SELECT * FROM mailboxes ORDER BY address;

-- name: UpdateMailbox :one
UPDATE mailboxes SET display_name = $2, quota_bytes = $3 WHERE id = $1 RETURNING *;

-- name: DeleteMailbox :execrows
DELETE FROM mailboxes WHERE id = $1;

-- name: AddressTaken :one
SELECT (EXISTS (SELECT 1 FROM mailboxes m WHERE m.domain_id = $1 AND m.address = $2)
     OR EXISTS (SELECT 1 FROM aliases a WHERE a.domain_id = $1 AND a.address = $2)
     OR EXISTS (SELECT 1 FROM groups g WHERE g.domain_id = $1 AND g.address = $2)
     OR EXISTS (SELECT 1 FROM rooms r WHERE r.domain_id = $1 AND r.address = $2))::boolean AS taken;

-- name: UpsertMailboxMember :exec
INSERT INTO mailbox_members (mailbox_id, user_id, tenant_id, permission)
VALUES ($1, $2, $3, $4)
ON CONFLICT (mailbox_id, user_id) DO UPDATE SET permission = EXCLUDED.permission;

-- name: DeleteMailboxMember :execrows
DELETE FROM mailbox_members WHERE mailbox_id = $1 AND user_id = $2;

-- name: ListMailboxMembers :many
SELECT mm.mailbox_id, mm.user_id, mm.permission, u.email, u.display_name
FROM mailbox_members mm JOIN users u ON u.id = mm.user_id
ORDER BY u.email;

-- name: CreateAlias :one
INSERT INTO aliases (id, tenant_id, mailbox_id, domain_id, address, is_catch_all)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: ListAliases :many
SELECT * FROM aliases ORDER BY address;

-- name: DeleteAlias :execrows
DELETE FROM aliases WHERE id = $1;

-- name: CountMailboxAliases :one
SELECT count(*) FROM aliases WHERE mailbox_id = $1 AND NOT is_catch_all;
