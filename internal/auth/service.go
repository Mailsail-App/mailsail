package auth

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/secretbox"
)

// Roles.
const (
	RoleOwner  = "owner"
	RoleAdmin  = "admin"
	RoleMember = "member"
)

// Credential kinds.
const (
	KindPasskey     = "passkey"
	KindAppPassword = "app_password"
	KindAPIKey      = "api_key"
	KindDeviceKey   = "device_key"
)

// Sign-in limits and lifetimes.
const (
	// MaxLoginFailures failed attempts per IP per minute are answered
	// normally; further attempts get 429 until the window passes.
	MaxLoginFailures = 10
	SessionTTL       = 30 * 24 * time.Hour
	sessionRefresh   = time.Hour
)

// Errors specific to sign-in.
var (
	ErrInvalidCredentials = apperr.New(http.StatusUnauthorized, "invalid_credentials", "Wrong email, password or code.")
	ErrTOTPRequired       = apperr.New(http.StatusUnauthorized, "totp_required", "Enter the code from your authenticator app.")
	ErrRateLimited        = apperr.New(http.StatusTooManyRequests, "rate_limited", "Too many failed attempts. Try again in a minute.")
	ErrSuspended          = apperr.New(http.StatusForbidden, "account_suspended", "This account is suspended.")
	// ErrSecondFactor is returned while someone must set up two-step
	// sign-in before doing anything else (see SetSecondFactorPolicy).
	ErrSecondFactor = apperr.New(http.StatusForbidden, "two_factor_required",
		"Your workspace requires two-step sign-in. Turn it on, or add a passkey, under Settings → Password & 2FA.")
)

// Identity is the authenticated caller of a request.
type Identity struct {
	SessionID   uuid.UUID
	UserID      uuid.UUID
	TenantID    uuid.UUID
	Email       string
	DisplayName string
	Role        string
	TOTPEnabled bool
	TenantName  string
	// Scopes is set when the caller authenticated with an API key: what
	// the key may do (ScopeMail or ScopeMailRead). Empty for sessions and
	// app passwords, which may do everything the user can.
	Scopes []string
	// WorkspaceReadOnly is set while the workspace is read-only (for
	// example, unpaid for too long): its users can read and export, and
	// change nothing.
	WorkspaceReadOnly bool
	// DeviceID is the device key the caller signed in with (a phone or
	// desktop app); zero for sessions, app passwords and API keys.
	DeviceID uuid.UUID
}

// API key scopes. A key has at most one mail scope and at most one
// calendar scope, and at least one of the two. Keys with a mail scope may
// also be limited to some mailboxes with "mailbox:<id>" entries.
const (
	// ScopeMail reads, drafts and sends mail.
	ScopeMail = "mail"
	// ScopeMailRead only reads mail.
	ScopeMailRead = "mail:read"
	// ScopeMailDraft reads mail and saves drafts, but does not send. Over
	// JMAP such a key is read-only; drafts are saved through the MCP
	// endpoint.
	ScopeMailDraft = "mail:draft"
	// ScopeCalendar reads calendars and adds events; ScopeCalendarRead
	// only reads them. Calendar scopes are for the MCP endpoint: CalDAV
	// does not take API keys.
	ScopeCalendar     = "calendar"
	ScopeCalendarRead = "calendar:read"
	// MailboxScopePrefix limits a key to one mailbox: "mailbox:<id>".
	MailboxScopePrefix = "mailbox:"
)

// ReadOnly is true for API keys that may only read.
func (i *Identity) ReadOnly() bool {
	return i.WorkspaceReadOnly || (len(i.Scopes) > 0 && !slices.Contains(i.Scopes, ScopeMail))
}

// ViaKey is true when the caller used an API key, not a session.
func (i *Identity) ViaKey() bool { return len(i.Scopes) > 0 }

// hasAny reports whether the caller holds one of the scopes; sessions,
// app passwords and device keys hold them all.
func (i *Identity) hasAny(scopes ...string) bool {
	if !i.ViaKey() {
		return true
	}
	for _, s := range scopes {
		if slices.Contains(i.Scopes, s) {
			return true
		}
	}
	return false
}

