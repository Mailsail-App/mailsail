package api

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
)

// Several accounts can be signed in on one browser at once, as with
// Google accounts, and the person switches between them. They need have
// nothing to do with each other: each is its own session, often in a
// different workspace.
//
// The session cookie holds the account in use on this address. The
// accounts cookie lists the session tokens of every account signed in on
// the browser. On a hosted install it is set on the hosted domain, so each
// workspace's own address (acme.mailsail.app) sees the same list; opening
// a workspace's address uses the account signed in to that workspace.
const (
	accountsCookie = "mailsail_accounts"
	maxAccounts    = 10
	tokenSep       = "~"
)

// accountsDomain is the domain the accounts cookie is set on: the hosted
// domain when this server's address is under it, so workspaces' addresses
// share it; otherwise none (this address only).
func (a *app) accountsDomain() string {
	if a.d.Tenants == nil {
		return ""
	}
	hd := a.d.Tenants.HostedDomain()
	if h := strings.ToLower(a.d.PublicURL.Hostname()); hd != "" && (h == hd || strings.HasSuffix(h, "."+hd)) {
		return hd
	}
	return ""
}

func (a *app) readAccounts(r *http.Request) []string {
	c, err := r.Cookie(accountsCookie)
	if err != nil || c.Value == "" {
		return nil
	}
	var out []string
	for _, t := range strings.Split(c.Value, tokenSep) {
		if t != "" && !slices.Contains(out, t) && len(out) < maxAccounts {
			out = append(out, t)
		}
	}
	return out
}

func (a *app) writeAccounts(w http.ResponseWriter, tokens []string) {
	ck := &http.Cookie{
		Name: accountsCookie, Path: "/", Domain: a.accountsDomain(), HttpOnly: true,
		Secure: a.secureCookies(), SameSite: http.SameSiteLaxMode,
	}
	if len(tokens) == 0 {
		ck.MaxAge = -1
	} else {
		ck.Value, ck.MaxAge = strings.Join(tokens, tokenSep), int(auth.SessionTTL.Seconds())
	}
	http.SetCookie(w, ck)
}

// rememberAccount puts a new sign-in at the front of the browser's list.
func (a *app) rememberAccount(w http.ResponseWriter, r *http.Request, token string) {
	list := slices.DeleteFunc(a.readAccounts(r), func(t string) bool { return t == token })
	// The account in use until now stays signed in, as the next one.
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != token && !slices.Contains(list, c.Value) {
		if _, err := a.d.Auth.Authenticate(r.Context(), c.Value); err == nil {
			list = append([]string{c.Value}, list...)
		}
	}
	list = append([]string{token}, list...)
	if len(list) > maxAccounts {
		list = list[:maxAccounts]
	}
	a.writeAccounts(w, list)
}

// keepAccount adds the account in use to the list when it is missing, as
// for a sign-in from before accounts were listed.
func (a *app) keepAccount(w http.ResponseWriter, r *http.Request, token string) {
	list := a.readAccounts(r)
	if token == "" || slices.Contains(list, token) || len(list) >= maxAccounts {
		return
	}
	a.writeAccounts(w, append(list, token))
}

func (a *app) forgetAccount(w http.ResponseWriter, r *http.Request, token string) {
	list := a.readAccounts(r)
	if i := slices.Index(list, token); i >= 0 {
		a.writeAccounts(w, slices.Delete(list, i, i+1))
	}
}

