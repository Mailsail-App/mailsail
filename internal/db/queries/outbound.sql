-- name: CreateOutboundJob :one
INSERT INTO outbound_jobs (id, tenant_id, mailbox_id, message_id, provider_id, user_id, mail_from, recipients, raw_blob_id, message_id_hdr, trace_id, identity_id, send_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, sqlc.narg(identity_id), sqlc.narg(send_at))
RETURNING *;

-- name: CancelOutboundJob :one
-- Undo send: a job whose send time has not come yet is cancelled.
UPDATE outbound_jobs SET status = 'cancelled', finished_at = now(), next_attempt_at = NULL
WHERE id = $1 AND status = 'queued' AND send_at > now()
RETURNING *;

-- name: GetOutboundJob :one
SELECT * FROM outbound_jobs WHERE id = $1;

-- name: ClaimOutboundJob :one
-- Takes the job for one send attempt. Returns no row if it was already
-- sent, failed or cancelled, or if another worker holds a live lease.
UPDATE outbound_jobs
SET status = 'sending', attempts = attempts + 1, lease_until = @lease_until
WHERE id = @id
  AND (status = 'queued' OR (status = 'sending' AND lease_until < now()))
  AND (send_at IS NULL OR send_at <= now())
RETURNING *;

-- name: MarkOutboundSent :exec
UPDATE outbound_jobs
SET status = 'sent', provider_msg_id = @provider_msg_id, sent_at = now(), finished_at = now(),
    lease_until = NULL, last_error = '', next_attempt_at = NULL
WHERE id = @id;

-- name: MarkOutboundRetry :exec
UPDATE outbound_jobs
SET status = 'queued', lease_until = NULL, last_error = @last_error, next_attempt_at = @next_attempt_at
WHERE id = @id;

-- name: MarkOutboundFailed :exec
UPDATE outbound_jobs
SET status = 'failed', lease_until = NULL, last_error = @last_error, next_attempt_at = NULL, finished_at = now()
WHERE id = @id;

-- name: OutboundJobsForMessage :many
SELECT * FROM outbound_jobs WHERE message_id = $1 ORDER BY created_at;

-- name: RecipientsSentToday :one
-- Recipients this tenant submitted since the start of the UTC day.
SELECT COALESCE(sum(cardinality(recipients)), 0)::bigint FROM outbound_jobs
WHERE created_at >= date_trunc('day', now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'
  AND status <> 'cancelled';

-- name: LockTenantSending :exec
-- Serialises quota checks within one tenant for the transaction.
SELECT pg_advisory_xact_lock(hashtextextended('send:' || @tenant_id::text, 0));

-- name: FindOutboundByProviderMsg :one
-- System scope: relay webhooks name the message by the relay's id.
SELECT * FROM outbound_jobs WHERE provider_id = $1 AND provider_msg_id = $2;

-- name: InsertDeliveryEvent :execrows
INSERT INTO delivery_events (id, tenant_id, outbound_job_id, recipient, type, detail, external_id, occurred_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (outbound_job_id, external_id) WHERE external_id IS NOT NULL DO NOTHING;

-- name: DeliveryEventsForJob :many
SELECT * FROM delivery_events WHERE outbound_job_id = $1 ORDER BY occurred_at, created_at;

-- name: ListSuppressions :many
SELECT * FROM suppressions
WHERE (sqlc.narg(query)::text IS NULL OR address LIKE '%' || sqlc.narg(query)::text || '%')
ORDER BY created_at DESC, address
LIMIT $1;

-- name: SuppressedAmong :many
SELECT * FROM suppressions WHERE address = ANY(@addresses::text[]);

-- name: AddSuppression :execrows
-- A complaint or bounce does not overwrite an earlier reason.
INSERT INTO suppressions (tenant_id, address, reason, source, detail)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (tenant_id, address) DO NOTHING;

-- name: DeleteSuppression :execrows
DELETE FROM suppressions WHERE address = $1;

-- name: SetDailySendLimit :exec
-- System scope (tenants has no row-level access for the app role).
UPDATE tenants SET daily_send_limit = $2 WHERE id = $1;

-- name: DomainByName :one
SELECT * FROM domains WHERE name = $1;

-- name: SetOutboundProvider :exec
UPDATE outbound_jobs SET provider_id = $2 WHERE id = $1;
