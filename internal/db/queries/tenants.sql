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

-- name: LockWorkspaceNames :exec
-- Serialises renames so two workspaces cannot take one name at once.
SELECT pg_advisory_xact_lock(5527002);

-- name: WorkspaceNameTaken :one
SELECT EXISTS (
  SELECT 1 FROM tenants
  WHERE lower(btrim(name)) = lower(@name::text) AND id <> @id AND deleted_at IS NULL
);

-- name: RenameTenant :exec
UPDATE tenants SET name = @name WHERE id = @id;
