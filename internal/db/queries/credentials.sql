-- name: CreateCredential :one
INSERT INTO credentials (id, tenant_id, user_id, kind, name, secret_hash, scopes, external_id, data)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: ListUserCredentials :many
SELECT * FROM credentials WHERE user_id = $1 AND kind = $2 ORDER BY created_at, id;

-- name: GetCredentialBySecretHash :one
SELECT * FROM credentials WHERE secret_hash = $1;

-- name: GetCredentialByExternalID :one
SELECT * FROM credentials WHERE external_id = $1 AND kind = 'passkey';

-- name: UpdateCredentialData :exec
UPDATE credentials SET data = $2, last_used_at = now() WHERE id = $1;

-- name: TouchCredential :exec
UPDATE credentials SET last_used_at = now() WHERE id = $1;

-- name: DeleteUserCredential :execrows
DELETE FROM credentials WHERE id = $1 AND user_id = $2 AND kind = $3;

-- name: DeleteUserCredentialsOfKinds :execrows
DELETE FROM credentials WHERE user_id = $1 AND kind = ANY(sqlc.arg(kinds)::text[]);
