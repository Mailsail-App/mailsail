package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/push"
	"github.com/mailsail-app/mailsail/internal/version"
)

// Device is the access level of the mobile API: a device key, sent as
// Authorization: Bearer msdk_…; never a session cookie.
const Device Access = "device"

// errSignedOut answers a device key that no longer works: the device was
// signed out, or its user deleted or suspended.
var errSignedOut = apperr.New(http.StatusUnauthorized, "device_signed_out", "This device was signed out. Sign in again.")

// MobilePrefix is where the API for the phone and desktop apps lives.
const MobilePrefix = "/api/mobile/v1"

type (
	mobileInfo struct {
		Name       string   `json:"name"`
		Version    string   `json:"version"`
		JMAPURL    string   `json:"jmap_url"`
		PushRelays []string `json:"push_relays"`
	}
	mobileLogin struct {
		Email    string           `json:"email"`
		Password string           `json:"password"`
		TOTPCode string           `json:"totp_code"`
		Device   auth.DeviceInput `json:"device"`
	}
	mobilePair struct {
		Code   string           `json:"code"`
		Device auth.DeviceInput `json:"device"`
	}
	mobileSignedIn struct {
		Token   string      `json:"token"`
		Device  auth.Device `json:"device"`
		User    userView    `json:"user"`
		JMAPURL string      `json:"jmap_url"`
	}
	mobileMe struct {
		User      userView      `json:"user"`
		Workspace workspaceView `json:"workspace"`
		DeviceID  string        `json:"device_id"`
	}
	passwordBody struct {
		Password string `json:"password"`
	}
	pairingView struct {
		Code      string    `json:"code"`
		URL       string    `json:"url"`
		ExpiresAt time.Time `json:"expires_at"`
	}
)

// identifyDevice accepts only a device key.
func (a *app) identifyDevice(r *http.Request) (*auth.Identity, error) {
	authz := r.Header.Get("Authorization")
	if !strings.HasPrefix(authz, "Bearer ") {
		return nil, apperr.ErrUnauthorized
	}
	token := strings.TrimSpace(authz[len("Bearer "):])
	if !strings.HasPrefix(token, auth.DeviceKeyPrefix) {
		return nil, apperr.ErrUnauthorized
	}
	// The route check applies the two-step sign-in policy, so that a
	// device can still sign out.
	id, err := a.d.Auth.VerifyKeyBeforePolicy(r.Context(), token, a.meta(r))
	if errors.Is(err, auth.ErrInvalidCredentials) {
		// The app wipes its data when it sees this.
		return nil, errSignedOut
	}
	if err != nil {
		return nil, err
	}
	if id.DeviceID == uuid.Nil {
		return nil, apperr.ErrUnauthorized
	}
	return id, nil
}

func (a *app) deviceSignedIn(s auth.DeviceSignIn, r *http.Request) (any, error) {
	id, err := a.d.Auth.VerifyAPIKey(r.Context(), s.Token, a.meta(r))
	if err != nil {
		return nil, err
	}
	return mobileSignedIn{Token: s.Token, Device: s.Device, JMAPURL: a.publicBase() + "/.well-known/jmap", User: userView{
		ID: id.UserID, Email: id.Email, DisplayName: id.DisplayName, Role: id.Role, TOTPEnabled: id.TOTPEnabled,
	}}, nil
}

func (a *app) publicBase() string {
	return strings.TrimRight(a.d.PublicURL.String(), "/")
}

func (a *app) relays() []string {
	if a.d.Push == nil {
		return []string{}
	}
	return a.d.Push.Relays()
}