// MayReadMail reports whether the caller may read mail at all.
func (i *Identity) MayReadMail() bool { return i.hasAny(ScopeMail, ScopeMailRead, ScopeMailDraft) }

// MayDraft reports whether the caller may save drafts.
func (i *Identity) MayDraft() bool {
	return !i.WorkspaceReadOnly && i.hasAny(ScopeMail, ScopeMailDraft)
}

// MaySend reports whether the caller may send mail.
func (i *Identity) MaySend() bool { return !i.WorkspaceReadOnly && i.hasAny(ScopeMail) }

// MayReadCalendar reports whether the caller may read calendars.
func (i *Identity) MayReadCalendar() bool { return i.hasAny(ScopeCalendar, ScopeCalendarRead) }

// MayWriteCalendar reports whether the caller may add events.
func (i *Identity) MayWriteCalendar() bool { return !i.WorkspaceReadOnly && i.hasAny(ScopeCalendar) }

// MailboxLimit lists the mailboxes an API key is limited to; empty when
// it is not limited.
func (i *Identity) MailboxLimit() []uuid.UUID {
	var out []uuid.UUID
	for _, s := range i.Scopes {
		if rest, ok := strings.CutPrefix(s, MailboxScopePrefix); ok {
			if id, err := uuid.Parse(rest); err == nil {
				out = append(out, id)
			}
		}
	}
	return out
}

// MayUseMailbox reports whether the caller's key reaches the mailbox. It
// does not check membership: the caller's own permissions still apply.
func (i *Identity) MayUseMailbox(mailboxID uuid.UUID) bool {
	if !i.MayReadMail() {
		return false
	}
	limit := i.MailboxLimit()
	return len(limit) == 0 || slices.Contains(limit, mailboxID)
}

// IsAdmin reports whether the caller may use the admin API.
func (i *Identity) IsAdmin() bool { return i.Role == RoleOwner || i.Role == RoleAdmin }

// Meta describes the client of a request, for sessions and the audit log.
type Meta struct {
	IP        string
	UserAgent string
}

// Service implements sign-in and credential management.
type Service struct {
	store    *db.Store
	box      *secretbox.Box
	wa       *webauthn.WebAuthn
	failures *Limiter
	// registrations counts OAuth apps registered per address.
	registrations *Limiter
	now           func() time.Time
	// dummyHash is verified when the email is unknown, so that response
	// time does not reveal whether an account exists.
	dummyHash string
	// ssoRequired tells whether a workspace signs its people in only
	// through its identity provider; nil means never.
	ssoRequired func(ctx context.Context, tenantID uuid.UUID) (bool, error)
	// secondFactor refuses someone their workspace requires to set up
	// two-step sign-in first; nil means nobody is refused.
	secondFactor func(ctx context.Context, id *Identity) error
}

// ErrSSORequired refuses a password or passkey where the workspace signs
// people in through its identity provider.
var ErrSSORequired = apperr.New(http.StatusForbidden, "sso_required", "Your workspace signs you in through its identity provider. Use single sign-on.")

// SetSSOPolicy makes password and passkey sign-in refuse everyone but
// owners in workspaces that require single sign-on.
func (s *Service) SetSSOPolicy(f func(ctx context.Context, tenantID uuid.UUID) (bool, error)) {
	s.ssoRequired = f
}

// SetSecondFactorPolicy makes every sign-in that does not go through the
// web app's own route check (app passwords for mail, calendar and contacts
// apps, API keys, approved apps and phone or desktop apps) refuse people
// who must still set up two-step sign-in. f returns the error to answer
// with, or nil.
func (s *Service) SetSecondFactorPolicy(f func(ctx context.Context, id *Identity) error) {
	s.secondFactor = f
}

// CheckSecondFactor returns the workspace policy's refusal for id, or nil.
// Callers that accept a web session outside the web app's routes (JMAP)
// use it; app passwords and keys are checked where they are verified.
func (s *Service) CheckSecondFactor(ctx context.Context, id *Identity) error {
	if s.secondFactor == nil || id == nil {
		return nil
	}
	return s.secondFactor(ctx, id)
}

