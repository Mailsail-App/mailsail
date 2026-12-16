// Package recovery keeps each user's personal recovery address and lets a
// user who forgot their password set a new one through a link sent there.
package recovery

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
)

// Token kinds.
const (
	KindVerify = "verify"
	KindReset  = "reset"
)

// Lifetimes of the links, and how many of each a user gets per hour.
const (
	VerifyTTL     = 24 * time.Hour
	ResetTTL      = time.Hour
	PerHour       = 3
	keepUsedFor   = 7 * 24 * time.Hour
	tokenBytes    = 32
	maxAddressLen = 254
)

// Mailer sends system mail; outbound.Service does.
type Mailer interface {
	SendSystem(ctx context.Context, m outbound.SystemMail) error
}

// Service manages recovery addresses and password resets.
type Service struct {
	store     *db.Store
	mailer    Mailer
	publicURL string
	logger    *slog.Logger
	now       func() time.Time
}

// New creates the service. publicURL is the web app's address; links
// point at its /recovery/confirm and /reset pages.
func New(store *db.Store, mailer Mailer, publicURL string, logger *slog.Logger) *Service {
	return &Service{store: store, mailer: mailer, publicURL: strings.TrimRight(publicURL, "/"), logger: logger, now: time.Now}
}

// View is a user's recovery address.
type View struct {
	Email    string `json:"email"`
	Verified bool   `json:"verified"`
	// Sent is true when a confirmation link was just sent; false when it
	// could not be (no sending relay yet).
	Sent bool `json:"sent,omitempty"`
}

func viewOf(u dbgen.User) View {
	v := View{}
	if u.RecoveryEmail != nil {
		v.Email, v.Verified = *u.RecoveryEmail, u.RecoveryEmailVerifiedAt != nil
	}
	return v
}

// Get returns the caller's recovery address.
func (s *Service) Get(ctx context.Context, id *auth.Identity) (View, error) {
	var v View
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		u, err := q.GetUser(ctx, id.UserID)
		v = viewOf(u)
		return err
	})
	return v, err
}

// SetInput changes the recovery address; the password confirms it is the
// user. An empty Email removes it.
type SetInput struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

var errWorkspaceAddress = apperr.Invalid("recovery_in_workspace", "Use an address outside this workspace: one you can still read if you cannot sign in.")

func cleanAddress(email string) (string, error) {
	email = auth.NormalizeEmail(email)
	a, err := mail.ParseAddress(email)
	if err != nil || a.Address != email || len(email) > maxAddressLen || !strings.Contains(email[strings.LastIndex(email, "@")+1:], ".") {
		return "", apperr.Invalid("invalid_email", "Enter a valid email address.")
	}
	return email, nil
}

// Set stores a new recovery address and sends a confirmation link to it.
func (s *Service) Set(ctx context.Context, id *auth.Identity, in SetInput, m auth.Meta) (View, error) {
	var email string
	if strings.TrimSpace(in.Email) != "" {
		var err error
		if email, err = cleanAddress(in.Email); err != nil {
			return View{}, err
		}
	}
	var (
		v     View
		token string
	)
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		u, err := q.GetUserForUpdate(ctx, id.UserID)
		if err != nil {
			return apperr.From(err)
		}
		if ok, err := auth.VerifyPassword(u.PasswordHash, in.Password); err != nil {
			return err
		} else if !ok {
			return apperr.Invalid("wrong_password", "The password is not correct.")
		}
		if email != "" && email == u.Email {
			return errWorkspaceAddress
		}
		if email == "" {
			if err := q.SetRecoveryEmail(ctx, dbgen.SetRecoveryEmailParams{ID: u.ID}); err != nil {
				return err
			}
		} else if u.RecoveryEmail == nil || *u.RecoveryEmail != email || u.RecoveryEmailVerifiedAt == nil {
			if err := q.SetRecoveryEmail(ctx, dbgen.SetRecoveryEmailParams{ID: u.ID, RecoveryEmail: &email}); err != nil {
				return err
			}
			if token, err = s.newToken(ctx, q, u, KindVerify, email); err != nil {
				return err
			}
		}
		if u, err = q.GetUser(ctx, u.ID); err != nil {
			return err
		}
		v = viewOf(u)
		return audit.Record(ctx, q, audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.RecoverySet, Target: u.Email, IP: m.IP,
			Detail: map[string]any{"removed": email == ""}})
	})
	if err != nil || token == "" {
		return v, err
	}
	v.Sent = s.sendVerify(ctx, id.TenantID, id.UserID, email, token)
	return v, nil
}

