package api

import (
	"net/http"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/vault"
)

// vaultRoutes manage retention rules and legal holds (admins only).
func (a *app) vaultRoutes() []Route {
	v := a.d.Vault
	return []Route{
		{Method: "GET", Path: "/admin/retention", Summary: "Retention rules: the default and each mailbox's own", Access: Admin, Response: []vault.Rule{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return v.Rules(r.Context(), id)
			}},
		{Method: "PUT", Path: "/admin/retention", Summary: "Delete mail after a number of days, everywhere or in one mailbox", Access: Admin,
			Request: vault.RuleInput{}, Response: vault.Rule{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in vault.RuleInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return v.PutRule(r.Context(), id, in, a.meta(r))
			}},
		{Method: "DELETE", Path: "/admin/retention/{id}", Summary: "Remove a retention rule", Access: Admin,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				ruleID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, v.DeleteRule(r.Context(), id, ruleID, a.meta(r))
			}},
		{Method: "GET", Path: "/admin/legal-holds", Summary: "Legal holds, active first", Access: Admin, Response: []vault.Hold{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return v.Holds(r.Context(), id)
			}},
		{Method: "POST", Path: "/admin/legal-holds", Summary: "Put a mailbox, or every mailbox, on legal hold", Access: Admin,
			Request: vault.HoldInput{}, Response: vault.Hold{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in vault.HoldInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return v.CreateHold(r.Context(), id, in, a.meta(r))
			}},
		{Method: "POST", Path: "/admin/legal-holds/{id}/release", Summary: "Release a hold; mail it kept is destroyed", Access: Admin, Response: vault.Hold{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				holdID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return v.ReleaseHold(r.Context(), id, holdID, a.meta(r))
			}},
		{Method: "GET", Path: "/admin/legal-holds/{id}/export", Summary: "Download the mail a hold covers, deleted mail included, as an mbox file", Access: Admin,
			Handle: func(w http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				holdID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				// Errors before the first byte are reported normally.
				pw := &lazyHeader{w: w, header: func() {
					w.Header().Set("Content-Type", "application/mbox")
					w.Header().Set("Content-Disposition", `attachment; filename="legal-hold-`+holdID.String()+`.mbox"`)
					w.Header().Set("Cache-Control", "no-store")
				}}
				if err := v.Export(r.Context(), id, holdID, pw, a.meta(r)); err != nil {
					if pw.started {
						a.d.Logger.ErrorContext(r.Context(), "legal hold export failed", "error", err)
						return responded{}, nil
					}
					return nil, err
				}
				if !pw.started {
					pw.header()
					w.WriteHeader(http.StatusOK)
				}
				return responded{}, nil
			}},
	}
}

// lazyHeader sets the download headers on the first write.
type lazyHeader struct {
	w       http.ResponseWriter
	header  func()
	started bool
}

func (l *lazyHeader) Write(p []byte) (int, error) {
	if !l.started {
		l.started = true
		l.header()
	}
	return l.w.Write(p)
}