// mustUseSSO reports ErrSSORequired for a user whose workspace requires
// single sign-on. Owners keep their password, so a broken identity
// provider cannot lock a workspace out.
func (s *Service) mustUseSSO(ctx context.Context, user dbgen.User) error {
	if s.ssoRequired == nil || user.Role == RoleOwner {
		return nil
	}
	required, err := s.ssoRequired(ctx, user.TenantID)
	if err != nil {
		return err
	}
	if required {
		return ErrSSORequired
	}
	return nil
}

// SignInSSO starts a session for a user their workspace's identity
// provider vouched for.
func (s *Service) SignInSSO(ctx context.Context, tenantID, userID uuid.UUID, m Meta) (string, error) {
	var token string
	err := s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) error {
		u, err := q.GetUser(ctx, userID)
		if err != nil {
			return err
		}
		if u.Status != "active" {
			return ErrSuspended
		}
		token, err = s.createSession(ctx, q, tenantID, userID, m, "sso")
		return err
	})
	return token, err
}

// New creates the service. publicURL is the address users open in their
// browser; passkeys are bound to its host.
func New(store *db.Store, box *secretbox.Box, publicURL *url.URL) (*Service, error) {
	wa, err := webauthn.New(&webauthn.Config{
		RPID:          publicURL.Hostname(),
		RPDisplayName: "Mailsail",
		RPOrigins:     []string{publicURL.Scheme + "://" + publicURL.Host},
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementRequired,
			UserVerification: protocol.VerificationRequired,
		},
	})
	if err != nil {
		return nil, err
	}
	dummy, err := HashPassword("mailsail-dummy-password")
	if err != nil {
		return nil, err
	}
	return &Service{
		store:         store,
		box:           box,
		wa:            wa,
		failures:      NewLimiter(MaxLoginFailures, time.Minute),
		registrations: NewLimiter(maxRegistrations, time.Minute),
		now:           time.Now,
		dummyHash:     dummy,
	}, nil
}

// NormalizeEmail lower-cases and trims an address.
func NormalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

// Login checks a password (and TOTP code, when the account uses one) and
// returns a new session token.
func (s *Service) Login(ctx context.Context, email, password, code string, m Meta) (string, error) {
	user, counter, err := s.checkLogin(ctx, email, password, code, m)
	if err != nil {
		return "", err
	}
	var token string
	err = s.store.Tenant(ctx, user.TenantID, func(q *dbgen.Queries) error {
		if err := advanceTOTP(ctx, q, user.ID, counter); err != nil {
			return err
		}
		var err error
		token, err = s.createSession(ctx, q, user.TenantID, user.ID, m, "password")
		return err
	})
	if errors.Is(err, errTOTPReplay) {
		return "", s.loginFailed(ctx, user, m, "totp_replay")
	}
	return token, err
}

// checkLogin verifies an email, password and (when the account uses one)
// TOTP code. counter is the TOTP step used, 0 without TOTP; the caller
// must advance it with advanceTOTP in the transaction that signs in.
func (s *Service) checkLogin(ctx context.Context, email, password, code string, m Meta) (dbgen.User, int64, error) {
	if s.failures.Exceeded(m.IP) {
		return dbgen.User{}, 0, ErrRateLimited
	}
	var user dbgen.User
	err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		user, err = q.GetUserByEmail(ctx, NormalizeEmail(email))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		_, _ = VerifyPassword(s.dummyHash, password)
		s.failures.Add(m.IP)
		return dbgen.User{}, 0, ErrInvalidCredentials
	}
	if err != nil {
		return dbgen.User{}, 0, err
	}

	if err := s.mustUseSSO(ctx, user); err != nil {
		return dbgen.User{}, 0, err
	}
	ok, err := VerifyPassword(user.PasswordHash, password)
	if err != nil {
		return dbgen.User{}, 0, err
	}
	if !ok {
		return dbgen.User{}, 0, s.loginFailed(ctx, user, m, "wrong_password")
	}
	if user.Status != "active" {
		return dbgen.User{}, 0, ErrSuspended
	}

	var counter int64
	if user.TotpEnabledAt != nil {
		if strings.TrimSpace(code) == "" {
			// Not a failure: the client now asks for the code.
			return dbgen.User{}, 0, ErrTOTPRequired
		}
		secret, err := s.box.Open(user.TotpSecretEnc, totpPurpose(user.ID))
		if err != nil {
			return dbgen.User{}, 0, err
		}
		c, ok := VerifyTOTP(string(secret), code, s.now())
		if !ok {
			return dbgen.User{}, 0, s.loginFailed(ctx, user, m, "wrong_totp")
		}
		counter = c
	}
	return user, counter, nil
}

