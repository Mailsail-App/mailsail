// Package sso signs people in through their workspace's OpenID Connect
// identity provider, and keeps the workspace's people and groups in step
// with the provider's directory over SCIM 2.0.
package sso

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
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
	"github.com/mailsail-app/mailsail/internal/events"
	"github.com/mailsail-app/mailsail/internal/mail/directory"
	"github.com/mailsail-app/mailsail/internal/netguard"
	"github.com/mailsail-app/mailsail/internal/secretbox"
)

// StateTTL is how long someone has to sign in at their provider.
const StateTTL = 10 * time.Minute

// Errors.
var (
	ErrNotConfigured = apperr.New(http.StatusNotFound, "sso_not_configured", "Single sign-on is not set up for this address.")
	ErrFailed        = apperr.New(http.StatusUnauthorized, "sso_failed", "Signing in with your identity provider did not work. Try again.")
	ErrNoAccount     = apperr.New(http.StatusForbidden, "sso_no_account", "Your identity provider vouched for an address that has no account here. Ask an admin to add you.")
	errDiscovery     = apperr.Invalid("sso_discovery_failed", "The issuer's OpenID configuration could not be read. Check the issuer address.")
)

// Service runs single sign-on and SCIM provisioning.
type Service struct {
	store       *db.Store
	box         *secretbox.Box
	auth        *auth.Service
	publicURL   *url.URL
	logger      *slog.Logger
	client      *http.Client
	multiTenant bool
	disc        discovery
	events      events.Sink
	now         func() time.Time
	dir         *directory.Service
	// deleteUserFn deletes a user for provisioning.
	deleteUserFn UserDeletion
}

// New creates the service.
func New(store *db.Store, box *secretbox.Box, authSvc *auth.Service, publicURL *url.URL, logger *slog.Logger) *Service {
	s := &Service{store: store, box: box, auth: authSvc, publicURL: publicURL, logger: logger, now: time.Now}
	s.client = httpClient(&net.Dialer{Timeout: 10 * time.Second})
	return s
}

func httpClient(d *net.Dialer) *http.Client {
	return &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment, DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second,
	}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// SetMultiTenant requires https issuers and refuses ones on private
// addresses, as on the hosted service.
func (s *Service) SetMultiTenant() {
	s.multiTenant = true
	s.client = httpClient(netguard.Dialer(10 * time.Second))
}

// SetHTTPClient replaces the client that talks to providers (tests).
func (s *Service) SetHTTPClient(c *http.Client) { s.client = c }

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// SetEvents reports people created by sign-in or provisioning.
func (s *Service) SetEvents(sink events.Sink) { s.events = sink }

// RedirectURI is where providers send people back to.
func (s *Service) RedirectURI() string {
	return strings.TrimSuffix(s.publicURL.String(), "/") + "/api/v1/auth/sso/callback"
}

// SCIMURL is the base address of the SCIM endpoint.
func (s *Service) SCIMURL() string { return strings.TrimSuffix(s.publicURL.String(), "/") + "/scim/v2" }

// Settings is a workspace's single sign-on, without secrets.
type Settings struct {
	Configured bool   `json:"configured"`
	Issuer     string `json:"issuer,omitempty"`
	ClientID   string `json:"client_id,omitempty"`
	HasSecret  bool   `json:"has_secret"`
	Enforced   bool   `json:"enforced"`
	AutoCreate bool   `json:"auto_create"`
	// RedirectURI is the address to register with the provider.
	RedirectURI string `json:"redirect_uri"`
	// SCIM is true while a provisioning token exists; SCIMTokenHint is its
	// last characters.
	SCIM          bool   `json:"scim"`
	SCIMTokenHint string `json:"scim_token_hint,omitempty"`
	SCIMURL       string `json:"scim_url"`
}

// Input sets up single sign-on. An empty ClientSecret keeps the stored
// one; KeepNoSecret clears it for a public client.
type Input struct {
	Issuer       string `json:"issuer"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret,omitempty"`
	ClearSecret  bool   `json:"clear_secret,omitempty"`
	Enforced     bool   `json:"enforced"`
	AutoCreate   bool   `json:"auto_create"`
}

type row struct {
	issuer, clientID string
	secret           []byte
	enforced, create bool
	scimHash         []byte
	scimHint         string
}

