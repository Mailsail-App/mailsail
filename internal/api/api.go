// Package api assembles the HTTP surface: health probes, metrics, the REST
// API and the web frontend.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/mailsail-app/mailsail/internal/ai"
	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/backup"
	"github.com/mailsail-app/mailsail/internal/booking"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/calendar/itip"
	"github.com/mailsail-app/mailsail/internal/contacts"
	"github.com/mailsail-app/mailsail/internal/control"
	"github.com/mailsail-app/mailsail/internal/dav"
	"github.com/mailsail-app/mailsail/internal/domain"
	"github.com/mailsail-app/mailsail/internal/drive"
	"github.com/mailsail-app/mailsail/internal/export"
	"github.com/mailsail-app/mailsail/internal/jmap"
	"github.com/mailsail-app/mailsail/internal/mail/blocklist"
	"github.com/mailsail-app/mailsail/internal/mail/directory"
	"github.com/mailsail-app/mailsail/internal/mail/importer"
	"github.com/mailsail-app/mailsail/internal/mail/labels"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
	"github.com/mailsail-app/mailsail/internal/mail/reader"
	"github.com/mailsail-app/mailsail/internal/mail/relay"
	"github.com/mailsail-app/mailsail/internal/mail/rules"
	"github.com/mailsail-app/mailsail/internal/mail/subscriptions"
	"github.com/mailsail-app/mailsail/internal/mail/templates"
	"github.com/mailsail-app/mailsail/internal/mailapps"
	"github.com/mailsail-app/mailsail/internal/mcp"
	"github.com/mailsail-app/mailsail/internal/obs"
	"github.com/mailsail-app/mailsail/internal/policy"
	"github.com/mailsail-app/mailsail/internal/push"
	"github.com/mailsail-app/mailsail/internal/recovery"
	"github.com/mailsail-app/mailsail/internal/sso"
	"github.com/mailsail-app/mailsail/internal/tenant"
	"github.com/mailsail-app/mailsail/internal/vault"
	"github.com/mailsail-app/mailsail/internal/version"
	"github.com/mailsail-app/mailsail/internal/webhook"
)

// Check is one readiness dependency.
type Check struct {
	Name string
	Fn   func(context.Context) error
}

// Deps are the collaborators the router needs.
type Deps struct {
	Logger   *slog.Logger
	Registry *prometheus.Registry
	// Ready lists the dependencies /readyz probes (database, object storage).
	Ready []Check
	// Web is the built frontend; nil serves a placeholder at /.
	Web fs.FS

	// The REST API is mounted when Auth is set.
	PublicURL      *url.URL
	TrustedProxies []netip.Prefix
	Auth           *auth.Service
	Tenants        *tenant.Service
	Domains        *domain.Service
	Directory      *directory.Service
	Reader         *reader.Service
	Relays         *relay.Service
	// InboundHTTP receives mail handed over by HTTP (nil when off).
	InboundHTTP http.Handler
	Sender      *outbound.Service
	Rules       *rules.Service
	// Subscriptions lists newsletters, unsubscribes and keeps the
	// Promotions setting.
	Subscriptions *subscriptions.Service
	Labels        *labels.Service
	Imports       *importer.Service
	// JMAP is mounted at /.well-known/jmap and /jmap/ when set.
	JMAP *jmap.Server
	// DAV (CalDAV/CardDAV) is mounted at /dav/ and the well-known
	// addresses when set; Calendars and Contacts back the REST routes.
	DAV       *dav.Handler
	Calendars *calendar.Service
	Scheduler *itip.Scheduler
	Blocklist *blocklist.Service
	Contacts  *contacts.Service
	// Drive is the file store (M7).
	Drive *drive.Service
	// Exports builds zips of a workspace's data.
	Exports *export.Service
	// Backups makes and restores whole-install backups from the admin
	// pages (self-hosted installs only).
	Backups *backup.Service
	// Control is the hosted service's control-plane API, at /control/v1.
	Control *control.Handler
	// Workspaces changes a hosted workspace's address.
	Workspaces *control.Service
	// Push sends notifications to the apps; nil turns push off.
	Push *push.Service
	// Recovery keeps recovery addresses and resets forgotten passwords.
	Recovery *recovery.Service
	// AI is the mail assistant and its settings; nil turns it off.
	AI *ai.Service
	// MCP is the Model Context Protocol endpoint, at /mcp; nil turns it off.
	MCP http.Handler
	// Booking runs public booking pages; nil turns them off.
	Booking *booking.Service
	// Webhooks sends workspace events to admins' endpoints.
	Webhooks *webhook.Service
	// Templates keeps saved message templates.
	Templates *templates.Service
	// Policy is the workspace's security policies; nil turns them off.
	Policy *policy.Service
	// Vault keeps retention rules and legal holds; nil turns them off.
	Vault *vault.Service
	// SSO is single sign-on and SCIM provisioning; nil turns them off.
	SSO *sso.Service
	// MailApps is how mail apps reach this server (IMAP, SMTP
	// submission); autoconfiguration is served while it is Enabled.
	MailApps mailapps.Settings
}

