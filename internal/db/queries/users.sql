-- name: CreateUser :one
INSERT INTO users (id, tenant_id, email, display_name, role, password_hash)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetUser :one
SELECT * FROM users WHERE id = $1;

-- name: GetUserForUpdate :one
SELECT * FROM users WHERE id = $1 FOR UPDATE;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = $1;

-- name: ListUsers :many
SELECT * FROM users ORDER BY created_at, id;

-- name: CountOwners :one
SELECT count(*) FROM users WHERE role = 'owner' AND status = 'active';

-- name: UpdateUserProfile :one
UPDATE users SET display_name = $2, role = $3, status = $4, updated_at = now()
WHERE id = $1
RETURNING *;

-- name: UpdateUserPassword :exec
UPDATE users SET password_hash = $2, updated_at = now() WHERE id = $1;

-- name: SetUserTOTPSecret :exec
UPDATE users SET totp_secret_enc = $2, totp_enabled_at = NULL, totp_last_counter = 0, updated_at = now()
WHERE id = $1;

-- name: EnableUserTOTP :exec
UPDATE users SET totp_enabled_at = now(), totp_last_counter = $2, updated_at = now() WHERE id = $1;

-- name: DisableUserTOTP :exec
UPDATE users SET totp_secret_enc = NULL, totp_enabled_at = NULL, totp_last_counter = 0, updated_at = now()
WHERE id = $1;

-- name: AdvanceUserTOTPCounter :execrows
-- Rejects a replayed code: the counter only ever moves forward.
UPDATE users SET totp_last_counter = $2 WHERE id = $1 AND totp_last_counter < $2;

-- name: DeleteUser :execrows
DELETE FROM users WHERE id = $1;
