package api

import (
	"net/http"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/recovery"
)

type forgotRequest struct {
	// Email is the workspace address the user signs in with.
	Email string `json:"email"`
}

type confirmRequest struct {
	Token string `json:"token"`
}

// recoveryRoutes set the recovery address and reset forgotten passwords.
func (a *app) recoveryRoutes() []Route {
	rc := a.d.Recovery
	return []Route{
		{Method: "GET", Path: "/account/recovery", Summary: "Your recovery address", Access: Authenticated, Response: recovery.View{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return rc.Get(r.Context(), id)
			}},
		{Method: "PUT", Path: "/account/recovery", Summary: "Set (or, empty, remove) your recovery address; a confirmation link is sent to it", Access: Authenticated,
			Request: recovery.SetInput{}, Response: recovery.View{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in recovery.SetInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return rc.Set(r.Context(), id, in, a.meta(r))
			}},
		{Method: "POST", Path: "/auth/recovery/confirm", Summary: "Confirm a recovery address with the link's token", Access: Public,
			Request: confirmRequest{}, Response: recovery.View{},
			Handle: func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in confirmRequest
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return rc.Confirm(r.Context(), in.Token)
			}},
		{Method: "POST", Path: "/auth/forgot", Summary: "Send a password reset link to the account's confirmed recovery address (always answers 204)", Access: Public,
			Request: forgotRequest{},
			Handle: func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in forgotRequest
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return nil, rc.Forgot(r.Context(), in.Email, a.meta(r))
			}},
		{Method: "POST", Path: "/auth/reset", Summary: "Set a new password with a reset link's token; signs out everywhere", Access: Public,
			Request: recovery.ResetInput{},
			Handle: func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in recovery.ResetInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return nil, rc.Reset(r.Context(), in, a.meta(r))
			}},
	}
}