// advanceTOTP records the TOTP step a sign-in used, so the same code cannot
// sign in twice.
func advanceTOTP(ctx context.Context, q *dbgen.Queries, userID uuid.UUID, counter int64) error {
	if counter == 0 {
		return nil
	}
	n, err := q.AdvanceUserTOTPCounter(ctx, dbgen.AdvanceUserTOTPCounterParams{ID: userID, TotpLastCounter: counter})
	if err != nil {
		return err
	}
	if n == 0 {
		return errTOTPReplay
	}
	return nil
}

var errTOTPReplay = errors.New("auth: TOTP code already used")

func totpPurpose(userID uuid.UUID) string { return "totp:" + userID.String() }

func (s *Service) loginFailed(ctx context.Context, user dbgen.User, m Meta, reason string) error {
	s.failures.Add(m.IP)
	// Best effort: a failure to write the audit record must not turn a
	// rejected login into a 500.
	_ = s.store.Tenant(ctx, user.TenantID, func(q *dbgen.Queries) error {
		return audit.Record(ctx, q, audit.Entry{
			TenantID: user.TenantID, ActorID: &user.ID, Action: audit.LoginFailure,
			Target: user.Email, Detail: map[string]any{"reason": reason}, IP: m.IP,
		})
	})
	return ErrInvalidCredentials
}

// createSession stores a new session and returns its token. Only the hash
// of the token is kept.
func (s *Service) createSession(ctx context.Context, q *dbgen.Queries, tenantID, userID uuid.UUID, m Meta, method string) (string, error) {
	token, err := newSessionToken()
	if err != nil {
		return "", err
	}
	ua := m.UserAgent
	if len(ua) > 512 {
		ua = ua[:512]
	}
	if err := q.CreateSession(ctx, dbgen.CreateSessionParams{
		ID:        uuid.Must(uuid.NewV7()),
		TenantID:  tenantID,
		UserID:    userID,
		TokenHash: hashToken(token),
		ExpiresAt: s.now().Add(SessionTTL),
		Ip:        m.IP,
		UserAgent: ua,
		Method:    method,
	}); err != nil {
		return "", err
	}
	if err := audit.Record(ctx, q, audit.Entry{
		TenantID: tenantID, ActorID: &userID, Action: audit.LoginSuccess,
		Detail: map[string]any{"method": method}, IP: m.IP,
	}); err != nil {
		return "", err
	}
	return token, nil
}

// Authenticate resolves a session token to the caller's identity.
func (s *Service) Authenticate(ctx context.Context, token string) (*Identity, error) {
	if token == "" {
		return nil, apperr.ErrUnauthorized
	}
	var row dbgen.GetSessionIdentityRow
	err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		row, err = q.GetSessionIdentity(ctx, hashToken(token))
		if err != nil {
			return err
		}
		// Sliding expiry, written at most once an hour.
		if fresh := s.now().Add(SessionTTL); fresh.Sub(row.ExpiresAt) > sessionRefresh {
			return q.TouchSession(ctx, dbgen.TouchSessionParams{ID: row.SessionID, ExpiresAt: fresh})
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	if row.Status != "active" || !TenantOpen(row.TenantStatus) {
		return nil, apperr.ErrUnauthorized
	}
	return &Identity{
		SessionID: row.SessionID, UserID: row.UserID, TenantID: row.TenantID,
		Email: row.Email, DisplayName: row.DisplayName, Role: row.Role,
		TOTPEnabled: row.TotpEnabled, TenantName: row.TenantName, WorkspaceReadOnly: row.TenantStatus == TenantReadOnly,
	}, nil
}

// Logout ends the caller's session.
func (s *Service) Logout(ctx context.Context, id *Identity) error {
	return s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		return q.DeleteSession(ctx, id.SessionID)
	})
}