// SetAtSignUp gives a new workspace's owner the recovery address they
// entered when signing up, and sends the confirmation link. sent is false
// when it could not go out, such as when the workspace has no relay yet.
func (s *Service) SetAtSignUp(ctx context.Context, tenantID, userID uuid.UUID, email string) (sent bool, err error) {
	email, err = cleanAddress(email)
	if err != nil {
		return false, err
	}
	var token string
	err = s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) error {
		u, err := q.GetUserForUpdate(ctx, userID)
		if err != nil {
			return err
		}
		if email == u.Email {
			return errWorkspaceAddress
		}
		if err := q.SetRecoveryEmail(ctx, dbgen.SetRecoveryEmailParams{ID: userID, RecoveryEmail: &email}); err != nil {
			return err
		}
		token, err = s.newToken(ctx, q, u, KindVerify, email)
		return err
	})
	if err != nil {
		return false, err
	}
	return s.sendVerify(ctx, tenantID, userID, email, token), nil
}

func (s *Service) sendVerify(ctx context.Context, tenantID, userID uuid.UUID, email, token string) bool {
	err := s.mailer.SendSystem(ctx, outbound.SystemMail{
		TenantID: tenantID, UserID: userID, To: email,
		Subject: "Confirm your recovery address",
		Text: "Confirm that this is your recovery address for Mailsail: open the link below within 24 hours.\n\n" +
			s.publicURL + "/recovery/confirm?" + url.Values{"token": {token}}.Encode() +
			"\n\nIf you did not ask for this, ignore this message.\n",
	})
	if err != nil {
		s.logger.WarnContext(ctx, "recovery: confirmation not sent", "tenant_id", tenantID, "error", err)
		return false
	}
	return true
}

// newToken records a one-time link and returns its token.
func (s *Service) newToken(ctx context.Context, q *dbgen.Queries, u dbgen.User, kind, email string) (string, error) {
	n, err := q.CountRecentRecoveryTokens(ctx, dbgen.CountRecentRecoveryTokensParams{UserID: u.ID, Kind: kind, Since: s.now().Add(-time.Hour)})
	if err != nil {
		return "", err
	}
	if n >= PerHour {
		return "", apperr.New(429, "too_many_links", "Too many links were sent in the last hour. Try again later.")
	}
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	ttl := VerifyTTL
	if kind == KindReset {
		ttl = ResetTTL
	}
	return token, q.CreateRecoveryToken(ctx, dbgen.CreateRecoveryTokenParams{
		ID: uuid.Must(uuid.NewV7()), TenantID: u.TenantID, UserID: u.ID, Kind: kind,
		TokenHash: hash(token), Email: email, ExpiresAt: s.now().Add(ttl),
	})
}

func hash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

var errBadLink = apperr.Invalid("invalid_link", "This link is not valid any more. Ask for a new one.")

// token finds an unused, unexpired token of the kind, locked for update.
func (s *Service) token(ctx context.Context, q *dbgen.Queries, token, kind string) (dbgen.RecoveryToken, error) {
	if len(token) < 20 || len(token) > 100 {
		return dbgen.RecoveryToken{}, errBadLink
	}
	t, err := q.GetRecoveryTokenForUpdate(ctx, hash(token))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (t.Kind != kind || t.UsedAt != nil || !s.now().Before(t.ExpiresAt))) {
		return t, errBadLink
	}
	return t, err
}

