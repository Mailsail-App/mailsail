-- name: CreateExport :one
INSERT INTO exports (id, tenant_id, requested_by) VALUES (@id, @tenant_id, @requested_by) RETURNING *;

-- name: GetExport :one
SELECT * FROM exports WHERE id = @id;

-- name: ListExports :many
SELECT * FROM exports ORDER BY created_at DESC LIMIT 20;

-- name: StartExport :execrows
UPDATE exports SET status = 'running' WHERE id = @id AND status = 'queued';

-- name: FinishExport :exec
UPDATE exports SET status = 'done', storage_key = @storage_key, size = @size, finished_at = now(), expires_at = @expires_at
WHERE id = @id;

-- name: FailExport :exec
UPDATE exports SET status = 'failed', error = @error, finished_at = now() WHERE id = @id;

-- name: ExpiredExports :many
-- System scope.
SELECT id, tenant_id, storage_key FROM exports
WHERE (status = 'done' AND expires_at < @now)
   OR (status IN ('queued', 'running') AND created_at < @stale);

-- name: DeleteExport :exec
-- System scope.
DELETE FROM exports WHERE id = @id;