func load(ctx context.Context, tx pgx.Tx) (*row, error) {
	var r row
	err := tx.QueryRow(ctx, `SELECT issuer, client_id, client_secret_sealed, enforced, auto_create, scim_token_hash, scim_token_hint FROM sso_settings`).
		Scan(&r.issuer, &r.clientID, &r.secret, &r.enforced, &r.create, &r.scimHash, &r.scimHint)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

func (s *Service) view(r *row) Settings {
	v := Settings{RedirectURI: s.RedirectURI(), SCIMURL: s.SCIMURL()}
	if r == nil {
		return v
	}
	v.Configured = r.issuer != ""
	v.Issuer, v.ClientID, v.HasSecret, v.Enforced, v.AutoCreate = r.issuer, r.clientID, len(r.secret) > 0, r.enforced, r.create
	v.SCIM, v.SCIMTokenHint = r.scimHash != nil, r.scimHint
	return v
}

// Get returns the workspace's settings.
func (s *Service) Get(ctx context.Context, id *auth.Identity) (Settings, error) {
	var r *row
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) (err error) {
		r, err = load(ctx, tx)
		return err
	})
	return s.view(r), err
}

func secretPurpose(tenantID uuid.UUID) string { return "sso-client-secret:" + tenantID.String() }

// Put sets up or changes single sign-on. The issuer's discovery document
// must be readable.
func (s *Service) Put(ctx context.Context, id *auth.Identity, in Input, m auth.Meta) (Settings, error) {
	in.Issuer = strings.TrimSuffix(strings.TrimSpace(in.Issuer), "/")
	in.ClientID = strings.TrimSpace(in.ClientID)
	if in.Issuer == "" || len(in.Issuer) > 500 || checkURL(in.Issuer, !s.multiTenant) != nil {
		return Settings{}, apperr.Invalid("invalid_issuer", "Enter the issuer's https address.")
	}
	if in.ClientID == "" || len(in.ClientID) > 500 {
		return Settings{}, apperr.Invalid("invalid_client_id", "Enter the client ID the provider gave you.")
	}
	if len(in.ClientSecret) > 2000 {
		return Settings{}, apperr.Invalid("invalid_client_secret", "The client secret is too long.")
	}
	if _, err := s.disc.get(ctx, s.client, in.Issuer, !s.multiTenant, true, s.now()); err != nil {
		s.logger.InfoContext(ctx, "sso discovery failed", "tenant_id", id.TenantID, "error", err)
		return Settings{}, errDiscovery
	}
	var sealed []byte
	if in.ClientSecret != "" {
		var err error
		if sealed, err = s.box.Seal([]byte(in.ClientSecret), secretPurpose(id.TenantID)); err != nil {
			return Settings{}, err
		}
	}
	var out *row
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		cur, err := load(ctx, tx)
		if err != nil {
			return err
		}
		if sealed == nil && cur != nil && !in.ClearSecret {
			sealed = cur.secret
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sso_settings (tenant_id, issuer, client_id, client_secret_sealed, enforced, auto_create)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (tenant_id) DO UPDATE SET issuer = EXCLUDED.issuer, client_id = EXCLUDED.client_id,
				client_secret_sealed = EXCLUDED.client_secret_sealed, enforced = EXCLUDED.enforced,
				auto_create = EXCLUDED.auto_create, updated_at = now()`,
			id.TenantID, in.Issuer, in.ClientID, sealed, in.Enforced, in.AutoCreate); err != nil {
			return err
		}
		if out, err = load(ctx, tx); err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.SSOChange,
			Target: in.Issuer, Detail: map[string]any{"enforced": in.Enforced, "auto_create": in.AutoCreate}, IP: m.IP})
	})
	return s.view(out), err
}

// Delete turns single sign-on and provisioning off.
func (s *Service) Delete(ctx context.Context, id *auth.Identity, m auth.Meta) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM sso_settings`)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.ErrNotFound
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.SSORemove, IP: m.IP})
	})
}