// Confirm marks the recovery address in a confirmation link as confirmed.
func (s *Service) Confirm(ctx context.Context, token string) (View, error) {
	var v View
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		t, err := s.token(ctx, q, token, KindVerify)
		if err != nil {
			return err
		}
		n, err := q.VerifyRecoveryEmail(ctx, dbgen.VerifyRecoveryEmailParams{ID: t.UserID, RecoveryEmail: &t.Email})
		if err != nil {
			return err
		}
		if n == 0 { // the address was changed since
			return errBadLink
		}
		if err := q.UseRecoveryToken(ctx, t.ID); err != nil {
			return err
		}
		u, err := q.GetUser(ctx, t.UserID)
		if err != nil {
			return err
		}
		v = viewOf(u)
		return audit.Record(ctx, q, audit.Entry{TenantID: t.TenantID, ActorID: &t.UserID, Action: audit.RecoveryVerified, Target: u.Email})
	})
	return v, err
}

// Forgot sends a password reset link to the recovery address of the user
// with this workspace address, if they have a confirmed one. It answers the
// same either way, so it does not tell who has an account.
func (s *Service) Forgot(ctx context.Context, email string, m auth.Meta) error {
	email = auth.NormalizeEmail(email)
	var (
		u     dbgen.User
		token string
	)
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		var err error
		if u, err = q.GetUserByEmail(ctx, email); err != nil {
			return err
		}
		if u.Status != "active" || u.RecoveryEmail == nil || u.RecoveryEmailVerifiedAt == nil {
			return pgx.ErrNoRows
		}
		t, err := q.GetTenant(ctx, u.TenantID)
		if err != nil || t.Status == auth.TenantSuspended || t.DeletedAt != nil {
			return pgx.ErrNoRows
		}
		token, err = s.newToken(ctx, q, u, KindReset, *u.RecoveryEmail)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) || apperr.CodeOf(err) == "too_many_links" {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.mailer.SendSystem(ctx, outbound.SystemMail{
		TenantID: u.TenantID, UserID: u.ID, To: *u.RecoveryEmail,
		Subject: "Reset your Mailsail password",
		Text: "Someone asked to reset the password of " + u.Email + ". To choose a new one, open this link within an hour:\n\n" +
			s.publicURL + "/reset?" + url.Values{"token": {token}}.Encode() +
			"\n\nIf it was not you, ignore this message: your password stays as it is.\n",
	}); err != nil {
		s.logger.WarnContext(ctx, "recovery: reset link not sent", "tenant_id", u.TenantID, "error", err)
	}
	return nil
}

// ResetInput sets a new password from a reset link.
type ResetInput struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

// Reset sets a new password. Every session, app password and device key of
// the user stops working, and other reset links with them.
func (s *Service) Reset(ctx context.Context, in ResetInput, m auth.Meta) error {
	if err := auth.CheckPasswordPolicy(in.Password); err != nil {
		return err
	}
	pw, err := auth.HashPassword(in.Password)
	if err != nil {
		return err
	}
	return s.store.System(ctx, func(q *dbgen.Queries) error {
		t, err := s.token(ctx, q, in.Token, KindReset)
		if err != nil {
			return err
		}
		u, err := q.GetUserForUpdate(ctx, t.UserID)
		if err != nil {
			return err
		}
		if u.RecoveryEmail == nil || *u.RecoveryEmail != t.Email || u.Status != "active" {
			return errBadLink
		}
		if err := q.UpdateUserPassword(ctx, dbgen.UpdateUserPasswordParams{ID: u.ID, PasswordHash: pw}); err != nil {
			return err
		}
		if _, err := q.DeleteUserCredentialsOfKinds(ctx, dbgen.DeleteUserCredentialsOfKindsParams{
			UserID: u.ID, Kinds: []string{auth.KindAppPassword, auth.KindDeviceKey, auth.KindOAuth},
		}); err != nil {
			return err
		}
		if err := q.DeleteUserSessions(ctx, u.ID); err != nil {
			return err
		}
		if err := q.UseUserRecoveryTokens(ctx, dbgen.UseUserRecoveryTokensParams{UserID: u.ID, Kind: KindReset}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{TenantID: u.TenantID, ActorID: &u.ID, Action: audit.PasswordReset, Target: u.Email, IP: m.IP})
	})
}

// Cleanup deletes links that expired a week ago or more.
func (s *Service) Cleanup(ctx context.Context) (int64, error) {
	var n int64
	err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		n, err = q.DeleteOldRecoveryTokens(ctx, s.now().Add(-keepUsedFor))
		return err
	})
	return n, err
}
