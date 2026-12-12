package api

import (
	"net/http"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/mail/templates"
)

// templateRoutes manage saved message templates: each user's own and the
// workspace's shared set, which admins keep.
func (a *app) templateRoutes() []Route {
	tp := a.d.Templates
	return []Route{
		{Method: "GET", Path: "/mail/templates", Summary: "Your templates and the workspace's shared ones", Access: Authenticated, Response: []templates.Template{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return tp.List(r.Context(), id)
			}},
		{Method: "POST", Path: "/mail/templates", Summary: "Save a template (shared: for the whole workspace, admins only)", Access: Authenticated,
			Request: templates.Input{}, Response: templates.Template{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in templates.Input
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return tp.Create(r.Context(), id, in)
			}},
		{Method: "PUT", Path: "/mail/templates/{id}", Summary: "Change a template (shared ones: admins only)", Access: Authenticated,
			Request: templates.Input{}, Response: templates.Template{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				templateID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in templates.Input
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return tp.Update(r.Context(), id, templateID, in)
			}},
		{Method: "DELETE", Path: "/mail/templates/{id}", Summary: "Delete a template (shared ones: admins only)", Access: Authenticated,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				templateID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, tp.Delete(r.Context(), id, templateID)
			}},
	}
}
