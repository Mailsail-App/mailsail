-- name: CountTenants :one
SELECT count(*) FROM tenants;

-- name: CreateTenant :one
INSERT INTO tenants (id, name) VALUES ($1, $2) RETURNING *;

-- name: GetTenant :one
SELECT * FROM tenants WHERE id = $1;

-- name: LockSetup :exec
-- Serialises first-run setup so two concurrent requests cannot both create
-- the first tenant.
SELECT pg_advisory_xact_lock(5527001);

-- name: TenantByHostedSubdomain :one
-- The workspace a hosted subdomain's web address belongs to.
SELECT id, name FROM tenants WHERE hosted_subdomain = $1 AND deleted_at IS NULL;