const readyTimeout = 3 * time.Second

// NewRouter builds the root HTTP handler.
func NewRouter(d Deps) http.Handler {
	r := chi.NewRouter()
	r.Use(observe(d.Logger, obs.NewHTTPMetrics(d.Registry)))
	r.Use(recoverer(d.Logger))
	if d.Domains != nil {
		r.Use(mtaSTSPolicy(d))
	}

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/readyz", readyz(d))
	r.Get("/robots.txt", serveRobots)
	r.Head("/robots.txt", serveRobots)
	if d.Tenants != nil {
		// Asked by the TLS proxy before it gets a certificate on demand:
		// 200 for the public address and each workspace's web address.
		r.Get("/tls/allowed", func(w http.ResponseWriter, req *http.Request) {
			host := strings.ToLower(req.URL.Query().Get("domain"))
			ok := host != "" && host == strings.ToLower(d.PublicURL.Hostname())
			if !ok {
				var err error
				if _, ok, err = d.Tenants.HostWorkspace(req.Context(), host); err != nil {
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
					return
				}
			}
			if !ok && d.Domains != nil {
				// mta-sts.<domain> serves the domain's MTA-STS policy.
				var err error
				if ok, err = d.Domains.IsPolicyHost(req.Context(), host); err != nil {
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
					return
				}
			}
			if !ok && d.Domains != nil {
				// autoconfig.<domain> and autodiscover.<domain> serve
				// mail apps their settings.
				var err error
				if ok, err = d.Domains.IsMailAppHost(req.Context(), host); err != nil {
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
					return
				}
			}
			if !ok {
				http.NotFound(w, req)
				return
			}
			w.WriteHeader(http.StatusOK)
		})
	}
	mountMailApps(r, d)
	r.Method(http.MethodGet, "/metrics", promhttp.HandlerFor(d.Registry, promhttp.HandlerOpts{}))

	a := &app{d: d}
	if d.Auth != nil {
		routes := a.routes()
		spec := openAPI(routes, version.Version, "/api/v1")
		r.Route("/api/v1", func(api chi.Router) {
			api.Use(a.sameOrigin)
			for _, rt := range routes {
				api.Method(rt.Method, rt.Path, a.handler(rt))
			}
			api.Get("/openapi.json", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, spec) })
			api.Get(strings.TrimPrefix(domain.CloudflareCallbackPath, "/api/v1"), a.cloudflareCallback)
			api.Get(strings.TrimPrefix(control.SignInLinkPath, "/api/v1"), a.signInLink)
			if d.SSO != nil {
				api.Get(strings.TrimPrefix(SSOCallbackPath, "/api/v1"), a.ssoCallback)
			}
		})
		// The apps' API: device keys only, so no cookie and no origin check.
		mobile := a.mobileRoutes()
		mobileSpec := openAPI(mobile, version.Version, MobilePrefix)
		r.Route(MobilePrefix, func(api chi.Router) {
			for _, rt := range mobile {
				api.Method(rt.Method, rt.Path, a.handler(rt))
			}
			api.Get("/openapi.json", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, mobileSpec) })
		})
	}
	if d.Relays != nil {
		// Relay webhooks authenticate by signature, not session or origin.
		r.Post("/hooks/provider/{kind}/{id}", func(w http.ResponseWriter, req *http.Request) {
			d.Relays.HandleWebhook(w, req, chi.URLParam(req, "kind"), chi.URLParam(req, "id"), clientIP(req, d.TrustedProxies))
		})
	}
	if d.InboundHTTP != nil {
		// Authenticated by the shared secret, not session or origin.
		r.Post("/hooks/inbound", d.InboundHTTP.ServeHTTP)
	}
	if d.Control != nil {
		d.Control.Mount(r)
	}
	if d.JMAP != nil && d.Auth != nil {
		d.JMAP.Mount(r, jmap.HTTPOptions{
			Auth: d.Auth, SessionCookie: sessionCookie,
			ClientIP:      func(req *http.Request) string { return clientIP(req, d.TrustedProxies) },
			WorkspaceHost: func(host string) bool { return d.Tenants != nil && d.Tenants.IsWorkspaceHost(host) },
		})
	}
	if d.SSO != nil {
		r.Mount("/scim/v2", d.SSO.SCIMHandler(func(req *http.Request) string { return clientIP(req, d.TrustedProxies) }))
	}
	if d.MCP != nil {
		// API keys and OAuth tokens (Bearer), so no cookie and no
		// same-origin check; the handler refuses other sites' browsers by
		// their Origin.
		r.Handle(mcp.Path, d.MCP)
		if d.Auth != nil {
			a.mountOAuth(r)
		}
	}
	if d.DAV != nil && d.Auth != nil {
		d.DAV.Mount(r, dav.Options{Auth: d.Auth, ClientIP: func(req *http.Request) string { return clientIP(req, d.TrustedProxies) }})
	}
	r.HandleFunc("/api/*", func(w http.ResponseWriter, req *http.Request) {
		a.writeError(w, req, apperr.ErrNotFound)
	})

	if d.Web != nil {
		r.NotFound(a.setupGate(spa(d.Web)).ServeHTTP)
	} else {
		r.NotFound(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/" {
				http.NotFound(w, req)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte("Mailsail is running. This binary was built without the web frontend (build with -tags embedweb).\n"))
		})
	}
	return r
}

