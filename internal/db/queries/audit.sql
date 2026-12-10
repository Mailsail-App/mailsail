-- name: CreateAuditLog :exec
INSERT INTO audit_logs (id, tenant_id, actor_id, action, target, detail, ip)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: ListAuditLogs :many
SELECT a.*, COALESCE(u.email, '') AS actor_email
FROM audit_logs a LEFT JOIN users u ON u.id = a.actor_id
WHERE (sqlc.narg(before)::uuid IS NULL OR a.id < sqlc.narg(before)::uuid)
ORDER BY a.id DESC
LIMIT $1;