// Required tells whether a workspace signs everyone but its owners in
// only through its provider.
func (s *Service) Required(ctx context.Context, tenantID uuid.UUID) (bool, error) {
	var enforced bool
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT enforced FROM sso_settings`).Scan(&enforced)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return enforced, err
}

// state travels in a sealed cookie between Start and Finish.
type state struct {
	Tenant   uuid.UUID `json:"t"`
	State    string    `json:"s"`
	Nonce    string    `json:"n"`
	Verifier string    `json:"v"`
	Expires  time.Time `json:"e"`
}

const statePurpose = "sso-state"

func random() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// tenantFor finds the workspace that signs in the person with email: the
// one they have an account in, else the one whose verified domain the
// address is on. (Whether that workspace will let them in is decided when
// they come back, so the answer here does not say who has an account.)
func (s *Service) tenantFor(ctx context.Context, email string) (uuid.UUID, error) {
	var tenantID uuid.UUID
	err := s.store.Pool().QueryRow(ctx, `SELECT tenant_id FROM users WHERE email = $1`, email).Scan(&tenantID)
	if err == nil {
		return tenantID, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, err
	}
	_, domain, _ := strings.Cut(email, "@")
	err = s.store.Pool().QueryRow(ctx, `SELECT d.tenant_id FROM domains d JOIN sso_settings s ON s.tenant_id = d.tenant_id
		JOIN tenants t ON t.id = d.tenant_id
		WHERE d.name = $1 AND d.verified_at IS NOT NULL AND s.issuer <> '' AND t.status <> 'deleted'`, domain).Scan(&tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotConfigured
	}
	return tenantID, err
}

// Start begins a sign-in for the person who signs in with email: it
// returns the provider's address to send them to and the sealed state to
// keep in a cookie until they come back.
func (s *Service) Start(ctx context.Context, email string) (string, string, error) {
	email = auth.NormalizeEmail(email)
	if !strings.Contains(email, "@") {
		return "", "", apperr.Invalid("invalid_email", "Enter your email address.")
	}
	tenantID, err := s.tenantFor(ctx, email)
	if err != nil {
		return "", "", err
	}
	var r *row
	if err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) (err error) {
		r, err = load(ctx, tx)
		return err
	}); err != nil {
		return "", "", err
	}
	if r == nil || r.issuer == "" {
		return "", "", ErrNotConfigured
	}
	p, err := s.disc.get(ctx, s.client, r.issuer, !s.multiTenant, false, s.now())
	if err != nil {
		s.logger.WarnContext(ctx, "sso discovery failed", "tenant_id", tenantID, "error", err)
		return "", "", ErrFailed
	}
	st := state{Tenant: tenantID, State: random(), Nonce: random(), Verifier: random(), Expires: s.now().Add(StateTTL)}
	raw, _ := json.Marshal(st)
	sealed, err := s.box.Seal(raw, statePurpose)
	if err != nil {
		return "", "", err
	}
	challenge := sha256.Sum256([]byte(st.Verifier))
	q := url.Values{
		"response_type": {"code"}, "client_id": {r.clientID}, "redirect_uri": {s.RedirectURI()},
		"scope": {"openid email profile"}, "state": {st.State}, "nonce": {st.Nonce},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"},
		"login_hint": {email},
	}
	sep := "?"
	if strings.Contains(p.AuthEndpoint, "?") {
		sep = "&"
	}
	return p.AuthEndpoint + sep + q.Encode(), base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Finish completes a sign-in when the provider sends the person back with
// code, and returns a session token for them.
func (s *Service) Finish(ctx context.Context, cookie, gotState, code string, m auth.Meta) (string, error) {
	sealed, err := base64.RawURLEncoding.DecodeString(cookie)
	if err != nil || cookie == "" {
		return "", ErrFailed
	}
	raw, err := s.box.Open(sealed, statePurpose)
	if err != nil {
		return "", ErrFailed
	}
	var st state
	if json.Unmarshal(raw, &st) != nil || st.State == "" || gotState != st.State || !s.now().Before(st.Expires) || code == "" {
		return "", ErrFailed
	}
	var r *row
	if err := s.store.TenantTx(ctx, st.Tenant, func(tx pgx.Tx) (err error) {
		r, err = load(ctx, tx)
		return err
	}); err != nil {
		return "", err
	}
	if r == nil || r.issuer == "" {
		return "", ErrNotConfigured
	}
	secret := ""
	if len(r.secret) > 0 {
		b, err := s.box.Open(r.secret, secretPurpose(st.Tenant))
		if err != nil {
			return "", err
		}
		secret = string(b)
	}
	allowHTTP := !s.multiTenant
	p, err := s.disc.get(ctx, s.client, r.issuer, allowHTTP, false, s.now())
	if err != nil {
		s.logger.WarnContext(ctx, "sso discovery failed", "tenant_id", st.Tenant, "error", err)
		return "", ErrFailed
	}
	idToken, err := exchange(ctx, s.client, p, r.clientID, secret, code, s.RedirectURI(), st.Verifier)
	if err != nil {
		s.logger.WarnContext(ctx, "sso code exchange failed", "tenant_id", st.Tenant, "error", err)
		return "", ErrFailed
	}
	claims, err := verifyIDToken(idToken, p, r.clientID, st.Nonce, s.now())
	if errors.Is(err, errUnknownKey) {
		// The provider may have rotated its keys.
		if p, err = s.disc.get(ctx, s.client, r.issuer, allowHTTP, true, s.now()); err == nil {
			claims, err = verifyIDToken(idToken, p, r.clientID, st.Nonce, s.now())
		}
	}
	if err != nil {
		s.logger.WarnContext(ctx, "sso id token refused", "tenant_id", st.Tenant, "error", err)
		return "", ErrFailed
	}
	email := auth.NormalizeEmail(claims.Email)
	// A provider that says the address is unproven is not believed.
	if email == "" || !strings.Contains(email, "@") || (claims.EmailVerified != nil && !claims.verified()) {
		return "", ErrNoAccount
	}
	userID, err := s.userFor(ctx, st.Tenant, r, email, claims.Name, m)
	if err != nil {
		return "", err
	}
	return s.auth.SignInSSO(ctx, st.Tenant, userID, m)
}

// userFor finds the workspace's user with email, or adds one when the
// workspace adds people on first sign-in and the address is on one of its
// verified domains.
func (s *Service) userFor(ctx context.Context, tenantID uuid.UUID, r *row, email, name string, m auth.Meta) (uuid.UUID, error) {
	var userID uuid.UUID
	var created bool
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT id FROM users WHERE email = $1`, email).Scan(&userID)
		if err == nil || !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if !r.create {
			return ErrNoAccount
		}
		_, domain, _ := strings.Cut(email, "@")
		var ours bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM domains WHERE name = $1 AND verified_at IS NOT NULL)`, domain).Scan(&ours); err != nil {
			return err
		}
		if !ours {
			return ErrNoAccount
		}
		u, err := createUser(ctx, tx, tenantID, email, name, "", "sso", m)
		if err != nil {
			return err
		}
		userID, created = u.ID, true
		return nil
	})
	if errors.Is(err, errUserLimit) || apperr.IsUniqueViolation(err, "users_email_key") {
		return uuid.Nil, ErrNoAccount
	}
	if created {
		events.Emit(ctx, s.events, tenantID, events.Event{Type: events.UserCreated, Data: map[string]any{"user_id": userID, "email": email, "role": auth.RoleMember}})
	}
	return userID, err
}

var errUserLimit = apperr.New(http.StatusForbidden, "user_limit_reached", "This workspace's plan has no room for more users.")

// createUser adds a member who signs in through the provider (their
// password is random and unknown) with a personal mailbox at their
// address when it is free on a verified domain.
func createUser(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, email, name, externalID, source string, m auth.Meta) (dbgen.User, error) {
	var limit *int32
	if _, err := tx.Exec(ctx, `RESET ROLE`); err != nil {
		return dbgen.User{}, err
	}
	if err := tx.QueryRow(ctx, `SELECT quota_users FROM tenants WHERE id = $1`, tenantID).Scan(&limit); err != nil {
		return dbgen.User{}, err
	}
	if _, err := tx.Exec(ctx, `SET LOCAL ROLE `+db.AppRole); err != nil {
		return dbgen.User{}, err
	}
	if limit != nil {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('users:' || $1::text, 0))`, tenantID); err != nil {
			return dbgen.User{}, err
		}
		var n int32
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
			return dbgen.User{}, err
		}
		if n >= *limit {
			return dbgen.User{}, errUserLimit
		}
	}
	hash, err := auth.HashPassword(random())
	if err != nil {
		return dbgen.User{}, err
	}
	q := dbgen.New(tx)
	u, err := q.CreateUser(ctx, dbgen.CreateUserParams{
		ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, Email: email, DisplayName: strings.TrimSpace(name), Role: auth.RoleMember, PasswordHash: hash,
	})
	if err != nil {
		return u, err
	}
	if externalID != "" {
		if _, err := tx.Exec(ctx, `UPDATE users SET external_id = $2 WHERE id = $1`, u.ID, externalID); err != nil {
			return u, err
		}
	}
	if _, err := directory.ProvisionPersonalMailbox(ctx, q, tenantID, u.ID, email, name); err != nil {
		return u, err
	}
	return u, audit.Record(ctx, q, audit.Entry{TenantID: tenantID, Action: audit.UserCreate, Target: email,
		Detail: map[string]any{"role": auth.RoleMember, "source": source}, IP: m.IP})
}
