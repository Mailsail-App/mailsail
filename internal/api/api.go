// Package api assembles the HTTP surface: health probes, metrics, the REST
// API and the web frontend.
package api

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/mailsail-app/mailsail/internal/obs"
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
}

const readyTimeout = 3 * time.Second

// NewRouter builds the root HTTP handler.
func NewRouter(d Deps) http.Handler {
	r := chi.NewRouter()
	r.Use(observe(d.Logger, obs.NewHTTPMetrics(d.Registry)))
	r.Use(recoverer(d.Logger))

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/readyz", readyz(d))
	r.Method(http.MethodGet, "/metrics", promhttp.HandlerFor(d.Registry, promhttp.HandlerOpts{}))

	r.HandleFunc("/api/*", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
	})

	if d.Web != nil {
		r.NotFound(spa(d.Web).ServeHTTP)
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

		name := strings.TrimPrefix(req.URL.Path, "/")
		if st, err := fs.Stat(web, name); name != "" && err == nil && !st.IsDir() {
			if strings.HasPrefix(name, "assets/") {
				// Vite fingerprints everything under assets/.
				h.Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			files.ServeHTTP(w, req)
			return
		}
		if strings.HasPrefix(name, "assets/") {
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