// signedInAccount is one account signed in on the browser.
type signedInAccount struct {
	UserID      uuid.UUID `json:"user_id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Workspace   string    `json:"workspace"`
	// Host is the workspace's own web address on a hosted install
	// (acme.mailsail.app); empty otherwise. Switching to the account opens
	// it there.
	Host string `json:"host,omitempty"`
	// Current is the account in use on this address.
	Current bool `json:"current"`
}

type resolvedAccount struct {
	token string
	id    *auth.Identity
}

// accounts resolves the browser's accounts, dropping those signed out or
// expired from the cookie. A user signed in twice, as after signing in
// again with the same account, is listed once: with the session in use on
// this address if it is one of them, else the newest. The other session
// stays valid wherever its own cookie holds it, until it expires.
func (a *app) accounts(ctx context.Context, w http.ResponseWriter, r *http.Request) []resolvedAccount {
	list := a.readAccounts(r)
	current := ""
	if c, err := r.Cookie(sessionCookie); err == nil {
		current = c.Value
	}
	var out []resolvedAccount
	for _, t := range list {
		id, err := a.d.Auth.Authenticate(ctx, t)
		if err != nil {
			continue
		}
		i := slices.IndexFunc(out, func(x resolvedAccount) bool { return x.id.UserID == id.UserID })
		if i < 0 {
			out = append(out, resolvedAccount{t, id})
			continue
		}
		if t == current {
			out[i] = resolvedAccount{t, id}
		}
	}
	if len(out) != len(list) {
		keep := make([]string, len(out))
		for i, x := range out {
			keep[i] = x.token
		}
		a.writeAccounts(w, keep)
	}
	return out
}

// adoptAccount picks the account to use on a workspace's own address when
// this address has none yet: the one signed in to that workspace.
func (a *app) adoptAccount(w http.ResponseWriter, r *http.Request) *auth.Identity {
	if a.d.Tenants == nil || !a.d.Tenants.IsWorkspaceHost(r.Host) {
		return nil
	}
	tenantID, ok, err := a.d.Tenants.HostTenant(r.Context(), r.Host)
	if err != nil || !ok {
		return nil
	}
	for _, acc := range a.accounts(r.Context(), w, r) {
		if acc.id.TenantID == tenantID {
			a.setSessionCookie(w, acc.token)
			return acc.id
		}
	}
	return nil
}

func (a *app) listAccounts(w http.ResponseWriter, r *http.Request) ([]signedInAccount, error) {
	current, _ := r.Cookie(sessionCookie)
	out := []signedInAccount{}
	for _, acc := range a.accounts(r.Context(), w, r) {
		host := ""
		if a.d.Tenants != nil {
			var err error
			if host, err = a.d.Tenants.WebHost(r.Context(), acc.id.TenantID); err != nil {
				return nil, err
			}
		}
		out = append(out, signedInAccount{
			UserID: acc.id.UserID, Email: acc.id.Email, DisplayName: acc.id.DisplayName,
			Workspace: acc.id.TenantName, Host: host, Current: current != nil && current.Value == acc.token,
		})
	}
	return out, nil
}

type switchRequest struct {
	UserID uuid.UUID `json:"user_id"`
}

type switchResponse struct {
	// URL is where to go next: this address's start page, or the
	// account's workspace address.
	URL string `json:"url"`
}

// switchAccount makes one of the browser's accounts the one in use. An
// account whose workspace has its own address is used there instead.
func (a *app) switchAccount(w http.ResponseWriter, r *http.Request, userID uuid.UUID) (switchResponse, error) {
	for _, acc := range a.accounts(r.Context(), w, r) {
		if acc.id.UserID != userID {
			continue
		}
		if a.d.Tenants != nil {
			host, err := a.d.Tenants.WebHost(r.Context(), acc.id.TenantID)
			if err != nil {
				return switchResponse{}, err
			}
			if host != "" && !strings.EqualFold(host, r.Host) {
				return switchResponse{URL: a.d.PublicURL.Scheme + "://" + host + "/"}, nil
			}
		}
		a.setSessionCookie(w, acc.token)
		return switchResponse{URL: "/"}, nil
	}
	return switchResponse{}, apperr.New(http.StatusNotFound, "account_not_signed_in", "That account is not signed in on this browser.")
}

// signOutAll ends every session signed in on the browser.
func (a *app) signOutAll(w http.ResponseWriter, r *http.Request) error {
	accs := a.accounts(r.Context(), w, r)
	if c, err := r.Cookie(sessionCookie); err == nil && !slices.ContainsFunc(accs, func(x resolvedAccount) bool { return x.token == c.Value }) {
		if id, err := a.d.Auth.Authenticate(r.Context(), c.Value); err == nil {
			accs = append(accs, resolvedAccount{c.Value, id})
		}
	}
	for _, acc := range accs {
		if err := a.d.Auth.Logout(r.Context(), acc.id); err != nil {
			return err
		}
	}
	a.clearCookie(w, sessionCookie, "/")
	a.writeAccounts(w, nil)
	return nil
}

// signInLink signs in with a one-time link from sign-up and opens the web
// app; an expired or used link opens the sign-in page instead.
func (a *app) signInLink(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	token, err := a.d.Auth.RedeemSignInLink(r.Context(), r.URL.Query().Get("token"), a.meta(r))
	if err != nil {
		a.d.Logger.InfoContext(r.Context(), "sign-in link", "error", err)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	a.setSessionCookie(w, token)
	a.rememberAccount(w, r, token)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
