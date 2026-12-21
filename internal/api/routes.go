package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/domain"
	"github.com/mailsail-app/mailsail/internal/mail/directory"
	"github.com/mailsail-app/mailsail/internal/mail/importer"
	"github.com/mailsail-app/mailsail/internal/mail/labels"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
	"github.com/mailsail-app/mailsail/internal/mail/reader"
	"github.com/mailsail-app/mailsail/internal/mail/relay"
	"github.com/mailsail-app/mailsail/internal/mail/rules"
	"github.com/mailsail-app/mailsail/internal/mail/subscriptions"
	"github.com/mailsail-app/mailsail/internal/policy"
	"github.com/mailsail-app/mailsail/internal/tenant"
)

// Access is who may call a route.
type Access string

// Access levels.
const (
	Public        Access = "public"        // no session needed
	Authenticated Access = "authenticated" // any signed-in user
	Admin         Access = "admin"         // owners and admins only
)

// Route is one REST endpoint. The route list is the single source for the
// router, the OpenAPI document and the access-control tests.
type Route struct {
	Method  string
	Path    string // relative to /api/v1
	Summary string
	Access  Access
	// Request and Response are zero values of the JSON bodies, for the
	// OpenAPI document; nil means no body.
	Request  any
	Response any
	// MaxBody overrides the default request body limit (1 MiB).
	MaxBody int64
	// WhileReadOnly lets a route that changes data run while the workspace
	// is read-only (exporting, deleting the workspace). Reads, signing in
	// and out, and the caller's own account security always may.
	WhileReadOnly bool
	Handle        func(w http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error)
}

// app holds the dependencies the handlers use.
type app struct {
	d Deps
}

// handler adapts a Route to net/http, enforcing its access level.
func (a *app) handler(rt Route) http.HandlerFunc {
	limit := int64(maxBodyBytes)
	if rt.MaxBody > 0 {
		limit = rt.MaxBody
	}
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		var id *auth.Identity
		if rt.Access != Public {
			var err error
			identify := a.identify
			if rt.Access == Device {
				identify = a.identifyDevice
			}
			if id, err = identify(r); err != nil {
				a.writeError(w, r, err)
				return
			}
			if rt.Access == Admin && !id.IsAdmin() {
				a.writeError(w, r, apperr.ErrForbidden)
				return
			}
			if id.WorkspaceReadOnly && !allowedWhileReadOnly(rt) {
				a.writeError(w, r, auth.ErrWorkspaceReadOnly)
				return
			}
			if a.d.Policy != nil && !allowedWithoutSecondFactor(rt) {
				if err := a.d.Policy.SecondFactor(r.Context(), id); err != nil {
					a.writeError(w, r, err)
					return
				}
			}
		}
		res, err := rt.Handle(w, r, id)
		if err != nil {
			a.writeError(w, r, err)
			return
		}
		if _, ok := res.(responded); ok {
			return
		}
		if res == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

// allowedWithoutSecondFactor reports whether rt may run for someone who
// must still set up two-step sign-in: signing in and out, setting it up, and
// reading (not changing) their account's settings.
func allowedWithoutSecondFactor(rt Route) bool {
	switch {
	case strings.HasPrefix(rt.Path, "/auth/"), strings.HasPrefix(rt.Path, "/account/totp/"),
		strings.HasPrefix(rt.Path, "/account/passkeys"), rt.Path == "/account/password",
		rt.Method == http.MethodGet && strings.HasPrefix(rt.Path, "/account/"):
		return true
	}
	return rt.Access == Device && rt.Method == http.MethodDelete && rt.Path == "/device"
}

// allowedWhileReadOnly reports whether rt may run in a read-only workspace.
func allowedWhileReadOnly(rt Route) bool {
	switch {
	case rt.Method == http.MethodGet || rt.Method == http.MethodHead || rt.WhileReadOnly:
		return true
	case strings.HasPrefix(rt.Path, "/auth/") || strings.HasPrefix(rt.Path, "/account/"):
		return true
	}
	return rt.Access == Device // sign-out and push registration of phones
}

// Request and response bodies.
type (
	userView struct {
		ID          uuid.UUID `json:"id"`
		Email       string    `json:"email"`
		DisplayName string    `json:"display_name"`
		Role        string    `json:"role"`
		TOTPEnabled bool      `json:"totp_enabled"`
	}
	workspaceView struct {
		Name string `json:"name"`
		// ReadOnly is true while the workspace can be read and exported
		// but not changed.
		ReadOnly bool `json:"read_only"`
		// Hosted is true on a multi-tenant SaaS install, where outbound
		// sending is managed centrally by the platform.
		Hosted bool `json:"hosted,omitempty"`
	}
	sessionView struct {
		// SetupRequired is true on a fresh install: the client must show
		// the install wizard and nothing else.
		SetupRequired     bool           `json:"setup_required"`
		User              *userView      `json:"user"`
		Workspace         *workspaceView `json:"workspace"`
		PasswordMinLength int            `json:"password_min_length"`
		Host              string         `json:"host"`
		// HostWorkspace names the workspace whose web address this is
		// (acme.mailsail.app on a hosted install), for the sign-in page.
		HostWorkspace string `json:"host_workspace,omitempty"`
		// Passkeys is false where passkeys cannot work: they belong to the
		// server's public address, not a workspace's own.
		Passkeys bool `json:"passkeys"`
		// SignupURL is where new workspaces are created on a hosted install
		// (https://<hosted domain>/signup); empty otherwise.
		SignupURL string `json:"signup_url,omitempty"`
		// TwoFactorRequired is true while the workspace requires two-step
		// sign-in and the user has not set it up: until they do, the API
		// answers two_factor_required to everything but setting it up.
		TwoFactorRequired bool `json:"two_factor_required,omitempty"`
	}
	loginRequest struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		TOTPCode string `json:"totp_code,omitempty"`
	}
	changePasswordRequest struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	totpBeginResponse struct {
		Secret     string `json:"secret"`
		OTPAuthURL string `json:"otpauth_url"`
	}
	codeRequest struct {
		Code string `json:"code"`
	}
	passwordRequest struct {
		Password string `json:"password"`
	}
	nameRequest struct {
		Name string `json:"name"`
	}
	passkeyFinishRequest struct {
		Name string `json:"name,omitempty"`
		// Credential is the PublicKeyCredential from the browser, as JSON.
		Credential json.RawMessage `json:"credential"`
	}
	appPasswordCreated struct {
		auth.CredentialInfo
		// Secret is shown exactly once; it cannot be retrieved later.
		Secret string `json:"secret"`
	}
	nameBody struct {
		Name string `json:"name"`
	}
	apiKeyRequest struct {
		Name string `json:"name"`
		// Scope is what the key may do with mail: "mail" (read, draft and
		// send), "mail:draft" (read and draft), "mail:read", or empty for
		// none.
		Scope string `json:"scope"`
		// Calendar is "calendar" (read and add events), "calendar:read",
		// or empty for none. Calendar scopes are for the MCP endpoint.
		Calendar string `json:"calendar,omitempty"`
		// Mailboxes limits the key to these mailboxes; empty for all the
		// caller's mailboxes.
		Mailboxes []uuid.UUID `json:"mailboxes,omitempty"`
	}
	ruleOrder struct {
		IDs []uuid.UUID `json:"ids"`
	}
	permissionRequest struct {
		Permission string `json:"permission"`
	}
)

