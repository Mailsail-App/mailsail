-- name: CreateSession :exec
INSERT INTO sessions (id, tenant_id, user_id, token_hash, expires_at, ip, user_agent, method)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: GetSessionByTokenHash :one
SELECT * FROM sessions WHERE token_hash = $1 AND expires_at > now();

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = now(), expires_at = $2 WHERE id = $1;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE id = $1;

-- name: DeleteUserSessionsExcept :exec
DELETE FROM sessions WHERE user_id = $1 AND id <> $2;

-- name: DeleteUserSessions :exec
DELETE FROM sessions WHERE user_id = $1;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at <= now();

-- name: GetSessionIdentity :one
SELECT s.id AS session_id, s.expires_at,
       u.id AS user_id, u.tenant_id, u.email, u.display_name, u.role, u.status,
       (u.totp_enabled_at IS NOT NULL)::boolean AS totp_enabled,
       t.name AS tenant_name, t.status AS tenant_status
FROM sessions s
JOIN users u ON u.id = s.user_id
JOIN tenants t ON t.id = u.tenant_id
WHERE s.token_hash = $1 AND s.expires_at > now();
