package api

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/mcp"
)

// OAuth for the MCP endpoint. A client given only the /mcp address finds
// its way from the 401 there: the protected-resource metadata (RFC 9728)
// names this server as the authorization server, whose metadata (RFC 8414)
// names the endpoints below. Everything but the approval page is for
// programs: no cookies, no origin check.
//
// On a hosted install each workspace's address serves /mcp too, but there
// is one authorization server, at the public address.
const (
	oauthAuthorizePath = "/oauth/authorize" // the web client's approval page
	oauthTokenPath     = "/oauth/token"
	oauthRegisterPath  = "/oauth/register"
	oauthRevokePath    = "/oauth/revoke"
	maxOAuthBody       = 64 << 10
)

func (a *app) issuer() string { return a.d.PublicURL.Scheme + "://" + a.d.PublicURL.Host }

func (a *app) mountOAuth(r chi.Router) {
	for _, p := range []string{mcp.ResourceMetadataPath, mcp.ResourceMetadataPath + mcp.Path} {
		r.Get(p, a.oauthResource)
	}
	for _, p := range []string{"/.well-known/oauth-authorization-server", "/.well-known/oauth-authorization-server" + mcp.Path} {
		r.Get(p, a.oauthMetadata)
	}
	r.Post(oauthRegisterPath, a.oauthRegister)
	r.Post(oauthTokenPath, a.oauthToken)
	r.Post(oauthRevokePath, a.oauthRevoke)
}

// oauthResource describes the MCP endpoint at the address asked.
func (a *app) oauthResource(w http.ResponseWriter, r *http.Request) {
	base := a.issuer()
	if a.d.Tenants != nil && a.d.Tenants.IsWorkspaceHost(r.Host) {
		base = a.d.PublicURL.Scheme + "://" + strings.ToLower(r.Host)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 base + mcp.Path,
		"resource_name":            "Mailsail",
		"authorization_servers":    []string{a.issuer()},
		"scopes_supported":         auth.OAuthScopes,
		"bearer_methods_supported": []string{"header"},
	})
}

func (a *app) oauthMetadata(w http.ResponseWriter, _ *http.Request) {
	iss := a.issuer()
	methods := []string{"none", "client_secret_post", "client_secret_basic"}
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         iss,
		"authorization_endpoint":                         iss + oauthAuthorizePath,
		"token_endpoint":                                 iss + oauthTokenPath,
		"registration_endpoint":                          iss + oauthRegisterPath,
		"revocation_endpoint":                            iss + oauthRevokePath,
		"scopes_supported":                               auth.OAuthScopes,
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          methods,
		"revocation_endpoint_auth_methods_supported":     methods,
		"authorization_response_iss_parameter_supported": true,
	})
}

func (a *app) oauthFail(w http.ResponseWriter, r *http.Request, err error) {
	var oe *auth.OAuthError
	if !errors.As(err, &oe) {
		a.d.Logger.ErrorContext(r.Context(), "oauth", "path", r.URL.Path, "error", err)
		oe = &auth.OAuthError{Status: http.StatusInternalServerError, Code: "server_error", Description: "Something went wrong. Try again."}
	}
	if oe.Code == "invalid_client" {
		w.Header().Set("WWW-Authenticate", `Basic realm="mailsail"`)
	}
	writeJSON(w, oe.Status, map[string]string{"error": oe.Code, "error_description": oe.Description})
}

func (a *app) oauthRegister(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxOAuthBody)
	var in auth.OAuthClientInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		a.oauthFail(w, r, &auth.OAuthError{Status: http.StatusBadRequest, Code: "invalid_client_metadata", Description: "Send the client's metadata as a JSON object."})
		return
	}
	c, err := a.d.Auth.RegisterOAuthClient(r.Context(), in, a.meta(r))
	if err != nil {
		a.oauthFail(w, r, err)
		return
	}
	out := map[string]any{
		"client_id":                  c.ID.String(),
		"client_name":                c.Name,
		"redirect_uris":              c.RedirectURIs,
		"token_endpoint_auth_method": c.AuthMethod,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
	}
	if c.Secret != "" {
		out["client_secret"], out["client_secret_expires_at"] = c.Secret, 0
	}
	writeJSON(w, http.StatusCreated, out)
}