func (a *app) session(r *http.Request, id *auth.Identity) (*sessionView, error) {
	needs, err := a.d.Tenants.NeedsSetup(r.Context())
	if err != nil {
		return nil, err
	}
	v := &sessionView{SetupRequired: needs, PasswordMinLength: auth.MinPasswordLength, Host: a.d.PublicURL.Host, Passkeys: true}
	if hd := a.d.Tenants.HostedDomain(); hd != "" {
		v.SignupURL = "https://" + hd + "/signup"
	}
	if r.Host != a.d.PublicURL.Host && a.d.Tenants.IsWorkspaceHost(r.Host) {
		name, ok, err := a.d.Tenants.HostWorkspace(r.Context(), r.Host)
		if err != nil {
			return nil, err
		}
		if ok {
			v.Host, v.HostWorkspace, v.Passkeys = r.Host, name, false
		}
	}
	if id != nil {
		v.User = &userView{ID: id.UserID, Email: id.Email, DisplayName: id.DisplayName, Role: id.Role, TOTPEnabled: id.TOTPEnabled}
		v.Workspace = &workspaceView{Name: id.TenantName, ReadOnly: id.WorkspaceReadOnly, Hosted: a.d.Tenants.IsHosted()}
		if a.d.Policy != nil {
			err := a.d.Policy.SecondFactor(r.Context(), id)
			if errors.Is(err, policy.ErrSecondFactor) {
				v.TwoFactorRequired = true
			} else if err != nil {
				return nil, err
			}
		}
	}
	return v, nil
}

// signedIn sets the session cookie and returns the new session's view.
func (a *app) signedIn(w http.ResponseWriter, r *http.Request, token string) (any, error) {
	id, err := a.d.Auth.Authenticate(r.Context(), token)
	if err != nil {
		return nil, err
	}
	a.setSessionCookie(w, token)
	a.rememberAccount(w, r, token)
	return a.session(r, id)
}

