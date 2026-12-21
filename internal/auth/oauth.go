package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// OAuth 2.1 for the MCP endpoint: an app registers itself, sends the user
// to the approval page, exchanges the one-time code it gets back (with
// PKCE), and refreshes its short-lived access tokens. An approved app is a
// credential of kind KindOAuth, with the same scopes as an API key.

// KindOAuth is an app the user approved.
const KindOAuth = "oauth"

// OAuthTokenPrefix marks access tokens; the other two are codes and refresh
// tokens.
const (
	OAuthTokenPrefix   = "msat_"
	oauthRefreshPrefix = "msrt_"
	oauthCodePrefix    = "msac_"
)

// Lifetimes.
const (
	OAuthAccessTTL  = time.Hour
	oauthRefreshTTL = 90 * 24 * time.Hour // from the last refresh
	oauthCodeTTL    = 5 * time.Minute
	// A refresh token exchanged twice within the grace is a client that
	// lost the answer; later, it is taken for a stolen copy.
	oauthRefreshGrace = time.Minute
	maxRegistrations  = 60 // per IP and minute
)

// OAuthScopes are the scopes apps can ask for.
var OAuthScopes = []string{ScopeMailRead, ScopeMailDraft, ScopeMail, ScopeCalendarRead, ScopeCalendar}

// OAuthError is an error as the OAuth endpoints answer it (RFC 6749 §5.2).
type OAuthError struct {
	Status      int
	Code        string
	Description string
}

func (e *OAuthError) Error() string { return e.Code + ": " + e.Description }

func oauthErr(code, description string) *OAuthError {
	status := http.StatusBadRequest
	if code == "invalid_client" {
		status = http.StatusUnauthorized
	}
	return &OAuthError{Status: status, Code: code, Description: description}
}

// OAuthClientInput is an app's registration (RFC 7591); other metadata is
// ignored.
type OAuthClientInput struct {
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

// OAuthClient is a registered app.
type OAuthClient struct {
	ID           uuid.UUID
	Name         string
	RedirectURIs []string
	AuthMethod   string
	// Secret is set only in the answer to the registration.
	Secret string
}

var schemePattern = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)

// Schemes a browser would run or open itself rather than hand to an app.
var refusedSchemes = []string{"javascript", "data", "vbscript", "blob", "filesystem", "file", "about", "view-source",
	"chrome", "resource", "ws", "wss", "ftp", "intent", "mailto", "tel", "sms"}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// validRedirectURI accepts https addresses, http ones on the user's own
// machine, and private schemes of desktop and phone apps (cursor://…).
func validRedirectURI(raw string) bool {
	if raw == "" || len(raw) > 2000 || strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r == '\\' || r > '~' }) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Fragment != "" || strings.Contains(raw, "#") || u.User != nil || u.Opaque != "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return u.Hostname() != ""
	case "http":
		return isLoopback(u.Hostname())
	}
	return schemePattern.MatchString(u.Scheme) && !slices.Contains(refusedSchemes, u.Scheme) && (u.Host != "" || strings.HasPrefix(u.Path, "/"))
}

// redirectMatches compares exactly, except that an app listening on the
// user's own machine may use any port (RFC 8252 §7.3).
func redirectMatches(registered, given string) bool {
	if registered == given {
		return true
	}
	a, errA := url.Parse(registered)
	b, errB := url.Parse(given)
	if errA != nil || errB != nil || a.Scheme != "http" || b.Scheme != "http" || !isLoopback(a.Hostname()) || a.Hostname() != b.Hostname() {
		return false
	}
	return validRedirectURI(given) && a.EscapedPath() == b.EscapedPath() && a.RawQuery == b.RawQuery
}

// cleanClientName keeps an app's name printable and on one line: it is
// shown to the user who decides.
func cleanClientName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) { // controls, and marks that reorder text
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, ""))
	name = strings.Join(strings.Fields(name), " ")
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60])
	}
	return name
}

func newOAuthSecret(prefix string) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

