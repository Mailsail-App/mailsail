-- name: CreateOAuthClient :exec
INSERT INTO oauth_clients (id, name, redirect_uris, auth_method, secret_hash)
VALUES ($1, $2, $3, $4, $5);

-- name: GetOAuthClient :one
SELECT * FROM oauth_clients WHERE id = $1;

-- name: TouchOAuthClient :exec
UPDATE oauth_clients SET last_used_at = now() WHERE id = $1;

-- name: CreateOAuthCode :exec
INSERT INTO oauth_codes (id, tenant_id, user_id, client_id, code_hash, redirect_uri, code_challenge, scopes, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9);

-- name: GetOAuthCodeForUpdate :one
SELECT * FROM oauth_codes WHERE code_hash = $1 FOR UPDATE;

-- name: UseOAuthCode :exec
UPDATE oauth_codes SET used_at = @used_at, credential_id = @credential_id WHERE id = @id;

-- name: CreateOAuthGrant :exec
INSERT INTO credentials (id, tenant_id, user_id, kind, name, scopes, oauth_client_id)
VALUES ($1, $2, $3, 'oauth', $4, $5, $6);

-- An app that is approved again starts over: its earlier approval ends.
-- name: DeleteOtherOAuthGrants :exec
DELETE FROM credentials WHERE kind = 'oauth' AND user_id = $1 AND oauth_client_id = $2 AND id <> $3;

-- name: GetOAuthGrant :one
SELECT * FROM credentials WHERE id = $1 AND kind = 'oauth';

-- name: DeleteOAuthGrant :exec
DELETE FROM credentials WHERE id = $1 AND kind = 'oauth';

-- name: CreateOAuthToken :exec
INSERT INTO oauth_tokens (id, tenant_id, credential_id, kind, token_hash, expires_at)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: GetOAuthToken :one
SELECT * FROM oauth_tokens WHERE token_hash = $1;

-- name: GetOAuthTokenForUpdate :one
SELECT * FROM oauth_tokens WHERE token_hash = $1 FOR UPDATE;

-- name: UseOAuthToken :exec
UPDATE oauth_tokens SET used_at = $2 WHERE id = $1 AND used_at IS NULL;