// mobileRoutes is the API the apps use besides JMAP.
func (a *app) mobileRoutes() []Route {
	au, tn := a.d.Auth, a.d.Tenants
	return append([]Route{
		{Method: "GET", Path: "/info", Summary: "What an app needs to know before signing in", Access: Public, Response: mobileInfo{},
			Handle: func(_ http.ResponseWriter, _ *http.Request, _ *auth.Identity) (any, error) {
				return mobileInfo{Name: "Mailsail", Version: version.Version, JMAPURL: a.publicBase() + "/.well-known/jmap", PushRelays: a.relays()}, nil
			}},
		{Method: "POST", Path: "/login", Summary: "Sign an app in with email, password and, when enabled, a TOTP code; returns a device key once", Access: Public, Request: mobileLogin{}, Response: mobileSignedIn{},
			Handle: func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in mobileLogin
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				s, err := au.LoginDevice(r.Context(), in.Email, in.Password, in.TOTPCode, in.Device, a.meta(r))
				if err != nil {
					return nil, err
				}
				return a.deviceSignedIn(s, r)
			}},
		{Method: "POST", Path: "/pair", Summary: "Sign an app in with the one-time code from the web app's QR code", Access: Public, Request: mobilePair{}, Response: mobileSignedIn{},
			Handle: func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in mobilePair
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				s, err := au.Pair(r.Context(), in.Code, in.Device, a.meta(r))
				if err != nil {
					return nil, err
				}
				return a.deviceSignedIn(s, r)
			}},
		{Method: "GET", Path: "/me", Summary: "Who the device is signed in as; 401 once it was signed out", Access: Device, Response: mobileMe{},
			Handle: func(_ http.ResponseWriter, _ *http.Request, id *auth.Identity) (any, error) {
				return mobileMe{
					User:      userView{ID: id.UserID, Email: id.Email, DisplayName: id.DisplayName, Role: id.Role, TOTPEnabled: id.TOTPEnabled},
					Workspace: workspaceView{Name: id.TenantName}, DeviceID: id.DeviceID.String(),
				}, nil
			}},
		{Method: "DELETE", Path: "/device", Summary: "Sign this device out: its key stops working and pushes stop", Access: Device,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return nil, au.RevokeDevice(r.Context(), id, id.DeviceID, a.meta(r))
			}},
		{Method: "PUT", Path: "/push", Summary: "Register this device for push notifications through a push relay", Access: Device, Request: push.Registration{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				if a.d.Push == nil {
					return nil, apperr.New(http.StatusConflict, "push_disabled", "Push notifications are turned off on this server.")
				}
				var in push.Registration
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return nil, a.d.Push.Register(r.Context(), id, in)
			}},
		{Method: "DELETE", Path: "/push", Summary: "Stop push notifications to this device", Access: Device,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				if a.d.Push == nil {
					return nil, nil
				}
				return nil, a.d.Push.Unregister(r.Context(), id)
			}},
		{Method: "POST", Path: "/account/delete", Summary: "Delete your own account and the personal mailboxes only you use, after checking your password", Access: Device, Request: passwordBody{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in passwordBody
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return nil, tn.DeleteOwnAccount(r.Context(), id, in.Password, a.meta(r))
			}},
	}, a.mobileMailRoutes()...)
}

// mobileWebRoutes are the web API's routes the apps may use too, because
// JMAP has no method for them: a path and all below it, or with a method
// only that route.
var mobileWebRoutes = []string{
	"/mail/mailboxes/{id}/labels",
	"/mail/mailboxes/{id}/subscriptions",
	"/mail/mailboxes/{id}/blocked",
	"/mail/templates",
	"/mail/messages/{id}/invitation",
	"/contacts/suggest",
	"GET /calendars",
	"/calendars/events",
	"/calendars/{id}/events",
	"/calendar/free-busy",
	"/calendar/rooms",
}

// mobileMailRoutes opens mobileWebRoutes to device keys, without the
// leading /mail: /mailboxes/…, /messages/….
func (a *app) mobileMailRoutes() []Route {
	var out []Route
	for _, rt := range a.routes() {
		for _, p := range mobileWebRoutes {
			if rt.Path == p || strings.HasPrefix(rt.Path, p+"/") || rt.Method+" "+rt.Path == p {
				rt.Path = strings.TrimPrefix(rt.Path, "/mail")
				rt.Access = Device
				out = append(out, rt)
				break
			}
		}
	}
	return out
}

// deviceRoutes let people manage their signed-in apps from the web.
func (a *app) deviceRoutes() []Route {
	au := a.d.Auth
	return []Route{
		{Method: "GET", Path: "/account/devices", Summary: "List the apps signed in to your account", Access: Authenticated, Response: []auth.Device{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return au.ListDevices(r.Context(), id)
			}},
		{Method: "POST", Path: "/account/devices/pairing", Summary: "Make a one-time code (shown as a QR code) that signs an app in", Access: Authenticated, Response: pairingView{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				code, expires, err := au.CreatePairing(r.Context(), id, a.meta(r))
				if err != nil {
					return nil, err
				}
				return pairingView{Code: code, ExpiresAt: expires, URL: "mailsail://pair?" + url.Values{"server": {a.publicBase()}, "code": {code}}.Encode()}, nil
			}},
		{Method: "DELETE", Path: "/account/devices/{id}", Summary: "Sign an app out; it wipes its data on its next request", Access: Authenticated,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				devID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, au.RevokeDevice(r.Context(), id, devID, a.meta(r))
			}},
	}
}