// RegisterOAuthClient stores an app. Anybody may call it: registering
// gives no access, and apps nobody approves are deleted after a week.
func (s *Service) RegisterOAuthClient(ctx context.Context, in OAuthClientInput, m Meta) (OAuthClient, error) {
	if s.registrations.Exceeded(m.IP) {
		return OAuthClient{}, &OAuthError{Status: http.StatusTooManyRequests, Code: "temporarily_unavailable", Description: "Too many registrations. Try again in a minute."}
	}
	s.registrations.Add(m.IP)
	if len(in.RedirectURIs) == 0 || len(in.RedirectURIs) > 10 {
		return OAuthClient{}, oauthErr("invalid_redirect_uri", "Give 1 to 10 redirect_uris.")
	}
	for _, u := range in.RedirectURIs {
		if !validRedirectURI(u) {
			return OAuthClient{}, oauthErr("invalid_redirect_uri", "A redirect URI must use https, http on localhost, or an app's own scheme, without a fragment.")
		}
	}
	c := OAuthClient{ID: uuid.New(), Name: cleanClientName(in.ClientName), RedirectURIs: in.RedirectURIs, AuthMethod: in.TokenEndpointAuthMethod}
	if c.Name == "" {
		u, _ := url.Parse(in.RedirectURIs[0])
		if c.Name = cleanClientName(u.Hostname()); c.Name == "" {
			c.Name = "App"
		}
	}
	var hash []byte
	switch c.AuthMethod {
	case "", "client_secret_basic", "client_secret_post":
		if c.AuthMethod == "" {
			c.AuthMethod = "client_secret_basic" // RFC 7591's default
		}
		var err error
		if c.Secret, err = newOAuthSecret("mscs_"); err != nil {
			return OAuthClient{}, err
		}
		hash = hashToken(c.Secret)
	case "none":
	default:
		return OAuthClient{}, oauthErr("invalid_client_metadata", "token_endpoint_auth_method must be none, client_secret_post or client_secret_basic.")
	}
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		return q.CreateOAuthClient(ctx, dbgen.CreateOAuthClientParams{ID: c.ID, Name: c.Name, RedirectUris: c.RedirectURIs, AuthMethod: c.AuthMethod, SecretHash: hash})
	})
	return c, err
}

// OAuthRequest is what an app asks for at the approval page.
type OAuthRequest struct {
	ClientID            string `json:"client_id"`
	RedirectURI         string `json:"redirect_uri"`
	ResponseType        string `json:"response_type"`
	Scope               string `json:"scope"`
	State               string `json:"state"`
	CodeChallenge       string `json:"code_challenge"`
	CodeChallengeMethod string `json:"code_challenge_method"`
	Resource            string `json:"resource"`
}

var challengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

func badOAuthRequest(msg string) error { return apperr.Invalid("invalid_oauth_request", "%s", msg) }

// CheckOAuthRequest validates a request before the user sees it. Nothing is
// sent back to the app for a bad one: the page says so instead, so that it
// cannot be used to bounce people to other sites.
func (s *Service) CheckOAuthRequest(ctx context.Context, in OAuthRequest) (OAuthClient, error) {
	id, err := uuid.Parse(in.ClientID)
	if err != nil {
		return OAuthClient{}, apperr.New(http.StatusNotFound, "oauth_client_unknown", "This app is not registered here any more. Remove the connection in the app and add it again.")
	}
	var row dbgen.OauthClient
	err = s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		row, err = q.GetOAuthClient(ctx, id)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return OAuthClient{}, apperr.New(http.StatusNotFound, "oauth_client_unknown", "This app is not registered here any more. Remove the connection in the app and add it again.")
	}
	if err != nil {
		return OAuthClient{}, err
	}
	switch {
	case !slices.ContainsFunc(row.RedirectUris, func(u string) bool { return redirectMatches(u, in.RedirectURI) }):
		return OAuthClient{}, badOAuthRequest("The app asked to send you to an address it did not register.")
	case in.ResponseType != "code":
		return OAuthClient{}, badOAuthRequest("The app must ask for response_type=code.")
	case in.CodeChallengeMethod != "S256" || !challengePattern.MatchString(in.CodeChallenge):
		return OAuthClient{}, badOAuthRequest("The app must use PKCE with code_challenge_method=S256.")
	case len(in.State) > 4096:
		return OAuthClient{}, badOAuthRequest("The app's state is too long.")
	}
	return OAuthClient{ID: row.ID, Name: row.Name, RedirectURIs: row.RedirectUris, AuthMethod: row.AuthMethod}, nil
}