// mtaSTSPolicy serves https://mta-sts.<domain>/.well-known/mta-sts.txt
// for verified domains (RFC 8461 §3.3). Other requests to an mta-sts host
// fall through to the usual routes.
func mtaSTSPolicy(d Deps) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path != domain.MTASTSWellKnown || !strings.HasPrefix(strings.ToLower(req.Host), "mta-sts.") ||
				(req.Method != http.MethodGet && req.Method != http.MethodHead) {
				next.ServeHTTP(w, req)
				return
			}
			policy, err := d.Domains.PolicyForHost(req.Context(), req.Host)
			if errors.Is(err, apperr.ErrNotFound) {
				http.NotFound(w, req)
				return
			}
			if err != nil {
				d.Logger.WarnContext(req.Context(), "mta-sts policy", "host", req.Host, "error", err)
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Cache-Control", "max-age=300")
			_, _ = w.Write([]byte(policy))
		})
	}
}

func readyz(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		ctx, cancel := context.WithTimeout(req.Context(), readyTimeout)
		defer cancel()

		type result struct {
			name string
			err  error
		}
		results := make(chan result, len(d.Ready))
		for _, c := range d.Ready {
			go func() { results <- result{c.Name, c.Fn(ctx)} }()
		}
		checks := make(map[string]string, len(d.Ready))
		status := http.StatusOK
		for range d.Ready {
			res := <-results
			if res.err != nil {
				// Details go to the log, not to unauthenticated callers.
				d.Logger.WarnContext(req.Context(), "readiness check failed", "check", res.name, "error", res.err)
				checks[res.name] = "unavailable"
				status = http.StatusServiceUnavailable
			} else {
				checks[res.name] = "ok"
			}
		}
		body := map[string]any{"status": "ok", "checks": checks}
		if status != http.StatusOK {
			body["status"] = "unavailable"
		}
		writeJSON(w, status, body)
	}
}

// setupGate sends every page of a fresh install to the install wizard, and
// keeps the wizard unreachable once setup is done.
func (a *app) setupGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		isPage := !strings.HasPrefix(req.URL.Path, "/assets/") && path.Ext(req.URL.Path) == ""
		if a.d.Tenants != nil && isPage && (req.Method == http.MethodGet || req.Method == http.MethodHead) {
			needs, err := a.d.Tenants.NeedsSetup(req.Context())
			if err != nil {
				a.writeError(w, req, err)
				return
			}
			if needs && req.URL.Path != "/setup" {
				http.Redirect(w, req, "/setup", http.StatusFound)
				return
			}
			if !needs && req.URL.Path == "/setup" {
				http.Redirect(w, req, "/", http.StatusFound)
				return
			}
		}
		next.ServeHTTP(w, req)
	})
}

// serveRobots permits crawling so search engines can read the noindex response
// header on authentication pages. A robots.txt disallow would hide that rule.
func serveRobots(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=300")
	http.ServeContent(w, req, "robots.txt", time.Time{}, strings.NewReader("User-agent: *\nDisallow:\n"))
}

// spa serves the built frontend: real files as-is, everything else falls back
// to index.html so client-side routes work.
func spa(web fs.FS) http.Handler {
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		// The app's root is a sign-in entry point for visitors. Keep auth
		// flows out of search without applying noindex to public booking or
		// share pages that use the same index.html shell.
		switch path.Clean(req.URL.Path) {
		case "/", "/index.html", "/sign-in", "/forgot", "/reset", "/recovery/confirm", "/setup", "/oauth/authorize":
			h.Set("X-Robots-Tag", "noindex")
		}

		name := strings.TrimPrefix(req.URL.Path, "/")
		if st, err := fs.Stat(web, name); name != "" && err == nil && !st.IsDir() {
			if strings.HasPrefix(name, "assets/") {
				// Vite fingerprints everything under assets/.
				h.Set("Cache-Control", "public, max-age=31536000, immutable")
			} else if name == "sw.js" || name == "manifest.json" {
				// The service worker updates as soon as a new one ships.
				h.Set("Cache-Control", "no-cache")
			}
			files.ServeHTTP(w, req)
			return
		}
		// Clients probe well-known addresses and expect no page there.
		if strings.HasPrefix(name, "assets/") || strings.HasPrefix(name, ".well-known/") {
			http.NotFound(w, req)
			return
		}
		h.Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, req, web, "index.html")
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ClientIP returns the caller's address, trusting forwarding headers only
// from the configured proxies.
func (d Deps) ClientIP(r *http.Request) string { return clientIP(r, d.TrustedProxies) }
