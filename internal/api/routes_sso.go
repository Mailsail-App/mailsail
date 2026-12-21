package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/sso"
)

// ssoCookie keeps the sign-in state between leaving for the identity
// provider and coming back. It is Lax, not Strict: the provider sends the
// browser back with a cross-site top-level navigation.
const ssoCookie = "ms_sso"

// SSOCallbackPath is where identity providers send people back.
const SSOCallbackPath = "/api/v1/auth/sso/callback"

type ssoStartBody struct {
	Email string `json:"email"`
}

type ssoStartReply struct {
	// URL is the identity provider's sign-in page to go to.
	URL string `json:"url"`
}

type scimTokenReply struct {
	// Token is shown only now; paste it into the identity provider.
	Token    string       `json:"token"`
	Settings sso.Settings `json:"settings"`
}

func (a *app) ssoRoutes() []Route {
	s := a.d.SSO
	return []Route{
		{Method: "POST", Path: "/auth/sso/start", Summary: "Begin signing in with the workspace's identity provider", Access: Public,
			Request: ssoStartBody{}, Response: ssoStartReply{},
			Handle: func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in ssoStartBody
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				to, state, err := s.Start(r.Context(), in.Email)
				if err != nil {
					return nil, err
				}
				http.SetCookie(w, &http.Cookie{
					Name: ssoCookie, Value: state, Path: "/api/v1/auth/sso", MaxAge: int(sso.StateTTL.Seconds()),
					HttpOnly: true, Secure: a.secureCookies(), SameSite: http.SameSiteLaxMode,
				})
				return ssoStartReply{URL: to}, nil
			}},
		{Method: "GET", Path: "/admin/sso", Summary: "The workspace's single sign-on and provisioning settings", Access: Admin, Response: sso.Settings{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return s.Get(r.Context(), id)
			}},
		{Method: "PUT", Path: "/admin/sso", Summary: "Set up single sign-on with an OpenID Connect provider", Access: Admin,
			Request: sso.Input{}, Response: sso.Settings{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in sso.Input
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return s.Put(r.Context(), id, in, a.meta(r))
			}},
		{Method: "DELETE", Path: "/admin/sso", Summary: "Turn single sign-on and provisioning off", Access: Admin,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return nil, s.Delete(r.Context(), id, a.meta(r))
			}},
		{Method: "POST", Path: "/admin/sso/scim-token", Summary: "Make a new SCIM provisioning token, replacing the old one", Access: Admin,
			Response: scimTokenReply{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				token, st, err := s.RotateSCIMToken(r.Context(), id, a.meta(r))
				if err != nil {
					return nil, err
				}
				return scimTokenReply{Token: token, Settings: st}, nil
			}},
		{Method: "DELETE", Path: "/admin/sso/scim-token", Summary: "Revoke the SCIM provisioning token", Access: Admin,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return nil, s.RevokeSCIMToken(r.Context(), id, a.meta(r))
			}},
	}
}

// ssoCallback finishes a sign-in when the identity provider sends the
// browser back, then opens the app; on failure it returns to the sign-in
// page with the reason.
func (a *app) ssoCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	fail := func(code string) {
		http.Redirect(w, r, "/sign-in?sso_error="+url.QueryEscape(code), http.StatusSeeOther)
	}
	c, err := r.Cookie(ssoCookie)
	a.clearCookie(w, ssoCookie, "/api/v1/auth/sso")
	if err != nil {
		fail("sso_expired")
		return
	}
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		// The provider refused (the person cancelled, or is not assigned
		// the app). Its description is not shown: it is not ours.
		a.d.Logger.InfoContext(r.Context(), "sso refused by provider", "error", e)
		fail("sso_refused")
		return
	}
	token, err := a.d.SSO.Finish(r.Context(), c.Value, q.Get("state"), q.Get("code"), a.meta(r))
	if err != nil {
		var ae *apperr.Error
		code := "sso_failed"
		if errors.As(err, &ae) && strings.HasPrefix(ae.Code, "sso_") || errors.As(err, &ae) && ae.Code == "account_suspended" {
			code = ae.Code
		} else if !errors.As(err, &ae) {
			a.d.Logger.ErrorContext(r.Context(), "sso callback failed", "error", err)
		}
		fail(code)
		return
	}
	a.setSessionCookie(w, token)
	a.rememberAccount(w, r, token)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
