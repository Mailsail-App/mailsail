package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
)

const (
	sessionCookie  = "ms_session"
	ceremonyCookie = "ms_webauthn"
	maxBodyBytes   = 1 << 20
)

// errorBody is the JSON shape of every API error.
type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (a *app) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		a.d.Logger.ErrorContext(r.Context(), "request failed", "path", r.URL.Path, "error", err)
		ae = apperr.New(http.StatusInternalServerError, "internal_error", "Something went wrong on the server.")
	}
	var body errorBody
	body.Error.Code, body.Error.Message = ae.Code, ae.Message
	writeJSON(w, ae.Status, body)
}

// decode reads a JSON request body into v, rejecting unknown fields.
func decode(r *http.Request, v any) error {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		return apperr.New(http.StatusUnsupportedMediaType, "unsupported_media_type", "Send the request body as application/json.")
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return apperr.New(http.StatusRequestEntityTooLarge, "body_too_large", "The request body is too large.")
		}
		return apperr.Invalid("invalid_json", "The request body is not valid JSON for this endpoint.")
	}
	return nil
}

func pathID(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, name))
	if err != nil {
		// A malformed ID cannot name anything.
		return uuid.Nil, apperr.ErrNotFound
	}
	return id, nil
}

// clientIP returns the address of the client, believing X-Forwarded-For only
// when the request arrives from a trusted proxy.
func clientIP(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	isTrusted := func(s string) bool {
		addr, err := netip.ParseAddr(strings.TrimSpace(s))
		if err != nil {
			return false
		}
		addr = addr.Unmap()
		for _, p := range trusted {
			if p.Contains(addr) {
				return true
			}
		}
		return false
	}
	if !isTrusted(host) {
		return host
	}
	// Walk the chain from the nearest hop; the first untrusted address is
	// the client as seen by our own proxies.
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop := strings.TrimSpace(hops[i])
		if hop == "" {
			continue
		}
		if !isTrusted(hop) {
			if _, err := netip.ParseAddr(hop); err != nil {
				break
			}
			return hop
		}
	}
	return host
}

func (a *app) meta(r *http.Request) auth.Meta {
	return auth.Meta{IP: clientIP(r, a.d.TrustedProxies), UserAgent: r.UserAgent()}
}

func (a *app) secureCookies() bool { return a.d.PublicURL.Scheme == "https" }

func (a *app) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/",
		MaxAge: int(auth.SessionTTL.Seconds()), HttpOnly: true,
		Secure: a.secureCookies(), SameSite: http.SameSiteLaxMode,
	})
}

func (a *app) clearCookie(w http.ResponseWriter, name, path string) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: "", Path: path, MaxAge: -1, HttpOnly: true,
		Secure: a.secureCookies(), SameSite: http.SameSiteLaxMode,
	})
}

// The passkey ceremony state travels in a short-lived cookie between the
// begin and finish calls; it is sealed, so the client cannot read or alter it.
func (a *app) setCeremonyCookie(w http.ResponseWriter, state []byte) {
	http.SetCookie(w, &http.Cookie{
		Name: ceremonyCookie, Value: base64.RawURLEncoding.EncodeToString(state), Path: "/api/v1",
		MaxAge: 300, HttpOnly: true, Secure: a.secureCookies(), SameSite: http.SameSiteStrictMode,
	})
}

func (a *app) takeCeremonyCookie(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	c, err := r.Cookie(ceremonyCookie)
	if err != nil {
		return nil, apperr.Invalid("passkey_failed", "The passkey request expired. Try again.")
	}
	a.clearCookie(w, ceremonyCookie, "/api/v1")
	state, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return nil, apperr.Invalid("passkey_failed", "The passkey request expired. Try again.")
	}
	return state, nil
}

// sameOrigin blocks cross-site state-changing requests. Browsers attach
// Origin to every cross-origin POST/PUT/PATCH/DELETE; if it is present it
// must be ours. Together with SameSite cookies and the JSON-only bodies this
// is the CSRF defence.
func (a *app) sameOrigin(next http.Handler) http.Handler {
	want := a.d.PublicURL.Scheme + "://" + a.d.PublicURL.Host
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			origin := r.Header.Get("Origin")
			site := r.Header.Get("Sec-Fetch-Site")
			ok := origin == "" || origin == want ||
				// A workspace's own web address on a hosted install, such as
				// https://acme.mailsail.app, posting to itself.
				(a.d.Tenants != nil && origin == a.d.PublicURL.Scheme+"://"+r.Host && a.d.Tenants.IsWorkspaceHost(r.Host))
			if !ok || (site != "" && site != "same-origin" && site != "none") {
				a.writeError(w, r, apperr.New(http.StatusForbidden, "cross_site_request", "Cross-site requests are not allowed."))
				return
			}
		}
		next.ServeHTTP(w, r) // each route limits its own body size
	})
}

// identify resolves the session cookie, if any.
func (a *app) identify(r *http.Request) (*auth.Identity, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil, apperr.ErrUnauthorized
	}
	return a.d.Auth.Authenticate(r.Context(), c.Value)
}