// ApproveOAuth records the user's choice of scopes and returns the one-time
// code for the app.
func (s *Service) ApproveOAuth(ctx context.Context, id *Identity, in OAuthRequest, scopes []string, m Meta) (string, error) {
	if id.ViaKey() {
		return "", apperr.ErrForbidden
	}
	client, err := s.CheckOAuthRequest(ctx, in)
	if err != nil {
		return "", err
	}
	scopes, boxes, err := checkScopes(scopes)
	if err != nil {
		return "", err
	}
	code, err := newOAuthSecret(oauthCodePrefix)
	if err != nil {
		return "", err
	}
	err = s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		if err := ownMailboxes(ctx, q, id.UserID, boxes); err != nil {
			return err
		}
		if err := q.CreateOAuthCode(ctx, dbgen.CreateOAuthCodeParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: id.TenantID, UserID: id.UserID, ClientID: client.ID, CodeHash: hashToken(code),
			RedirectUri: in.RedirectURI, CodeChallenge: in.CodeChallenge, Scopes: scopes, ExpiresAt: s.now().Add(oauthCodeTTL),
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.OAuthApprove,
			Target: client.Name, Detail: map[string]any{"scopes": scopes, "client_id": client.ID, "redirect_uri": in.RedirectURI}, IP: m.IP,
		})
	})
	return code, err
}

// ownMailboxes checks that the user is a member of every mailbox in boxes.
func ownMailboxes(ctx context.Context, q *dbgen.Queries, userID uuid.UUID, boxes []uuid.UUID) error {
	if len(boxes) == 0 {
		return nil
	}
	mine, err := q.MailboxesForUser(ctx, userID)
	if err != nil {
		return err
	}
	for _, mb := range boxes {
		if !slices.ContainsFunc(mine, func(r dbgen.MailboxesForUserRow) bool { return r.ID == mb }) {
			return apperr.ErrNotFound
		}
	}
	return nil
}

// OAuthTokenInput is a call of the token endpoint.
type OAuthTokenInput struct {
	GrantType, Code, RedirectURI, CodeVerifier, RefreshToken string
	ClientID, ClientSecret                                   string
}

// OAuthTokens is its answer.
type OAuthTokens struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

// oauthClient authenticates the app calling the token endpoint.
func oauthClient(ctx context.Context, q *dbgen.Queries, clientID, secret string) (dbgen.OauthClient, error) {
	bad := oauthErr("invalid_client", "Unknown client, or a wrong client secret.")
	id, err := uuid.Parse(clientID)
	if err != nil {
		return dbgen.OauthClient{}, bad
	}
	c, err := q.GetOAuthClient(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, bad
	}
	if err != nil {
		return c, err
	}
	if c.AuthMethod != "none" && subtle.ConstantTimeCompare(hashToken(secret), c.SecretHash) != 1 {
		return c, bad
	}
	return c, nil
}

// ExchangeOAuth answers the token endpoint.
func (s *Service) ExchangeOAuth(ctx context.Context, in OAuthTokenInput) (OAuthTokens, error) {
	var (
		out     OAuthTokens
		refused *OAuthError // an error whose side effects must still commit
	)
	err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		client, err := oauthClient(ctx, q, in.ClientID, in.ClientSecret)
		if err != nil {
			return err
		}
		switch in.GrantType {
		case "authorization_code":
			out, refused, err = s.redeemCode(ctx, q, client, in)
		case "refresh_token":
			out, refused, err = s.refresh(ctx, q, client, in)
		default:
			err = oauthErr("unsupported_grant_type", "Use authorization_code or refresh_token.")
		}
		return err
	})
	if err == nil && refused != nil {
		err = refused
	}
	return out, err
}