// oauthForm reads a form body and the app's own credentials, which come in
// the form or as HTTP Basic.
func oauthForm(w http.ResponseWriter, r *http.Request) (form url.Values, clientID, secret string, err error) {
	bad := &auth.OAuthError{Status: http.StatusBadRequest, Code: "invalid_request", Description: "Send the parameters once each, as application/x-www-form-urlencoded."}
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/x-www-form-urlencoded" {
		return nil, "", "", bad
	}
	body, rerr := io.ReadAll(http.MaxBytesReader(w, r.Body, maxOAuthBody))
	if rerr != nil {
		return nil, "", "", bad
	}
	if form, rerr = url.ParseQuery(string(body)); rerr != nil {
		return nil, "", "", bad
	}
	for k, v := range form {
		if len(v) > 1 && k != "resource" {
			return nil, "", "", bad
		}
	}
	clientID, secret = form.Get("client_id"), form.Get("client_secret")
	if u, p, ok := r.BasicAuth(); ok {
		// Both halves are form-encoded first (RFC 6749 §2.3.1).
		u, e1 := url.QueryUnescape(u)
		p, e2 := url.QueryUnescape(p)
		if e1 != nil || e2 != nil || (clientID != "" && clientID != u) {
			return nil, "", "", bad
		}
		clientID, secret = u, p
	}
	return form, clientID, secret, nil
}

func (a *app) oauthToken(w http.ResponseWriter, r *http.Request) {
	form, clientID, secret, err := oauthForm(w, r)
	if err == nil && !a.resourcesOK(form["resource"]) {
		err = &auth.OAuthError{Status: http.StatusBadRequest, Code: "invalid_target", Description: "Tokens are only for this server's /mcp address."}
	}
	var out auth.OAuthTokens
	if err == nil {
		out, err = a.d.Auth.ExchangeOAuth(r.Context(), auth.OAuthTokenInput{
			GrantType: form.Get("grant_type"), Code: form.Get("code"), RedirectURI: form.Get("redirect_uri"),
			CodeVerifier: form.Get("code_verifier"), RefreshToken: form.Get("refresh_token"), ClientID: clientID, ClientSecret: secret,
		})
	}
	if err != nil {
		a.oauthFail(w, r, err)
		return
	}
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, out)
}