// ChangePassword replaces the caller's password. Every app password, device
// key and approved app stops working and every other session is signed out.
func (s *Service) ChangePassword(ctx context.Context, id *Identity, current, next string, m Meta) error {
	if err := CheckPasswordPolicy(next); err != nil {
		return err
	}
	hash, err := HashPassword(next)
	if err != nil {
		return err
	}
	return s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		user, err := q.GetUserForUpdate(ctx, id.UserID)
		if err != nil {
			return apperr.From(err)
		}
		if ok, err := VerifyPassword(user.PasswordHash, current); err != nil {
			return err
		} else if !ok {
			return apperr.Invalid("wrong_password", "The current password is wrong.")
		}
		if err := q.UpdateUserPassword(ctx, dbgen.UpdateUserPasswordParams{ID: user.ID, PasswordHash: hash}); err != nil {
			return err
		}
		revoked, err := q.DeleteUserCredentialsOfKinds(ctx, dbgen.DeleteUserCredentialsOfKindsParams{
			UserID: user.ID, Kinds: []string{KindAppPassword, KindDeviceKey, KindOAuth},
		})
		if err != nil {
			return err
		}
		if err := q.DeleteUserSessionsExcept(ctx, dbgen.DeleteUserSessionsExceptParams{UserID: user.ID, ID: id.SessionID}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.PasswordChange,
			Target: user.Email, Detail: map[string]any{"credentials_revoked": revoked}, IP: m.IP,
		})
	})
}

// BeginTOTP generates a new TOTP secret for the caller and returns it with
// the otpauth:// URL. Two-step sign-in turns on only after ConfirmTOTP.
func (s *Service) BeginTOTP(ctx context.Context, id *Identity) (secret, otpauthURL string, err error) {
	secret, err = NewTOTPSecret()
	if err != nil {
		return "", "", err
	}
	sealed, err := s.box.Seal([]byte(secret), totpPurpose(id.UserID))
	if err != nil {
		return "", "", err
	}
	err = s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		user, err := q.GetUserForUpdate(ctx, id.UserID)
		if err != nil {
			return apperr.From(err)
		}
		if user.TotpEnabledAt != nil {
			return apperr.Conflict("totp_already_enabled", "Two-step sign-in is already on. Turn it off first to set it up again.")
		}
		return q.SetUserTOTPSecret(ctx, dbgen.SetUserTOTPSecretParams{ID: id.UserID, TotpSecretEnc: sealed})
	})
	if err != nil {
		return "", "", err
	}
	return secret, TOTPURL("Mailsail", id.Email, secret), nil
}

// ConfirmTOTP turns two-step sign-in on once the caller proves their
// authenticator app produces valid codes.
func (s *Service) ConfirmTOTP(ctx context.Context, id *Identity, code string, m Meta) error {
	return s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		user, err := q.GetUserForUpdate(ctx, id.UserID)
		if err != nil {
			return apperr.From(err)
		}
		if user.TotpEnabledAt != nil {
			return apperr.Conflict("totp_already_enabled", "Two-step sign-in is already on.")
		}
		if user.TotpSecretEnc == nil {
			return apperr.Invalid("totp_not_started", "Start two-step setup first.")
		}
		secret, err := s.box.Open(user.TotpSecretEnc, totpPurpose(user.ID))
		if err != nil {
			return err
		}
		counter, ok := VerifyTOTP(string(secret), code, s.now())
		if !ok {
			return apperr.Invalid("wrong_totp", "That code is not right. Check the time on your phone and try again.")
		}
		if err := q.EnableUserTOTP(ctx, dbgen.EnableUserTOTPParams{ID: user.ID, TotpLastCounter: counter}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.TOTPEnable, Target: user.Email, IP: m.IP,
		})
	})
}

// DisableTOTP turns two-step sign-in off after re-checking the password.
func (s *Service) DisableTOTP(ctx context.Context, id *Identity, password string, m Meta) error {
	return s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		user, err := q.GetUserForUpdate(ctx, id.UserID)
		if err != nil {
			return apperr.From(err)
		}
		if ok, err := VerifyPassword(user.PasswordHash, password); err != nil {
			return err
		} else if !ok {
			return apperr.Invalid("wrong_password", "The password is wrong.")
		}
		if err := q.DisableUserTOTP(ctx, user.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.TOTPDisable, Target: user.Email, IP: m.IP,
		})
	})
}

