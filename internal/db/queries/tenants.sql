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
-- The workspace a hosted subdomain's web address belongs to, or belonged
-- to until its last change.
SELECT id, name FROM tenants WHERE (hosted_subdomain = $1 OR previous_subdomain = $1) AND deleted_at IS NULL;

-- name: RenameTenant :exec
UPDATE tenants SET name = @name WHERE id = @id;

-- name: LockSubdomains :exec
-- Serialises giving out free subdomains: a name may be one workspace's
-- address or another's previous one, which no constraint sees.
SELECT pg_advisory_xact_lock(5527002);

-- name: SubdomainTaken :one
SELECT EXISTS (
  SELECT 1 FROM tenants
  WHERE (hosted_subdomain = @subdomain::text OR previous_subdomain = @subdomain::text) AND id <> @id
);

-- name: SetTenantSubdomain :exec
UPDATE tenants SET hosted_subdomain = @subdomain, previous_subdomain = @previous WHERE id = @id;

-- name: CountRecentAudit :one
SELECT count(*) FROM audit_logs
WHERE tenant_id = @tenant_id AND action = @action AND created_at > now() - interval '7 days';

-- name: RenameHostedDomain :many
UPDATE domains SET name = @new_name WHERE tenant_id = @tenant_id AND name = @old_name RETURNING id;

-- name: RenameMailboxesDomain :exec
UPDATE mailboxes SET address = split_part(address, '@', 1) || '@' || @new_name::text WHERE domain_id = @domain_id;

-- name: RenameAliasesDomain :exec
UPDATE aliases SET address = split_part(address, '@', 1) || '@' || @new_name::text WHERE domain_id = @domain_id;

-- name: RenameUsersDomain :exec
UPDATE users SET email = split_part(email, '@', 1) || '@' || @new_name::text, updated_at = now()
WHERE tenant_id = @tenant_id AND split_part(email, '@', 2) = @old_name::text;
