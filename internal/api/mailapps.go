package api

import (
	"net/http"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/domain"
	"github.com/mailsail-app/mailsail/internal/mailapps"
)

// Paths mail apps ask for their settings at.
const (
	// Thunderbird, at autoconfig.<domain> and at the domain itself.
	autoconfigPath          = "/mail/config-v1.1.xml"
	autoconfigWellKnownPath = "/.well-known/autoconfig/mail/config-v1.1.xml"
	// Outlook, at autodiscover.<domain> and at the domain itself.
	autodiscoverPath = "/autodiscover/autodiscover.xml"
)

// mountMailApps serves the files mail apps set themselves up from, for
// the verified domains on this server, while IMAP is on.
func mountMailApps(r chi.Router, d Deps) {
	if !d.MailApps.Enabled() || d.Domains == nil {
		return
	}
	serves := func(w http.ResponseWriter, req *http.Request, name string) bool {
		ok, err := d.Domains.Serves(req.Context(), name)
		if err != nil {
			d.Logger.WarnContext(req.Context(), "mail app settings", "domain", name, "error", err)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return false
		}
		if !ok {
			http.NotFound(w, req)
		}
		return ok
	}
	autoconfig := func(w http.ResponseWriter, req *http.Request) {
		name := mailapps.DomainOf(req.URL.Query().Get("emailaddress"))
		if name == "" {
			name, _ = domain.MailAppHostDomain(req.Host)
		}
		if name == "" || !serves(w, req, name) {
			if name == "" {
				http.NotFound(w, req)
			}
			return
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.Header().Set("Cache-Control", "max-age=3600")
		_, _ = w.Write(d.MailApps.Autoconfig(name))
	}
	r.Get(autoconfigPath, autoconfig)
	r.Get(autoconfigWellKnownPath, autoconfig)

	autodiscover := func(w http.ResponseWriter, req *http.Request) {
		email, err := mailapps.AutodiscoverEmail(req.Body)
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if !serves(w, req, mailapps.DomainOf(email)) {
			return
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		_, _ = w.Write(d.MailApps.Autodiscover(email))
	}
	// Outlook capitalises the path; some apps do not.
	for _, p := range []string{autodiscoverPath, "/Autodiscover/Autodiscover.xml", "/AutoDiscover/AutoDiscover.xml"} {
		r.Post(p, autodiscover)
	}
}

// mailAppsInfo is what the settings page shows for setting up a mail app.
type mailAppsInfo struct {
	// Enabled is false while the server offers no IMAP.
	Enabled  bool              `json:"enabled"`
	Incoming []mailapps.Server `json:"incoming"`
	Outgoing []mailapps.Server `json:"outgoing"`
	// Addresses are the user's own mailboxes: each is a user name that
	// works with any of the user's app passwords, as does Username.
	Addresses []string `json:"addresses"`
	Username  string   `json:"username"`
}

// ownMailboxes lists the user's personal mailboxes, by address.
func (a *app) ownMailboxes(r *http.Request, id *auth.Identity) ([]mailapps.Account, error) {
	if a.d.JMAP == nil {
		return nil, nil
	}
	accts, err := a.d.JMAP.Accounts(r.Context(), id)
	if err != nil {
		return nil, err
	}
	var out []mailapps.Account
	for _, ac := range accts {
		if ac.Type == "personal" && ac.Permission == "owner" {
			name := ac.Name
			if name == "" {
				name = id.DisplayName
			}
			out = append(out, mailapps.Account{Address: ac.Address, DisplayName: name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out, nil
}

func (a *app) mailAppRoutes() []Route {
	return []Route{
		{Method: "GET", Path: "/account/mail-apps", Summary: "How to set up a mail app (IMAP and SMTP) for your mailboxes", Access: Authenticated, Response: mailAppsInfo{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				m := a.d.MailApps
				info := mailAppsInfo{Enabled: m.Enabled(), Incoming: []mailapps.Server{}, Outgoing: []mailapps.Server{}, Addresses: []string{}, Username: id.Email}
				if !info.Enabled {
					return info, nil
				}
				info.Incoming, info.Outgoing = m.Incoming(), m.Outgoing()
				if info.Outgoing == nil {
					info.Outgoing = []mailapps.Server{}
				}
				boxes, err := a.ownMailboxes(r, id)
				if err != nil {
					return nil, err
				}
				for _, b := range boxes {
					info.Addresses = append(info.Addresses, b.Address)
				}
				return info, nil
			}},
		{Method: "GET", Path: "/account/mail-apps/apple-profile", Summary: "A configuration profile that adds your mailboxes to Apple Mail (iPhone, iPad, Mac); ?address= picks one", Access: Authenticated,
			Handle: func(w http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				if !a.d.MailApps.Enabled() {
					return nil, apperr.ErrNotFound
				}
				boxes, err := a.ownMailboxes(r, id)
				if err != nil {
					return nil, err
				}
				if want := strings.ToLower(r.URL.Query().Get("address")); want != "" {
					var pick []mailapps.Account
					for _, b := range boxes {
						if b.Address == want {
							pick = append(pick, b)
						}
					}
					boxes = pick
				}
				if len(boxes) == 0 {
					return nil, apperr.ErrNotFound
				}
				w.Header().Set("Content-Type", "application/x-apple-aspen-config")
				w.Header().Set("Content-Disposition", `attachment; filename="mailsail.mobileconfig"`)
				w.Header().Set("Cache-Control", "no-store")
				_, _ = w.Write(a.d.MailApps.AppleProfile(boxes))
				return responded{}, nil
			}},
	}
}
