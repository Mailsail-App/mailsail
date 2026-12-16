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
UPDATE users SET display_name = $2, role = $3, status = $4, email = $5, updated_at = now()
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

-- name: SetRecoveryEmail :exec
UPDATE users SET recovery_email = sqlc.narg(recovery_email), recovery_email_verified_at = NULL, updated_at = now()
WHERE id = @id;

-- name: VerifyRecoveryEmail :execrows
UPDATE users SET recovery_email_verified_at = now(), updated_at = now()
WHERE id = @id AND recovery_email = @recovery_email;

-- name: CreateRecoveryToken :exec
INSERT INTO recovery_tokens (id, tenant_id, user_id, kind, token_hash, email, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: CountRecentRecoveryTokens :one
SELECT count(*) FROM recovery_tokens WHERE user_id = @user_id AND kind = @kind AND created_at > @since;

-- name: GetRecoveryTokenForUpdate :one
SELECT * FROM recovery_tokens WHERE token_hash = $1 FOR UPDATE;

-- name: UseRecoveryToken :exec
UPDATE recovery_tokens SET used_at = now() WHERE id = $1;

-- A new password makes every other outstanding reset link useless.
-- name: UseUserRecoveryTokens :exec
UPDATE recovery_tokens SET used_at = now() WHERE user_id = @user_id AND kind = @kind AND used_at IS NULL;

-- name: DeleteOldRecoveryTokens :execrows
DELETE FROM recovery_tokens WHERE expires_at < @before;

-- The mailbox system mail to a user is recorded under: the user's own if
-- there is one, else the workspace's oldest.
-- name: SystemMailbox :one
SELECT m.* FROM mailboxes m
LEFT JOIN mailbox_members mm ON mm.mailbox_id = m.id AND mm.user_id = @user_id
ORDER BY (mm.user_id IS NOT NULL) DESC, m.created_at, m.id
LIMIT 1;

-- SystemDomain is the domain the workspace's system mail comes from: an
-- active, verified one, the oldest first.
-- name: SystemDomain :one
SELECT * FROM domains
WHERE status = 'active' AND verified_at IS NOT NULL
ORDER BY created_at, id
LIMIT 1;