func (a *app) routes() []Route {
	list := append(a.coreRoutes(), a.deviceRoutes()...)
	list = append(list, a.mailAppRoutes()...)
	if a.d.Calendars != nil && a.d.Contacts != nil {
		list = append(list, a.calendarRoutes()...)
		list = append(list, a.eventRoutes()...)
		list = append(list, a.roomRoutes()...)
	}
	if a.d.Scheduler != nil && a.d.Blocklist != nil {
		list = append(list, a.schedulingRoutes()...)
	}
	if a.d.Drive != nil {
		list = append(list, a.driveRoutes()...)
	}
	if a.d.Exports != nil {
		list = append(list, a.workspaceRoutes()...)
	}
	if a.d.Recovery != nil {
		list = append(list, a.recoveryRoutes()...)
	}
	if a.d.AI != nil {
		list = append(list, a.aiRoutes()...)
	}
	if a.d.MCP != nil {
		list = append(list, a.oauthRoutes()...)
	}
	if a.d.Booking != nil {
		list = append(list, a.bookingRoutes()...)
	}
	if a.d.Webhooks != nil {
		list = append(list, a.webhookRoutes()...)
	}
	if a.d.Templates != nil {
		list = append(list, a.templateRoutes()...)
	}
	if a.d.Backups != nil {
		list = append(list, a.backupRoutes()...)
	}
	if a.d.Push != nil {
		list = append(list, a.webPushRoutes()...)
	}
	if a.d.Directory != nil {
		list = append(list, a.groupRoutes()...)
	}
	if a.d.SSO != nil {
		list = append(list, a.ssoRoutes()...)
	}
	if a.d.Vault != nil {
		list = append(list, a.vaultRoutes()...)
	}
	if a.d.Policy != nil {
		list = append(list, a.policyRoutes()...)
	}
	return list
}

