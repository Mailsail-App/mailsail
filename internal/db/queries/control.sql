-- Control plane: system scope only.

-- name: CreateHostedTenant :one
INSERT INTO tenants (id, name, plan, quota_users, quota_storage_bytes, daily_send_limit,
                     billing_status, trial_ends_at, hosted_subdomain, team_size)
VALUES (@id, @name, @plan, @quota_users, @quota_storage_bytes, @daily_send_limit,
        @billing_status, @trial_ends_at, @hosted_subdomain, sqlc.narg(team_size))
RETURNING *;

-- name: ListTenantsPage :many
SELECT * FROM tenants
WHERE (@query::text = '' OR name ILIKE '%' || @query || '%' OR hosted_subdomain ILIKE '%' || @query || '%'
       OR id::text = @query)
  AND (@status::text = '' OR status = @status)
ORDER BY created_at DESC, id DESC
LIMIT @lim OFFSET @off;

-- name: UpdateTenantPlan :one
UPDATE tenants SET plan = @plan, quota_users = @quota_users, quota_storage_bytes = @quota_storage_bytes,
  daily_send_limit = @daily_send_limit
WHERE id = @id
RETURNING *;

-- name: SetTenantStatus :one
UPDATE tenants SET status = @status, status_reason = @status_reason WHERE id = @id RETURNING *;

-- name: SetTenantBilling :one
-- Unpaid (past due or canceled) workspaces start their grace period the
-- first time; paying ends it.
UPDATE tenants SET
  billing_status = @billing_status,
  trial_ends_at  = CASE WHEN @billing_status = 'trialing' THEN sqlc.narg(trial_ends_at) ELSE trial_ends_at END,
  unpaid_since   = CASE WHEN @billing_status IN ('past_due', 'canceled') THEN COALESCE(unpaid_since, now()) ELSE NULL END
WHERE id = @id
RETURNING *;

-- name: TenantsUnpaidSince :many
-- Active workspaces unpaid, or with a trial ended, since before @before.
SELECT id FROM tenants
WHERE status = 'active'
  AND (unpaid_since < @before OR (billing_status = 'trialing' AND trial_ends_at < @before));

-- name: TenantUsage :one
SELECT
  (SELECT count(*) FROM users u WHERE u.tenant_id = @id)::bigint AS users,
  (SELECT count(*) FROM mailboxes m WHERE m.tenant_id = @id)::bigint AS mailboxes,
  (SELECT count(*) FROM domains d WHERE d.tenant_id = @id)::bigint AS domains,
  ((SELECT COALESCE(sum(b.size), 0) FROM blobs b WHERE b.tenant_id = @id)
   + (SELECT COALESCE(sum(p.size), 0) FROM drive_file_parts p WHERE p.tenant_id = @id)
   + (SELECT COALESCE(sum(up.size), 0) FROM drive_uploads up WHERE up.tenant_id = @id))::bigint AS storage_bytes,
  (SELECT COALESCE(sum(cardinality(j.recipients)), 0) FROM outbound_jobs j
    WHERE j.tenant_id = @id AND j.status <> 'cancelled'
      AND j.created_at >= date_trunc('day', now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC')::bigint AS sent_today;

-- name: RecordOperatorAction :exec
INSERT INTO operator_actions (id, operator, action, tenant_id, detail, ip)
VALUES (@id, @operator, @action, @tenant_id, @detail, @ip);

-- name: ListOperatorActions :many
SELECT * FROM operator_actions
WHERE (sqlc.narg(tenant_id)::uuid IS NULL OR tenant_id = sqlc.narg(tenant_id))
ORDER BY created_at DESC, id DESC
LIMIT @lim;

-- name: UseControlNonce :execrows
INSERT INTO control_nonces (nonce) VALUES (@nonce) ON CONFLICT DO NOTHING;

-- name: PurgeControlNonces :exec
DELETE FROM control_nonces WHERE seen_at < @before;

-- name: DeleteTenant :exec
DELETE FROM tenants WHERE id = @id;

-- name: DeleteTenantSessions :exec
DELETE FROM sessions WHERE tenant_id = @id;

-- name: MarkTenantDeleted :one
UPDATE tenants SET status = 'deleted', status_reason = @reason, deleted_at = now()
WHERE id = @id AND status <> 'deleted'
RETURNING *;

-- name: RestoreTenant :one
UPDATE tenants SET status = 'active', status_reason = '', deleted_at = NULL
WHERE id = @id AND status = 'deleted'
RETURNING *;

-- name: TenantsToPurge :many
SELECT id FROM tenants WHERE status = 'deleted' AND deleted_at < @before;

-- name: TenantStorageKeys :many
-- Every object a workspace has in storage.
SELECT b.storage_key FROM blobs b WHERE b.tenant_id = @id
UNION ALL SELECT p.storage_key FROM drive_file_parts p WHERE p.tenant_id = @id
UNION ALL SELECT u.storage_key FROM drive_upload_parts u WHERE u.tenant_id = @id
UNION ALL SELECT m.storage_key FROM mail_import_parts m WHERE m.tenant_id = @id
UNION ALL SELECT x.storage_key::text FROM exports x WHERE x.tenant_id = @id AND x.storage_key IS NOT NULL;
