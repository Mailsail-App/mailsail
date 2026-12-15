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

-- name: AttachPlatformRelay :execrows
-- System scope: gives hosted workspaces (one, or all when tenant_id is
-- null) the server's own relay, as their default unless they have one.
INSERT INTO sender_providers (id, tenant_id, kind, name, config_enc, outbound, is_default, platform)
SELECT gen_random_uuid(), t.id, @kind, 'Platform', ''::bytea, true,
       NOT EXISTS (SELECT 1 FROM sender_providers d WHERE d.tenant_id = t.id AND d.is_default), true
FROM tenants t
WHERE t.hosted_subdomain IS NOT NULL
  AND (sqlc.narg('tenant_id')::uuid IS NULL OR t.id = sqlc.narg('tenant_id')::uuid)
  AND NOT EXISTS (SELECT 1 FROM sender_providers p WHERE p.tenant_id = t.id AND p.platform)
ON CONFLICT DO NOTHING;

-- name: PlatformRelayOfMessage :one
-- System scope: the workspace's platform relay a message went out through.
SELECT p.* FROM outbound_jobs j
JOIN sender_providers p ON p.id = j.provider_id
WHERE j.provider_msg_id = @provider_msg_id AND p.platform;