func (s *Service) redeemCode(ctx context.Context, q *dbgen.Queries, client dbgen.OauthClient, in OAuthTokenInput) (OAuthTokens, *OAuthError, error) {
	bad := oauthErr("invalid_grant", "The code is wrong, expired or already used.")
	code, err := q.GetOAuthCodeForUpdate(ctx, hashToken(in.Code))
	if errors.Is(err, pgx.ErrNoRows) {
		return OAuthTokens{}, bad, nil
	}
	if err != nil {
		return OAuthTokens{}, nil, err
	}
	if code.ClientID != client.ID {
		return OAuthTokens{}, bad, nil
	}
	if code.UsedAt != nil {
		// Somebody else has a copy: end what the first use gave.
		if code.CredentialID != nil {
			err = q.DeleteOAuthGrant(ctx, *code.CredentialID)
		}
		return OAuthTokens{}, bad, err
	}
	verifier := sha256.Sum256([]byte(in.CodeVerifier))
	if !s.now().Before(code.ExpiresAt) || in.RedirectURI != code.RedirectUri || len(in.CodeVerifier) < 43 || len(in.CodeVerifier) > 128 ||
		subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(verifier[:])), []byte(code.CodeChallenge)) != 1 {
		return OAuthTokens{}, bad, nil
	}
	if ok, err := mayUseOAuth(ctx, q, code.UserID); err != nil || !ok {
		return OAuthTokens{}, bad, err
	}
	grant := uuid.Must(uuid.NewV7())
	if err := q.CreateOAuthGrant(ctx, dbgen.CreateOAuthGrantParams{
		ID: grant, TenantID: code.TenantID, UserID: code.UserID, Name: client.Name, Scopes: code.Scopes, OauthClientID: &client.ID,
	}); err != nil {
		return OAuthTokens{}, nil, err
	}
	if err := q.DeleteOtherOAuthGrants(ctx, dbgen.DeleteOtherOAuthGrantsParams{UserID: code.UserID, OauthClientID: &client.ID, ID: grant}); err != nil {
		return OAuthTokens{}, nil, err
	}
	now := s.now()
	if err := q.UseOAuthCode(ctx, dbgen.UseOAuthCodeParams{ID: code.ID, UsedAt: &now, CredentialID: &grant}); err != nil {
		return OAuthTokens{}, nil, err
	}
	if err := q.TouchOAuthClient(ctx, client.ID); err != nil {
		return OAuthTokens{}, nil, err
	}
	out, err := s.issueTokens(ctx, q, code.TenantID, grant, code.Scopes)
	return out, nil, err
}

func (s *Service) refresh(ctx context.Context, q *dbgen.Queries, client dbgen.OauthClient, in OAuthTokenInput) (OAuthTokens, *OAuthError, error) {
	bad := oauthErr("invalid_grant", "The refresh token is wrong, expired or revoked.")
	tok, err := q.GetOAuthTokenForUpdate(ctx, hashToken(in.RefreshToken))
	if errors.Is(err, pgx.ErrNoRows) {
		return OAuthTokens{}, bad, nil
	}
	if err != nil {
		return OAuthTokens{}, nil, err
	}
	grant, err := q.GetOAuthGrant(ctx, tok.CredentialID)
	if err != nil {
		return OAuthTokens{}, nil, err
	}
	if tok.Kind != "refresh" || grant.OauthClientID == nil || *grant.OauthClientID != client.ID || !s.now().Before(tok.ExpiresAt) {
		return OAuthTokens{}, bad, nil
	}
	if tok.UsedAt != nil && s.now().Sub(*tok.UsedAt) > oauthRefreshGrace {
		return OAuthTokens{}, bad, q.DeleteOAuthGrant(ctx, grant.ID)
	}
	if ok, err := mayUseOAuth(ctx, q, grant.UserID); err != nil || !ok {
		return OAuthTokens{}, bad, err
	}
	now := s.now()
	if err := q.UseOAuthToken(ctx, dbgen.UseOAuthTokenParams{ID: tok.ID, UsedAt: &now}); err != nil {
		return OAuthTokens{}, nil, err
	}
	out, err := s.issueTokens(ctx, q, grant.TenantID, grant.ID, grant.Scopes)
	return out, nil, err
}

// mayUseOAuth reports whether the user and their workspace are open.
func mayUseOAuth(ctx context.Context, q *dbgen.Queries, userID uuid.UUID) (bool, error) {
	user, err := q.GetUser(ctx, userID)
	if err != nil {
		return false, err
	}
	t, err := q.GetTenant(ctx, user.TenantID)
	return err == nil && user.Status == "active" && TenantOpen(t.Status), err
}

func (s *Service) issueTokens(ctx context.Context, q *dbgen.Queries, tenantID, grant uuid.UUID, scopes []string) (OAuthTokens, error) {
	out := OAuthTokens{TokenType: "Bearer", ExpiresIn: int(OAuthAccessTTL.Seconds())}
	var named []string
	for _, sc := range scopes {
		if !strings.HasPrefix(sc, MailboxScopePrefix) {
			named = append(named, sc)
		}
	}
	out.Scope = strings.Join(named, " ")
	for _, t := range []struct {
		kind, prefix string
		ttl          time.Duration
		to           *string
	}{{"access", OAuthTokenPrefix, OAuthAccessTTL, &out.AccessToken}, {"refresh", oauthRefreshPrefix, oauthRefreshTTL, &out.RefreshToken}} {
		secret, err := newOAuthSecret(t.prefix)
		if err != nil {
			return out, err
		}
		if err := q.CreateOAuthToken(ctx, dbgen.CreateOAuthTokenParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, CredentialID: grant, Kind: t.kind, TokenHash: hashToken(secret), ExpiresAt: s.now().Add(t.ttl),
		}); err != nil {
			return out, err
		}
		*t.to = secret
	}
	return out, nil
}