func (a *app) oauthRevoke(w http.ResponseWriter, r *http.Request) {
	form, clientID, secret, err := oauthForm(w, r)
	if err == nil {
		err = a.d.Auth.RevokeOAuth(r.Context(), form.Get("token"), clientID, secret)
	}
	if err != nil {
		a.oauthFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// resourcesOK checks the resource indicators (RFC 8707) of a request: if
// given, each must be this server's MCP endpoint, at the public address or
// a workspace's.
func (a *app) resourcesOK(list []string) bool {
	return !slices.ContainsFunc(list, func(s string) bool {
		if s == "" {
			return false
		}
		u, err := url.Parse(s)
		if err != nil || !strings.EqualFold(u.Scheme, a.d.PublicURL.Scheme) || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return true
		}
		if p := strings.TrimSuffix(u.Path, "/"); p != "" && p != mcp.Path {
			return true
		}
		return !strings.EqualFold(u.Host, a.d.PublicURL.Host) && (a.d.Tenants == nil || !a.d.Tenants.IsWorkspaceHost(u.Host))
	})
}

// The approval page's API. The page works with any account signed in on the
// browser: on a hosted install most are used at their workspace's address,
// not at the public one the page is on.

type oauthAccount struct {
	UserID      uuid.UUID      `json:"user_id"`
	Email       string         `json:"email"`
	DisplayName string         `json:"display_name"`
	Workspace   string         `json:"workspace"`
	Mailboxes   []oauthMailbox `json:"mailboxes"`
}

type oauthMailbox struct {
	ID      uuid.UUID `json:"id"`
	Address string    `json:"address"`
}

type oauthRequestView struct {
	// Name is what the app calls itself; nobody has checked it.
	Name string `json:"name"`
	// ReturnTo is the site or app the user is sent back to.
	ReturnTo string `json:"return_to"`
	// Scopes are the ones asked for that exist here.
	Scopes   []string       `json:"scopes"`
	Accounts []oauthAccount `json:"accounts"`
}

type oauthDecision struct {
	auth.OAuthRequest
	UserID    uuid.UUID   `json:"user_id"`
	Deny      bool        `json:"deny"`
	Mail      string      `json:"mail"`
	Calendar  string      `json:"calendar"`
	Mailboxes []uuid.UUID `json:"mailboxes"`
}

type oauthRedirect struct {
	URL string `json:"url"`
}

// oauthIdentities are the accounts signed in on the browser, the one in
// use at this address first.
func (a *app) oauthIdentities(w http.ResponseWriter, r *http.Request) []*auth.Identity {
	var out []*auth.Identity
	if id, err := a.identify(r); err == nil {
		out = append(out, id)
	}
	for _, acc := range a.accounts(r.Context(), w, r) {
		if !slices.ContainsFunc(out, func(id *auth.Identity) bool { return id.UserID == acc.id.UserID }) {
			out = append(out, acc.id)
		}
	}
	return out
}

func (a *app) oauthRoutes() []Route {
	au := a.d.Auth
	check := func(r *http.Request, in auth.OAuthRequest) (auth.OAuthClient, error) {
		if !a.resourcesOK([]string{in.Resource}) {
			return auth.OAuthClient{}, apperr.Invalid("invalid_oauth_request", "The app asked for access to another server.")
		}
		return au.CheckOAuthRequest(r.Context(), in)
	}
	return []Route{
		{Method: "POST", Path: "/oauth/request", Summary: "What an app asks for at the approval page (OAuth), and the signed-in accounts that can approve it", Access: Public, Request: auth.OAuthRequest{}, Response: oauthRequestView{},
			Handle: func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in auth.OAuthRequest
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				c, err := check(r, in)
				if err != nil {
					return nil, err
				}
				out := oauthRequestView{Name: c.Name, ReturnTo: returnTo(in.RedirectURI), Scopes: []string{}, Accounts: []oauthAccount{}}
				for _, sc := range strings.Fields(in.Scope) {
					if slices.Contains(auth.OAuthScopes, sc) && !slices.Contains(out.Scopes, sc) {
						out.Scopes = append(out.Scopes, sc)
					}
				}
				for _, id := range a.oauthIdentities(w, r) {
					acc := oauthAccount{UserID: id.UserID, Email: id.Email, DisplayName: id.DisplayName, Workspace: id.TenantName, Mailboxes: []oauthMailbox{}}
					rows, err := au.Mailboxes(r.Context(), id)
					if err != nil {
						return nil, err
					}
					for _, m := range rows {
						acc.Mailboxes = append(acc.Mailboxes, oauthMailbox{ID: m.ID, Address: m.Address})
					}
					out.Accounts = append(out.Accounts, acc)
				}
				return out, nil
			}},
		{Method: "POST", Path: "/oauth/decide", Summary: "Approve or refuse an app; answers where to send the browser", Access: Public, Request: oauthDecision{}, Response: oauthRedirect{},
			Handle: func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in oauthDecision
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				if _, err := check(r, in.OAuthRequest); err != nil {
					return nil, err
				}
				if in.Deny {
					return oauthRedirect{URL: a.oauthReturn(in.OAuthRequest, "error", "access_denied")}, nil
				}
				ids := a.oauthIdentities(w, r)
				i := slices.IndexFunc(ids, func(id *auth.Identity) bool { return id.UserID == in.UserID })
				if i < 0 {
					return nil, apperr.ErrUnauthorized
				}
				scopes := []string{in.Mail, in.Calendar}
				for _, mb := range in.Mailboxes {
					scopes = append(scopes, auth.MailboxScopePrefix+mb.String())
				}
				code, err := au.ApproveOAuth(r.Context(), ids[i], in.OAuthRequest, scopes, a.meta(r))
				if err != nil {
					return nil, err
				}
				return oauthRedirect{URL: a.oauthReturn(in.OAuthRequest, "code", code)}, nil
			}},
		{Method: "GET", Path: "/account/apps", Summary: "List the apps you let in by signing in (OAuth)", Access: Authenticated, Response: []auth.CredentialInfo{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return au.ListCredentials(r.Context(), id, auth.KindOAuth)
			}},
		{Method: "DELETE", Path: "/account/apps/{id}", Summary: "End an app's access", Access: Authenticated,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				credID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, au.DeleteCredential(r.Context(), id, auth.KindOAuth, credID, a.meta(r))
			}},
	}
}

// oauthReturn is the app's address with the outcome added.
func (a *app) oauthReturn(in auth.OAuthRequest, key, value string) string {
	u, err := url.Parse(in.RedirectURI)
	if err != nil { // checked already
		return "/"
	}
	q := url.Values{key: {value}, "iss": {a.issuer()}}
	if in.State != "" {
		q.Set("state", in.State)
	}
	// What the app registered stays as it wrote it.
	if u.RawQuery != "" {
		u.RawQuery += "&"
	}
	u.RawQuery += q.Encode()
	return u.String()
}

// returnTo names where an address leads, for people: the site, or the
// scheme of an app.
func returnTo(redirectURI string) string {
	u, err := url.Parse(redirectURI)
	if err != nil {
		return ""
	}
	if u.Scheme == "https" || u.Scheme == "http" {
		return u.Host
	}
	return u.Scheme + "://"
}