func (a *app) coreRoutes() []Route {
	au, tn, dm, dir := a.d.Auth, a.d.Tenants, a.d.Domains, a.d.Directory
	return []Route{
		// Session and first-run setup.
		{Method: "GET", Path: "/session", Summary: "Current session, or whether setup is required", Access: Public, Response: sessionView{},
			Handle: func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				id, _ := a.identify(r) // signed out is a valid answer here
				if id != nil {
					c, _ := r.Cookie(sessionCookie)
					a.keepAccount(w, r, c.Value)
				}
				if id == nil {
					// A workspace's own address uses the account signed in to it.
					id = a.adoptAccount(w, r)
				}
				return a.session(r, id)
			}},
		{Method: "POST", Path: "/setup", Summary: "Create the workspace and its owner (fresh install only)", Access: Public, Request: tenant.SetupInput{}, Response: sessionView{},
			Handle: func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in tenant.SetupInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				if err := tn.Setup(r.Context(), in, a.meta(r)); err != nil {
					return nil, err
				}
				token, err := au.Login(r.Context(), in.Email, in.Password, "", a.meta(r))
				if err != nil {
					return nil, err
				}
				return a.signedIn(w, r, token)
			}},

		// Sign-in.
		{Method: "POST", Path: "/auth/login", Summary: "Sign in with email, password and (if enabled) a TOTP code", Access: Public, Request: loginRequest{}, Response: sessionView{},
			Handle: func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in loginRequest
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				token, err := au.Login(r.Context(), in.Email, in.Password, in.TOTPCode, a.meta(r))
				if err != nil {
					return nil, err
				}
				return a.signedIn(w, r, token)
			}},
		{Method: "POST", Path: "/auth/passkey/begin", Summary: "Start a passkey sign-in", Access: Public, Response: map[string]any{},
			Handle: func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				options, state, err := au.BeginPasskeyLogin(r.Context())
				if err != nil {
					return nil, err
				}
				a.setCeremonyCookie(w, state)
				return options, nil
			}},
		{Method: "POST", Path: "/auth/passkey/finish", Summary: "Finish a passkey sign-in", Access: Public, Request: passkeyFinishRequest{}, Response: sessionView{},
			Handle: func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in passkeyFinishRequest
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				state, err := a.takeCeremonyCookie(w, r)
				if err != nil {
					return nil, err
				}
				token, err := au.FinishPasskeyLogin(r.Context(), state, in.Credential, a.meta(r))
				if err != nil {
					return nil, err
				}
				return a.signedIn(w, r, token)
			}},
		{Method: "POST", Path: "/auth/logout", Summary: "Sign out the account in use; the browser's other accounts stay signed in", Access: Authenticated,
			Handle: func(w http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				if c, err := r.Cookie(sessionCookie); err == nil {
					a.forgetAccount(w, r, c.Value)
				}
				a.clearCookie(w, sessionCookie, "/")
				return nil, au.Logout(r.Context(), id)
			}},
		{Method: "POST", Path: "/auth/logout-all", Summary: "Sign out every account signed in on this browser", Access: Public,
			Handle: func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				return nil, a.signOutAll(w, r)
			}},
		{Method: "GET", Path: "/auth/accounts", Summary: "The accounts signed in on this browser, which it can switch between", Access: Public, Response: []signedInAccount{},
			Handle: func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				return a.listAccounts(w, r)
			}},
		{Method: "POST", Path: "/auth/switch", Summary: "Use another account signed in on this browser; answers where to go", Access: Public, Request: switchRequest{}, Response: switchResponse{},
			Handle: func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in switchRequest
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return a.switchAccount(w, r, in.UserID)
			}},

		// The signed-in user's own security settings.
		{Method: "POST", Path: "/account/password", Summary: "Change password; revokes app passwords, device keys and other sessions", Access: Authenticated, Request: changePasswordRequest{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in changePasswordRequest
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return nil, au.ChangePassword(r.Context(), id, in.CurrentPassword, in.NewPassword, a.meta(r))
			}},
		{Method: "POST", Path: "/account/totp/begin", Summary: "Generate a TOTP secret to scan", Access: Authenticated, Response: totpBeginResponse{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				secret, url, err := au.BeginTOTP(r.Context(), id)
				if err != nil {
					return nil, err
				}
				return totpBeginResponse{Secret: secret, OTPAuthURL: url}, nil
			}},
		{Method: "POST", Path: "/account/totp/confirm", Summary: "Turn on two-step sign-in with a first code", Access: Authenticated, Request: codeRequest{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in codeRequest
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return nil, au.ConfirmTOTP(r.Context(), id, in.Code, a.meta(r))
			}},
		{Method: "POST", Path: "/account/totp/disable", Summary: "Turn off two-step sign-in", Access: Authenticated, Request: passwordRequest{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in passwordRequest
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return nil, au.DisableTOTP(r.Context(), id, in.Password, a.meta(r))
			}},
		{Method: "GET", Path: "/account/passkeys", Summary: "List your passkeys", Access: Authenticated, Response: []auth.CredentialInfo{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return au.ListCredentials(r.Context(), id, auth.KindPasskey)
			}},
		{Method: "POST", Path: "/account/passkeys/begin", Summary: "Start adding a passkey", Access: Authenticated, Response: map[string]any{},
			Handle: func(w http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				options, state, err := au.BeginPasskeyRegistration(r.Context(), id)
				if err != nil {
					return nil, err
				}
				a.setCeremonyCookie(w, state)
				return options, nil
			}},
		{Method: "POST", Path: "/account/passkeys/finish", Summary: "Finish adding a passkey", Access: Authenticated, Request: passkeyFinishRequest{}, Response: auth.CredentialInfo{},
			Handle: func(w http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in passkeyFinishRequest
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				state, err := a.takeCeremonyCookie(w, r)
				if err != nil {
					return nil, err
				}
				return au.FinishPasskeyRegistration(r.Context(), id, state, in.Name, in.Credential, a.meta(r))
			}},
		{Method: "DELETE", Path: "/account/passkeys/{id}", Summary: "Remove a passkey", Access: Authenticated,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				credID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, au.DeleteCredential(r.Context(), id, auth.KindPasskey, credID, a.meta(r))
			}},
		{Method: "GET", Path: "/account/app-passwords", Summary: "List your app passwords", Access: Authenticated, Response: []auth.CredentialInfo{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return au.ListCredentials(r.Context(), id, auth.KindAppPassword)
			}},
		{Method: "POST", Path: "/account/app-passwords", Summary: "Create an app password; the secret is returned once", Access: Authenticated, Request: nameRequest{}, Response: appPasswordCreated{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in nameRequest
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				secret, info, err := au.CreateAppPassword(r.Context(), id, in.Name, a.meta(r))
				if err != nil {
					return nil, err
				}
				return appPasswordCreated{CredentialInfo: info, Secret: secret}, nil
			}},
		{Method: "DELETE", Path: "/account/app-passwords/{id}", Summary: "Revoke an app password", Access: Authenticated,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				credID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, au.DeleteCredential(r.Context(), id, auth.KindAppPassword, credID, a.meta(r))
			}},

		{Method: "GET", Path: "/account/api-keys", Summary: "List your API keys", Access: Authenticated, Response: []auth.CredentialInfo{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return au.ListCredentials(r.Context(), id, auth.KindAPIKey)
			}},
		{Method: "POST", Path: "/account/api-keys", Summary: "Create an API key for JMAP and MCP clients (Authorization: Bearer); the key is returned once", Access: Authenticated, Request: apiKeyRequest{}, Response: appPasswordCreated{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in apiKeyRequest
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				scopes := []string{in.Scope, in.Calendar}
				for _, mb := range in.Mailboxes {
					scopes = append(scopes, auth.MailboxScopePrefix+mb.String())
				}
				secret, info, err := au.CreateAPIKey(r.Context(), id, in.Name, scopes, a.meta(r))
				if err != nil {
					return nil, err
				}
				return appPasswordCreated{CredentialInfo: info, Secret: secret}, nil
			}},
		{Method: "DELETE", Path: "/account/api-keys/{id}", Summary: "Revoke an API key", Access: Authenticated,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				credID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, au.DeleteCredential(r.Context(), id, auth.KindAPIKey, credID, a.meta(r))
			}},
		{Method: "GET", Path: "/account/preferences", Summary: "Your personal settings", Access: Authenticated, Response: auth.Preferences{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return au.GetPreferences(r.Context(), id)
			}},
		{Method: "PUT", Path: "/account/preferences", Summary: "Change your personal settings", Access: Authenticated, Request: auth.Preferences{}, Response: auth.Preferences{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in auth.Preferences
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return au.SetPreferences(r.Context(), id, in)
			}},

		// Admin: members.
		{Method: "GET", Path: "/admin/members", Summary: "List members", Access: Admin, Response: []tenant.Member{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return tn.ListMembers(r.Context(), id)
			}},
		{Method: "POST", Path: "/admin/members", Summary: "Add a member", Access: Admin, Request: tenant.CreateMemberInput{}, Response: tenant.Member{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in tenant.CreateMemberInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return tn.CreateMember(r.Context(), id, in, a.meta(r))
			}},
		{Method: "PATCH", Path: "/admin/members/{id}", Summary: "Change a member's name, sign-in email, role or status; changing your own email takes your password", Access: Admin, Request: tenant.UpdateMemberInput{}, Response: tenant.Member{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				userID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in tenant.UpdateMemberInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return tn.UpdateMember(r.Context(), id, userID, in, a.meta(r))
			}},
		{Method: "DELETE", Path: "/admin/members/{id}", Summary: "Delete a member", Access: Admin,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				userID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, tn.DeleteMember(r.Context(), id, userID, a.meta(r))
			}},

		// Admin: domains.
		{Method: "GET", Path: "/admin/domains", Summary: "List domains with their DNS record status", Access: Admin, Response: []domain.View{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return dm.List(r.Context(), id)
			}},
		{Method: "POST", Path: "/admin/domains", Summary: "Add a domain", Access: Admin, Request: nameBody{}, Response: domain.View{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in nameBody
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return dm.Add(r.Context(), id, in.Name, a.meta(r))
			}},
		{Method: "GET", Path: "/admin/domains/{id}", Summary: "Get a domain", Access: Admin, Response: domain.View{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				domainID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return dm.Get(r.Context(), id, domainID)
			}},
		{Method: "POST", Path: "/admin/domains/{id}/check", Summary: "Check a domain's DNS records now", Access: Admin, Response: domain.View{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				domainID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return dm.CheckNow(r.Context(), id, domainID)
			}},
		{Method: "POST", Path: "/admin/domains/{id}/cloudflare", Summary: "Start adding a domain's DNS records on Cloudflare: returns the address where the admin lets Mailsail edit DNS, after which the records are added and the admin comes back to the domain's page. With replace, records of the same kind with other values (another provider's MX or SPF) are removed for Mailsail's", Access: Admin, Request: cloudflareStartRequest{}, Response: cloudflareStart{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				domainID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in cloudflareStartRequest
				if r.ContentLength != 0 { // the body is optional
					if err := decode(r, &in); err != nil {
						return nil, err
					}
				}
				u, err := dm.CloudflareStart(r.Context(), id, domainID, a.pageURL(r, "/admin/domains/"+domainID.String()), in.Replace)
				return cloudflareStart{URL: u}, err
			}},
		{Method: "GET", Path: "/admin/domains/{id}/reports", Summary: "Summarize the DMARC aggregate and SMTP TLS reports received for a domain over the last days (?days=, 30 by default)", Access: Admin, Response: domain.ReportsView{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				domainID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				days, _ := strconv.Atoi(r.URL.Query().Get("days"))
				return dm.Reports(r.Context(), id, domainID, days)
			}},
		{Method: "PUT", Path: "/admin/domains/{id}/alias-of", Summary: "Make the domain an alias of another of the workspace's domains (domain_id), or a domain of its own again (null)", Access: Admin, Request: aliasOfBody{}, Response: domain.View{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				domainID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in aliasOfBody
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return dm.SetAliasOf(r.Context(), id, domainID, in.DomainID, a.meta(r))
			}},
		{Method: "PUT", Path: "/admin/domains/{id}/mta-sts", Summary: "Set the mode of the domain's MTA-STS policy: testing, enforce or none", Access: Admin, Request: mtaSTSModeBody{}, Response: domain.View{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				domainID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in mtaSTSModeBody
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return dm.SetMTASTSMode(r.Context(), id, domainID, in.Mode, a.meta(r))
			}},
		{Method: "DELETE", Path: "/admin/domains/{id}", Summary: "Delete a domain", Access: Admin,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				domainID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, dm.Delete(r.Context(), id, domainID, a.meta(r))
			}},

		// Admin: mailboxes and aliases.
		{Method: "GET", Path: "/admin/mailboxes", Summary: "List mailboxes with members and aliases", Access: Admin, Response: []directory.MailboxView{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return dir.List(r.Context(), id)
			}},
		{Method: "POST", Path: "/admin/mailboxes", Summary: "Create a mailbox", Access: Admin, Request: directory.CreateMailboxInput{}, Response: directory.MailboxView{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in directory.CreateMailboxInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return dir.CreateMailbox(r.Context(), id, in, a.meta(r))
			}},
		{Method: "PATCH", Path: "/admin/mailboxes/{id}", Summary: "Change a mailbox's name or quota", Access: Admin, Request: directory.UpdateMailboxInput{}, Response: directory.MailboxView{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mailboxID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in directory.UpdateMailboxInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return dir.UpdateMailbox(r.Context(), id, mailboxID, in, a.meta(r))
			}},
		{Method: "DELETE", Path: "/admin/mailboxes/{id}", Summary: "Delete a mailbox", Access: Admin,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mailboxID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, dir.DeleteMailbox(r.Context(), id, mailboxID, a.meta(r))
			}},
		{Method: "PUT", Path: "/admin/mailboxes/{id}/members/{user_id}", Summary: "Grant or change a user's access to a mailbox", Access: Admin, Request: permissionRequest{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mailboxID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				userID, err := pathID(r, "user_id")
				if err != nil {
					return nil, err
				}
				var in permissionRequest
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return nil, dir.SetMember(r.Context(), id, mailboxID, userID, in.Permission, a.meta(r))
			}},
		{Method: "DELETE", Path: "/admin/mailboxes/{id}/members/{user_id}", Summary: "Revoke a user's access to a mailbox", Access: Admin,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mailboxID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				userID, err := pathID(r, "user_id")
				if err != nil {
					return nil, err
				}
				return nil, dir.RemoveMember(r.Context(), id, mailboxID, userID, a.meta(r))
			}},
		{Method: "POST", Path: "/admin/aliases", Summary: "Create an alias or catch-all", Access: Admin, Request: directory.CreateAliasInput{}, Response: directory.AliasView{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in directory.CreateAliasInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return dir.CreateAlias(r.Context(), id, in, a.meta(r))
			}},
		{Method: "DELETE", Path: "/admin/aliases/{id}", Summary: "Delete an alias", Access: Admin,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				aliasID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, dir.DeleteAlias(r.Context(), id, aliasID, a.meta(r))
			}},

		// Admin: audit log.
		{Method: "GET", Path: "/admin/audit-logs", Summary: "List audit log entries, newest first (query: before, limit)", Access: Admin, Response: []tenant.AuditEntry{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var before *uuid.UUID
				if s := r.URL.Query().Get("before"); s != "" {
					b, err := uuid.Parse(s)
					if err != nil {
						return nil, apperr.Invalid("invalid_cursor", "Invalid 'before' value.")
					}
					before = &b
				}
				limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
				return tn.ListAuditLogs(r.Context(), id, before, limit)
			}},

		// Admin: relays (third-party services that receive and send mail).
		// On a hosted (SaaS) install, outbound mail uses the platform's unified relay.
		{Method: "GET", Path: "/admin/relays", Summary: "List relays and their webhook URLs", Access: Admin, Response: []relay.View{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				if tn.IsHosted() {
					return nil, apperr.ErrNotFound
				}
				return a.d.Relays.List(r.Context(), id)
			}},
		{Method: "POST", Path: "/admin/relays", Summary: "Add a relay (SMTP, Amazon SES, Resend or Postmark). Its settings are tested first; nothing is saved if the relay refuses them", Access: Admin, Request: relay.CreateInput{}, Response: relay.View{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				if tn.IsHosted() {
					return nil, apperr.ErrNotFound
				}
				var in relay.CreateInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return a.d.Relays.Create(r.Context(), id, in, a.meta(r))
			}},
		{Method: "DELETE", Path: "/admin/relays/{id}", Summary: "Delete a relay", Access: Admin,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				if tn.IsHosted() {
					return nil, apperr.ErrNotFound
				}
				relayID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, a.d.Relays.Delete(r.Context(), id, relayID, a.meta(r))
			}},
		{Method: "POST", Path: "/admin/relays/{id}/default", Summary: "Send the workspace's mail through this relay", Access: Admin, Response: relay.View{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				if tn.IsHosted() {
					return nil, apperr.ErrNotFound
				}
				relayID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return a.d.Relays.SetDefault(r.Context(), id, relayID, a.meta(r))
			}},

		{Method: "GET", Path: "/admin/workspace", Summary: "The workspace's plan, limits and usage", Access: Admin, Response: tenant.Workspace{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return tn.Workspace(r.Context(), id)
			}},
		// Admin: sending limits and the suppression list.
		{Method: "GET", Path: "/admin/sending", Summary: "Daily sending limit and today's use", Access: Admin, Response: outbound.SendingSettings{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return a.d.Sender.Settings(r.Context(), id)
			}},
		{Method: "PUT", Path: "/admin/sending", Summary: "Change the daily sending limit (null: installation default)", Access: Admin, Request: outbound.SettingsInput{}, Response: outbound.SendingSettings{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in outbound.SettingsInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return a.d.Sender.UpdateSettings(r.Context(), id, in, a.meta(r))
			}},
		{Method: "GET", Path: "/admin/suppressions", Summary: "Addresses the workspace does not send to (?q= filters)", Access: Admin, Response: []outbound.Suppression{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return a.d.Sender.ListSuppressions(r.Context(), id, r.URL.Query().Get("q"))
			}},
		{Method: "POST", Path: "/admin/suppressions", Summary: "Stop sending to an address", Access: Admin, Request: outbound.SuppressionInput{}, Response: outbound.Suppression{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in outbound.SuppressionInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return a.d.Sender.AddSuppression(r.Context(), id, in, a.meta(r))
			}},
		{Method: "DELETE", Path: "/admin/suppressions/{address}", Summary: "Send to an address again", Access: Admin,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return nil, a.d.Sender.RemoveSuppression(r.Context(), id, chi.URLParam(r, "address"), a.meta(r))
			}},

		// Mail (read-only until JMAP).
		{Method: "GET", Path: "/mail/mailboxes", Summary: "Mailboxes you can read, with folders and counts", Access: Authenticated, Response: []reader.MailboxView{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return a.d.Reader.Mailboxes(r.Context(), id)
			}},
		{Method: "GET", Path: "/mail/mailboxes/{id}/messages", Summary: "List a folder's messages newest first, or search the mailbox (query: folder, q, limit, cursor)", Access: Authenticated, Response: reader.Page{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mailboxID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				qs := r.URL.Query()
				limit, _ := strconv.Atoi(qs.Get("limit"))
				return a.d.Reader.List(r.Context(), id, mailboxID, reader.ListInput{
					Folder: qs.Get("folder"), Query: qs.Get("q"), Limit: limit, Cursor: qs.Get("cursor"),
				})
			}},
		{Method: "GET", Path: "/mail/messages/{id}", Summary: "Read a message (plain-text body, attachments list)", Access: Authenticated, Response: reader.Message{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				messageID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return a.d.Reader.Get(r.Context(), id, messageID)
			}},
		{Method: "GET", Path: "/mail/mailboxes/{id}/rules", Summary: "A mailbox's incoming-mail rules, in order", Access: Authenticated, Response: []rules.Rule{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return a.d.Rules.List(r.Context(), id, mb)
			}},
		{Method: "POST", Path: "/mail/mailboxes/{id}/rules", Summary: "Add a rule at the end", Access: Authenticated, Request: rules.Input{}, Response: rules.Rule{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in rules.Input
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return a.d.Rules.Create(r.Context(), id, mb, in)
			}},
		{Method: "PUT", Path: "/mail/mailboxes/{id}/rules/{rule}", Summary: "Change a rule", Access: Authenticated, Request: rules.Input{}, Response: rules.Rule{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				rid, err := pathID(r, "rule")
				if err != nil {
					return nil, err
				}
				var in rules.Input
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return a.d.Rules.Update(r.Context(), id, mb, rid, in)
			}},
		{Method: "DELETE", Path: "/mail/mailboxes/{id}/rules/{rule}", Summary: "Delete a rule", Access: Authenticated,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				rid, err := pathID(r, "rule")
				if err != nil {
					return nil, err
				}
				return nil, a.d.Rules.Delete(r.Context(), id, mb, rid)
			}},
		{Method: "PUT", Path: "/mail/mailboxes/{id}/rules-order", Summary: "Set the order of a mailbox's rules", Access: Authenticated, Request: ruleOrder{}, Response: []rules.Rule{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in ruleOrder
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return a.d.Rules.Reorder(r.Context(), id, mb, in.IDs)
			}},
		{Method: "GET", Path: "/mail/mailboxes/{id}/rule-events", Summary: "What rules recently forwarded or rejected, newest first", Access: Authenticated, Response: []rules.Event{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return a.d.Rules.Events(r.Context(), id, mb)
			}},
		{Method: "GET", Path: "/mail/mailboxes/{id}/labels", Summary: "A mailbox's labels by name, with how many conversations with each have unread mail", Access: Authenticated, Response: []labels.Label{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return a.d.Labels.List(r.Context(), id, mb)
			}},
		{Method: "POST", Path: "/mail/mailboxes/{id}/labels", Summary: "Add a label. Its keyword, set on messages through JMAP, is derived from its name", Access: Authenticated, Request: labels.Input{}, Response: labels.Label{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in labels.Input
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return a.d.Labels.Create(r.Context(), id, mb, in)
			}},
		{Method: "PUT", Path: "/mail/mailboxes/{id}/labels/{label}", Summary: "Rename or recolour a label; a new name changes its keyword on the mailbox's messages and rules", Access: Authenticated, Request: labels.Input{}, Response: labels.Label{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				lid, err := pathID(r, "label")
				if err != nil {
					return nil, err
				}
				var in labels.Input
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return a.d.Labels.Update(r.Context(), id, mb, lid, in)
			}},
		{Method: "DELETE", Path: "/mail/mailboxes/{id}/labels/{label}", Summary: "Delete a label; its messages keep their folders", Access: Authenticated,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				lid, err := pathID(r, "label")
				if err != nil {
					return nil, err
				}
				return nil, a.d.Labels.Delete(r.Context(), id, mb, lid)
			}},
		{Method: "GET", Path: "/mail/mailboxes/{id}/sorting", Summary: "A mailbox's built-in sorting (Promotions)", Access: Authenticated, Response: subscriptions.Sorting{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return a.d.Subscriptions.GetSorting(r.Context(), id, mb)
			}},
		{Method: "PUT", Path: "/mail/mailboxes/{id}/sorting", Summary: "Turn filing newsletters and promotions in Promotions on or off", Access: Authenticated,
			Request: subscriptions.Sorting{}, Response: subscriptions.Sorting{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in subscriptions.Sorting
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return a.d.Subscriptions.SetSorting(r.Context(), id, mb, in)
			}},
		{Method: "GET", Path: "/mail/mailboxes/{id}/subscriptions", Summary: "Senders whose mail offers a way to unsubscribe, latest first", Access: Authenticated, Response: []subscriptions.Subscription{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return a.d.Subscriptions.List(r.Context(), id, mb)
			}},
		{Method: "POST", Path: "/mail/mailboxes/{id}/subscriptions/{sub}/unsubscribe", Summary: "Unsubscribe: a one-click request, else a mail through the relay, else the sender's page to open. Optionally archive and block the sender",
			Access: Authenticated, Request: subscriptions.UnsubscribeInput{}, Response: subscriptions.Result{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				sub, err := pathID(r, "sub")
				if err != nil {
					return nil, err
				}
				var in subscriptions.UnsubscribeInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return a.d.Subscriptions.Unsubscribe(r.Context(), id, mb, sub, in)
			}},
		{Method: "GET", Path: "/mail/imports", Summary: "Mail imports the caller may see, newest first", Access: Authenticated, Response: []importer.Import{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return a.d.Imports.List(r.Context(), id)
			}},
		{Method: "POST", Path: "/mail/imports/imap", Summary: "Copy all mail from an IMAP server into a mailbox. The server and password are checked first", Access: Authenticated,
			Request: importer.IMAPInput{}, Response: importer.Import{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in importer.IMAPInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return a.d.Imports.StartIMAP(r.Context(), id, in)
			}},
		{Method: "POST", Path: "/mail/imports/mbox", Summary: "Announce an upload to send in parts: one file or several back to back (listed in files) of .mbox, .eml, .ics, .vcf, or .zip such as a Google Takeout archive with mail, calendars, contacts and Drive", Access: Authenticated,
			Request: importer.MboxInput{}, Response: importer.Import{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in importer.MboxInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return a.d.Imports.StartMbox(r.Context(), id, in)
			}},
		{Method: "GET", Path: "/mail/imports/{id}", Summary: "One import and its progress", Access: Authenticated, Response: importer.Import{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				importID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return a.d.Imports.Get(r.Context(), id, importID)
			}},
		{Method: "PUT", Path: "/mail/imports/{id}/parts/{n}", Summary: "Upload part n (from 0) of an upload as application/octet-stream; every part but the last is part_size bytes",
			Access: Authenticated, Response: importer.Import{}, MaxBody: importer.PartSize + 1,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				importID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				n, err := strconv.Atoi(chi.URLParam(r, "n"))
				if err != nil {
					return nil, apperr.ErrNotFound
				}
				return a.d.Imports.UploadPart(r.Context(), id, importID, n, r.Body)
			}},
		{Method: "POST", Path: "/mail/imports/{id}/start", Summary: "Start importing an upload once every part is uploaded", Access: Authenticated, Response: importer.Import{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				importID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return a.d.Imports.Finish(r.Context(), id, importID)
			}},
		{Method: "POST", Path: "/mail/imports/{id}/cancel", Summary: "Stop an import; mail copied so far stays", Access: Authenticated, Response: importer.Import{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				importID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return a.d.Imports.Cancel(r.Context(), id, importID)
			}},
		{Method: "DELETE", Path: "/mail/imports/{id}", Summary: "Remove a finished import from the list", Access: Authenticated,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				importID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, a.d.Imports.Delete(r.Context(), id, importID)
			}},
		{Method: "GET", Path: "/mail/messages/{id}/delivery", Summary: "Sending status of a sent message, per recipient", Access: Authenticated, Response: []outbound.Delivery{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				messageID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return a.d.Sender.DeliveryStatus(r.Context(), id, messageID)
			}},
		{Method: "POST", Path: "/mail/send", Summary: "Send a message through the workspace's relay. Recipients on the suppression list are left out and listed in the answer", Access: Authenticated,
			Request: outbound.SendInput{}, Response: outbound.SendResult{}, MaxBody: 40 << 20,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in outbound.SendInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return a.d.Sender.Send(r.Context(), id, in)
			}},
	}
}

type aliasOfBody struct {
	// DomainID is the domain this one becomes an alias of; null for none.
	DomainID *uuid.UUID `json:"domain_id"`
}
