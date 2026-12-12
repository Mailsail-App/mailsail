package auth

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// SignInLinkTTL is how long a sign-in link from sign-up works.
const SignInLinkTTL = time.Hour

// ErrInvalidSignInLink is returned for unknown, used and expired links alike.
var ErrInvalidSignInLink = apperr.New(http.StatusUnauthorized, "invalid_sign_in_link", "This sign-in link has expired or was already used. Sign in with your password.")

// CreateSignInLink makes a one-time token that signs the user in without a
// password, for the hosted sign-up to hand a new owner straight to their
// workspace.
func (s *Service) CreateSignInLink(ctx context.Context, tenantID, userID uuid.UUID) (string, error) {
	token, err := newSessionToken()
	if err != nil {
		return "", err
	}
	err = s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO sign_in_links (id, tenant_id, user_id, token_hash, expires_at) VALUES ($1, $2, $3, $4, $5)`,
			uuid.Must(uuid.NewV7()), tenantID, userID, hashToken(token), s.now().Add(SignInLinkTTL))
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// RedeemSignInLink signs in with a token from CreateSignInLink and returns
// the new session's token. Each link works once.
func (s *Service) RedeemSignInLink(ctx context.Context, token string, m Meta) (string, error) {
	if s.failures.Exceeded(m.IP) {
		return "", ErrRateLimited
	}
	if token == "" || len(token) > 200 {
		return "", ErrInvalidSignInLink
	}
	var tenantID, userID uuid.UUID
	var expires time.Time
	// Looked up across tenants: the token is all the caller has.
	err := s.store.Pool().QueryRow(ctx, `DELETE FROM sign_in_links WHERE token_hash = $1 RETURNING tenant_id, user_id, expires_at`,
		hashToken(token)).Scan(&tenantID, &userID, &expires)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !s.now().Before(expires)) {
		s.failures.Add(m.IP)
		return "", ErrInvalidSignInLink
	}
	if err != nil {
		return "", err
	}
	err = s.store.System(ctx, func(q *dbgen.Queries) error {
		user, err := q.GetUser(ctx, userID)
		if err != nil {
			return err
		}
		tenant, err := q.GetTenant(ctx, tenantID)
		if err != nil {
			return err
		}
		if user.Status != "active" || !TenantOpen(tenant.Status) {
			return ErrSuspended
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	var session string
	err = s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) error {
		var err error
		session, err = s.createSession(ctx, q, tenantID, userID, m, "sign_in_link")
		return err
	})
	return session, err
}
