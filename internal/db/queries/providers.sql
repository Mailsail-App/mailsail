-- name: CreateProvider :one
INSERT INTO sender_providers (id, tenant_id, kind, name, config_enc, inbound, outbound)
VALUES ($1, $2, $3, $4, $5, $6, $7)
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

-- name: DefaultSender :one
SELECT * FROM sender_providers WHERE is_default AND outbound AND status = 'active';

-- name: ClearDefaultSender :exec
UPDATE sender_providers SET is_default = false WHERE is_default;

-- name: SetDefaultSender :execrows
UPDATE sender_providers SET is_default = true WHERE id = $1 AND outbound;

-- name: UpdateProviderConfig :exec
UPDATE sender_providers SET config_enc = $2 WHERE id = $1;