// RevokeOAuth ends an app's access given one of its tokens (RFC 7009). An
// unknown token is no error.
func (s *Service) RevokeOAuth(ctx context.Context, token, clientID, clientSecret string) error {
	return s.store.System(ctx, func(q *dbgen.Queries) error {
		client, err := oauthClient(ctx, q, clientID, clientSecret)
		if err != nil {
			return err
		}
		tok, err := q.GetOAuthToken(ctx, hashToken(token))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		grant, err := q.GetOAuthGrant(ctx, tok.CredentialID)
		if err != nil {
			return err
		}
		if grant.OauthClientID == nil || *grant.OauthClientID != client.ID {
			return nil
		}
		return q.DeleteOAuthGrant(ctx, grant.ID)
	})
}

// VerifyOAuthToken authenticates an approved app by its access token. Stale
// tokens are routine, and the tokens cannot be guessed, so failures do not
// count towards the sign-in limit: many users' apps may share an address.
func (s *Service) VerifyOAuthToken(ctx context.Context, token string) (*Identity, error) {
	if !strings.HasPrefix(token, OAuthTokenPrefix) {
		return nil, ErrInvalidCredentials
	}
	var id *Identity
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		tok, err := q.GetOAuthToken(ctx, hashToken(token))
		if err != nil {
			return err
		}
		if tok.Kind != "access" || !s.now().Before(tok.ExpiresAt) {
			return pgx.ErrNoRows
		}
		grant, err := q.GetOAuthGrant(ctx, tok.CredentialID)
		if err != nil {
			return err
		}
		user, err := q.GetUser(ctx, grant.UserID)
		if err != nil {
			return err
		}
		t, err := q.GetTenant(ctx, user.TenantID)
		if err != nil {
			return err
		}
		if user.Status != "active" || !TenantOpen(t.Status) || len(grant.Scopes) == 0 {
			return pgx.ErrNoRows
		}
		id = &Identity{
			UserID: user.ID, TenantID: user.TenantID, Email: user.Email, DisplayName: user.DisplayName,
			Role: user.Role, TOTPEnabled: user.TotpEnabledAt != nil, TenantName: t.Name, Scopes: grant.Scopes,
			WorkspaceReadOnly: t.Status == TenantReadOnly,
		}
		if grant.LastUsedAt == nil || s.now().Sub(*grant.LastUsedAt) > time.Minute {
			return q.TouchCredential(ctx, grant.ID)
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, err
	}
	if err := s.CheckSecondFactor(ctx, id); err != nil {
		return nil, err
	}
	return id, nil
}

// purgeOAuth deletes what has expired: tokens and codes, approvals with no
// token left, and apps nobody approved within a week or used for a year.
func (s *Service) purgeOAuth(ctx context.Context) error {
	for _, stmt := range []string{
		`DELETE FROM oauth_codes WHERE expires_at < now() - interval '1 day'`,
		// Used refresh tokens stay a week, to notice a stolen copy.
		`DELETE FROM oauth_tokens WHERE expires_at <= now() OR used_at < now() - interval '7 days'`,
		`DELETE FROM credentials c WHERE kind = 'oauth' AND created_at < now() - interval '1 hour'
			AND NOT EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.credential_id = c.id)`,
		`DELETE FROM oauth_clients c WHERE COALESCE(last_used_at + interval '1 year', created_at + interval '7 days') < now()
			AND NOT EXISTS (SELECT 1 FROM credentials k WHERE k.oauth_client_id = c.id)`,
	} {
		if _, err := s.store.Pool().Exec(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

// Mailboxes lists the mailboxes the user is a member of, to limit an app to
// some of them.
func (s *Service) Mailboxes(ctx context.Context, id *Identity) (rows []dbgen.MailboxesForUserRow, err error) {
	err = s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) (err error) {
		rows, err = q.MailboxesForUser(ctx, id.UserID)
		return err
	})
	return rows, err
}
