-- name: CreateDomain :one
INSERT INTO domains (id, tenant_id, name, dkim_selector, dkim_private_key_enc, dkim_public_key)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetDomain :one
SELECT * FROM domains WHERE id = $1;

-- name: GetDomainForUpdate :one
SELECT * FROM domains WHERE id = $1 FOR UPDATE;

-- name: ListDomains :many
SELECT * FROM domains ORDER BY name;

-- name: DeleteDomain :execrows
DELETE FROM domains WHERE id = $1;

-- name: CountDomainMailboxes :one
-- Mailboxes and groups with an address on the domain.
SELECT ((SELECT count(*) FROM mailboxes m WHERE m.domain_id = $1) + (SELECT count(*) FROM groups g WHERE g.domain_id = $1))::bigint AS n;

-- name: SetDomainStatus :exec
UPDATE domains
SET status = $2,
    verified_at = CASE WHEN sqlc.arg(verified)::boolean THEN COALESCE(verified_at, now()) ELSE verified_at END,
    last_checked_at = now()
WHERE id = $1;

-- name: IsDomainVerifiedElsewhere :one
SELECT EXISTS (SELECT 1 FROM domains WHERE name = $1 AND verified_at IS NOT NULL AND id <> $2);

-- name: ListDomainsDueForCheck :many
-- Every 5 minutes for the first 24 hours, hourly afterwards. While only the
-- relay's verification is missing, which takes it minutes: every minute (the
-- sweep's own pace) for the first 24 hours, every 5 minutes afterwards.
SELECT id, tenant_id FROM domains
WHERE last_checked_at IS NULL
   OR (created_at > now() - interval '24 hours' AND last_checked_at <= now() - interval '5 minutes')
   OR (status = 'pending' AND relay_status ->> 'kind' = 'ses' AND relay_status ->> 'verified' = 'false'
       AND last_checked_at <= now() - CASE WHEN created_at > now() - interval '24 hours'
                                           THEN interval '50 seconds' ELSE interval '5 minutes' END)
   OR last_checked_at <= now() - interval '1 hour'
ORDER BY last_checked_at NULLS FIRST
LIMIT $1;

-- name: UpsertDomainDNSCheck :exec
INSERT INTO domain_dns_checks (domain_id, tenant_id, record_type, host, expected, observed, ok, status, checked_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
ON CONFLICT (domain_id, record_type) DO UPDATE
SET host = EXCLUDED.host, expected = EXCLUDED.expected, observed = EXCLUDED.observed,
    ok = EXCLUDED.ok, status = EXCLUDED.status, checked_at = EXCLUDED.checked_at;

-- name: ListDomainDNSChecks :many
SELECT * FROM domain_dns_checks WHERE domain_id = $1;

-- name: SetDomainRelayStatus :exec
UPDATE domains SET relay_status = sqlc.narg(relay_status) WHERE id = $1;

-- name: SetDomainAliasOf :exec
UPDATE domains SET alias_of = $2 WHERE id = $1;

-- name: CountDomainAliasesOf :one
SELECT count(*) FROM domains WHERE alias_of = $1;
