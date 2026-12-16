package api

import (
	"net/http"
	"time"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/control"
	"github.com/mailsail-app/mailsail/internal/export"
	"github.com/mailsail-app/mailsail/internal/tenant"
)

// workspaceRoutes export the whole workspace and delete it.
func (a *app) workspaceRoutes() []Route {
	ex, tn := a.d.Exports, a.d.Tenants
	return []Route{
		{Method: "GET", Path: "/admin/exports", Summary: "Recent exports of the workspace's data", Access: Admin, Response: []export.Export{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return ex.List(r.Context(), id)
			}},
		{Method: "POST", Path: "/admin/exports", Summary: "Start an export of all mail, calendars, contacts and files", Access: Admin, Response: export.Export{},
			WhileReadOnly: true,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return ex.Start(r.Context(), id)
			}},
		{Method: "GET", Path: "/admin/exports/{id}/download", Summary: "Download a finished export (zip)", Access: Admin,
			Handle: func(w http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				exportID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				if err := ex.Serve(w, r, id, exportID); err != nil {
					return nil, err
				}
				return responded{}, nil
			}},
		{Method: "POST", Path: "/admin/workspace/billing", Summary: "A short-lived link to the hosted service's billing page (owners)", Access: Admin,
			Response: tenant.BillingLink{}, WhileReadOnly: true,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return tn.BillingLink(r.Context(), id, time.Now())
			}},
		{Method: "PUT", Path: "/admin/workspace/name", Summary: "Rename the workspace", Access: Admin,
			Request: tenant.RenameInput{}, Response: tenant.Workspace{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in tenant.RenameInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return tn.RenameWorkspace(r.Context(), id, in, a.meta(r))
			}},
		{Method: "PUT", Path: "/admin/workspace/address", Summary: "Change a hosted workspace's free subdomain (owners); one another workspace has is refused. Mailboxes and sign-in addresses on it move along, and the old address works until the next change", Access: Admin,
			Request: control.AddressInput{}, Response: control.Address{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in control.AddressInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				if a.d.Workspaces == nil {
					return nil, apperr.ErrNotFound
				}
				return a.d.Workspaces.ChangeAddress(r.Context(), id, in, a.meta(r))
			}},
		{Method: "POST", Path: "/admin/workspace/delete", Summary: "Delete the workspace (owners; purged after 30 days)", Access: Admin,
			Request: tenant.DeleteInput{}, Response: tenant.Deleted{}, WhileReadOnly: true,
			Handle: func(w http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in tenant.DeleteInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				out, err := tn.DeleteWorkspace(r.Context(), id, in, a.meta(r))
				if err == nil {
					a.clearCookie(w, sessionCookie, "/")
				}
				return out, err
			}},
	}
}