// CredentialInfo is the safe-to-show part of a credential.
type CredentialInfo struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Scopes     []string   `json:"scopes,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

func credentialInfos(rows []dbgen.Credential) []CredentialInfo {
	out := make([]CredentialInfo, 0, len(rows))
	for _, c := range rows {
		out = append(out, CredentialInfo{ID: c.ID, Name: c.Name, Scopes: c.Scopes, CreatedAt: c.CreatedAt, LastUsedAt: c.LastUsedAt})
	}
	return out
}

func cleanName(name, fallback string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = fallback
	}
	if len(name) > 100 {
		return "", apperr.Invalid("invalid_name", "Name is too long.")
	}
	return name, nil
}

// ListCredentials lists the caller's credentials of one kind.
func (s *Service) ListCredentials(ctx context.Context, id *Identity, kind string) ([]CredentialInfo, error) {
	var rows []dbgen.Credential
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) (err error) {
		rows, err = q.ListUserCredentials(ctx, dbgen.ListUserCredentialsParams{UserID: id.UserID, Kind: kind})
		return err
	})
	return credentialInfos(rows), err
}

// DeleteCredential removes one of the caller's own credentials.
func (s *Service) DeleteCredential(ctx context.Context, id *Identity, kind string, credID uuid.UUID, m Meta) error {
	action := audit.AppPasswordDelete
	switch kind {
	case KindPasskey:
		action = audit.PasskeyDelete
	case KindAPIKey:
		action = audit.APIKeyDelete
	case KindOAuth:
		action = audit.OAuthRevoke
	}
	return s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		n, err := q.DeleteUserCredential(ctx, dbgen.DeleteUserCredentialParams{ID: credID, UserID: id.UserID, Kind: kind})
		if err != nil {
			return err
		}
		if n == 0 {
			return apperr.ErrNotFound
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: action, Target: credID.String(), IP: m.IP,
		})
	})
}

// CreateAppPassword makes an app password for the caller. The returned
// secret is shown once; only its hash is stored.
func (s *Service) CreateAppPassword(ctx context.Context, id *Identity, name string, m Meta) (secret string, info CredentialInfo, err error) {
	name, err = cleanName(name, "App password")
	if err != nil {
		return "", info, err
	}
	secret, err = newAppPassword()
	if err != nil {
		return "", info, err
	}
	err = s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		row, err := q.CreateCredential(ctx, dbgen.CreateCredentialParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: id.TenantID, UserID: id.UserID,
			Kind: KindAppPassword, Name: name, SecretHash: hashToken(secret), Scopes: []string{},
		})
		if err != nil {
			return err
		}
		info = credentialInfos([]dbgen.Credential{row})[0]
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.AppPasswordCreate,
			Target: row.ID.String(), Detail: map[string]any{"name": name}, IP: m.IP,
		})
	})
	if err != nil {
		return "", CredentialInfo{}, err
	}
	return secret, info, nil
}

// VerifyAppPassword authenticates a non-browser client (CalDAV, CardDAV,
// mail apps) by email and app password.
func (s *Service) VerifyAppPassword(ctx context.Context, email, secret string, m Meta) (*Identity, error) {
	if s.failures.Exceeded(m.IP) {
		return nil, ErrRateLimited
	}
	var id *Identity
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		if !strings.HasPrefix(secret, AppPasswordPrefix) {
			return pgx.ErrNoRows
		}
		cred, err := q.GetCredentialBySecretHash(ctx, hashToken(secret))
		if err != nil {
			return err
		}
		user, err := q.GetUser(ctx, cred.UserID)
		if err != nil {
			return err
		}
		if cred.Kind != KindAppPassword || user.Status != "active" {
			return pgx.ErrNoRows
		}
		if ok, err := signsInAs(ctx, q, user, NormalizeEmail(email)); err != nil || !ok {
			if err == nil {
				err = pgx.ErrNoRows
			}
			return err
		}
		tenant, err := q.GetTenant(ctx, user.TenantID)
		if err != nil {
			return err
		}
		if !TenantOpen(tenant.Status) {
			return pgx.ErrNoRows
		}
		id = &Identity{
			UserID: user.ID, TenantID: user.TenantID, Email: user.Email, DisplayName: user.DisplayName,
			Role: user.Role, TOTPEnabled: user.TotpEnabledAt != nil, TenantName: tenant.Name,
			WorkspaceReadOnly: tenant.Status == TenantReadOnly,
		}
		return q.TouchCredential(ctx, cred.ID)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		s.failures.Add(m.IP)
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, err
	}
	// The app password was right, so this is not a failed attempt.
	if err := s.CheckSecondFactor(ctx, id); err != nil {
		return nil, err
	}
	return id, nil
}

// signsInAs reports whether a user may sign in to a mail app as email:
// their sign-in address, or the address of a personal mailbox they own.
// Mail apps set up automatically fill in the mailbox address.
func signsInAs(ctx context.Context, q *dbgen.Queries, user dbgen.User, email string) (bool, error) {
	if user.Email == email {
		return true, nil
	}
	boxes, err := q.MailboxesForUser(ctx, user.ID)
	if err != nil {
		return false, err
	}
	for _, b := range boxes {
		if b.Address == email && b.Type == "personal" && b.Permission == "owner" {
			return true, nil
		}
	}
	return false, nil
}

// errInvalidScope is answered for a key with no usable scope.
var errInvalidScope = apperr.Invalid("invalid_scope", "Choose what the key may do with mail, calendars or both.")

// checkScopes validates and normalises a new key's scopes: at most one
// mail scope, at most one calendar scope, at least one of them, and
// mailbox limits only with a mail scope.
func checkScopes(scopes []string) ([]string, []uuid.UUID, error) {
	var mail, cal string
	var boxes []uuid.UUID
	for _, sc := range scopes {
		sc = strings.TrimSpace(sc)
		switch sc {
		case "":
		case ScopeMail, ScopeMailRead, ScopeMailDraft:
			if mail != "" && mail != sc {
				return nil, nil, errInvalidScope
			}
			mail = sc
		case ScopeCalendar, ScopeCalendarRead:
			if cal != "" && cal != sc {
				return nil, nil, errInvalidScope
			}
			cal = sc
		default:
			rest, ok := strings.CutPrefix(sc, MailboxScopePrefix)
			mb, err := uuid.Parse(rest)
			if !ok || err != nil {
				return nil, nil, apperr.Invalid("invalid_scope", "%q is not a scope.", sc)
			}
			if !slices.Contains(boxes, mb) {
				boxes = append(boxes, mb)
			}
		}
	}
	if mail == "" && cal == "" {
		return nil, nil, errInvalidScope
	}
	if len(boxes) > 0 && mail == "" {
		return nil, nil, apperr.Invalid("invalid_scope", "Mailbox limits need a mail scope.")
	}
	if len(boxes) > 100 {
		return nil, nil, apperr.Invalid("invalid_scope", "A key can be limited to at most 100 mailboxes.")
	}
	out := []string{}
	for _, sc := range []string{mail, cal} {
		if sc != "" {
			out = append(out, sc)
		}
	}
	for _, mb := range boxes {
		out = append(out, MailboxScopePrefix+mb.String())
	}
	return out, boxes, nil
}

// CreateAPIKey makes an API key for the caller with the given scopes (see
// ScopeMail and the other scope constants). Mailbox limits must name
// mailboxes the caller is a member of. The returned secret is shown once.
func (s *Service) CreateAPIKey(ctx context.Context, id *Identity, name string, scopes []string, m Meta) (secret string, info CredentialInfo, err error) {
	name, err = cleanName(name, "API key")
	if err != nil {
		return "", info, err
	}
	scopes, boxes, err := checkScopes(scopes)
	if err != nil {
		return "", info, err
	}
	if id.ViaKey() {
		return "", info, apperr.ErrForbidden
	}
	secret, err = newAPIKey()
	if err != nil {
		return "", info, err
	}
	err = s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		if err := ownMailboxes(ctx, q, id.UserID, boxes); err != nil {
			return err
		}
		row, err := q.CreateCredential(ctx, dbgen.CreateCredentialParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: id.TenantID, UserID: id.UserID,
			Kind: KindAPIKey, Name: name, SecretHash: hashToken(secret), Scopes: scopes,
		})
		if err != nil {
			return err
		}
		info = credentialInfos([]dbgen.Credential{row})[0]
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.APIKeyCreate,
			Target: row.ID.String(), Detail: map[string]any{"name": name, "scopes": scopes}, IP: m.IP,
		})
	})
	if err != nil {
		return "", CredentialInfo{}, err
	}
	return secret, info, nil
}

// VerifyAPIKey authenticates a client by a Bearer token: an API key, or the
// device key of a phone or desktop app. It refuses people who must still
// set up two-step sign-in.
func (s *Service) VerifyAPIKey(ctx context.Context, secret string, m Meta) (*Identity, error) {
	id, err := s.VerifyKeyBeforePolicy(ctx, secret, m)
	if err != nil {
		return nil, err
	}
	if err := s.CheckSecondFactor(ctx, id); err != nil {
		return nil, err
	}
	return id, nil
}

// VerifyKeyBeforePolicy is VerifyAPIKey without the two-step sign-in
// policy, for callers that apply it themselves: the web app's routes for
// phones and desktop apps, which still let them sign out.
func (s *Service) VerifyKeyBeforePolicy(ctx context.Context, secret string, m Meta) (*Identity, error) {
	if s.failures.Exceeded(m.IP) {
		return nil, ErrRateLimited
	}
	var id *Identity
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		device := strings.HasPrefix(secret, DeviceKeyPrefix)
		if !device && !strings.HasPrefix(secret, APIKeyPrefix) {
			return pgx.ErrNoRows
		}
		cred, err := q.GetCredentialBySecretHash(ctx, hashToken(secret))
		if err != nil {
			return err
		}
		if device != (cred.Kind == KindDeviceKey) || (!device && (cred.Kind != KindAPIKey || len(cred.Scopes) == 0)) {
			return pgx.ErrNoRows
		}
		user, err := q.GetUser(ctx, cred.UserID)
		if err != nil {
			return err
		}
		tenant, err := q.GetTenant(ctx, user.TenantID)
		if err != nil {
			return err
		}
		if user.Status != "active" || !TenantOpen(tenant.Status) {
			return pgx.ErrNoRows
		}
		id = &Identity{
			UserID: user.ID, TenantID: user.TenantID, Email: user.Email, DisplayName: user.DisplayName,
			Role: user.Role, TOTPEnabled: user.TotpEnabledAt != nil, TenantName: tenant.Name, Scopes: cred.Scopes,
			WorkspaceReadOnly: tenant.Status == TenantReadOnly,
		}
		if device {
			id.Scopes, id.DeviceID = nil, cred.ID
		}
		// Written at most once a minute.
		if cred.LastUsedAt == nil || s.now().Sub(*cred.LastUsedAt) > time.Minute {
			return q.TouchCredential(ctx, cred.ID)
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		s.failures.Add(m.IP)
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, err
	}
	return id, nil
}

// PurgeExpiredSessions deletes sessions past their expiry, and unused
// sign-in links and OAuth leftovers with them.
func (s *Service) PurgeExpiredSessions(ctx context.Context) (int64, error) {
	var n int64
	err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		n, err = q.DeleteExpiredSessions(ctx)
		return err
	})
	if err == nil {
		_, err = s.store.Pool().Exec(ctx, `DELETE FROM sign_in_links WHERE expires_at <= now()`)
	}
	if err == nil {
		err = s.purgeOAuth(ctx)
	}
	return n, err
}

// SetClock replaces the service's time source, including the one used for
// rate limiting. For tests.
func (s *Service) SetClock(now func() time.Time) {
	s.now = now
	s.failures.now = now
	s.registrations.now = now
}

// Workspace statuses.
const (
	TenantActive    = "active"
	TenantReadOnly  = "read_only"
	TenantSuspended = "suspended"
	TenantDeleted   = "deleted"
)

// TenantOpen reports whether users of a workspace with this status may
// sign in: active and read-only workspaces, not suspended or deleted ones.
func TenantOpen(status string) bool { return status == TenantActive || status == TenantReadOnly }

// ErrWorkspaceReadOnly refuses changes while the workspace is read-only.
var ErrWorkspaceReadOnly = apperr.New(http.StatusForbidden, "workspace_read_only",
	"This workspace is read-only: you can read and export your data, but not change anything.")
