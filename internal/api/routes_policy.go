package api

import (
	"net/http"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/policy"
)

// policyRoutes manage the workspace's security policies (admins only).
func (a *app) policyRoutes() []Route {
	p := a.d.Policy
	return []Route{
		{Method: "GET", Path: "/admin/security", Summary: "The workspace's security policies", Access: Admin, Response: policy.Policies{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return p.Get(r.Context(), id)
			}},
		{Method: "PUT", Path: "/admin/security", Summary: "Require two-step sign-in, allow or stop public file links and delegation, and set rules for outgoing mail", Access: Admin,
			Request: policy.Policies{}, Response: policy.Policies{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in policy.Policies
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return p.Put(r.Context(), id, in, a.meta(r))
			}},
		{Method: "POST", Path: "/admin/members/{id}/sign-out", Summary: "Sign a member out everywhere: browsers, phones and desktop apps", Access: Admin,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				userID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, p.SignOut(r.Context(), id, userID, a.meta(r))
			}},
	}
}
