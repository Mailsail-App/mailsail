-- name: CreateProvider :one
INSERT INTO sender_providers (id, tenant_id, kind, name, config_enc, inbound)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: ListProviders :many
SELECT * FROM sender_providers ORDER BY created_at;

-- name: GetProvider :one
SELECT * FROM sender_providers WHERE id = $1;

-- name: DeleteProvider :execrows
DELETE FROM sender_providers WHERE id = $1;

-- name: GetProviderAnyTenant :one
-- System scope: webhooks arrive without a session and name the provider.
SELECT * FROM sender_providers WHERE id = $1 AND kind = $2;
