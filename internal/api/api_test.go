package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mailsail-app/mailsail/internal/obs"
)

func newTestRouter(t *testing.T, d Deps) (http.Handler, *bytes.Buffer) {
	t.Helper()
	if _, err := obs.SetupTracing(context.Background(), "test", func(string) string { return "" }); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	d.Logger = obs.NewLogger(&logs, slog.LevelDebug, "json")
	d.Registry = obs.NewRegistry()
	return NewRouter(d), &logs
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func ok(context.Context) error { return nil }

func TestHealthz(t *testing.T) {
	// Liveness must not depend on the database or storage.
	h, _ := newTestRouter(t, Deps{Ready: []Check{{"database", func(context.Context) error { return errors.New("down") }}}})
	rec := get(t, h, "/healthz")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Fatalf("GET /healthz = %d %s", rec.Code, rec.Body)
	}
}

func TestReadyz(t *testing.T) {
	down := func(context.Context) error { return errors.New("dial tcp 10.0.0.5:5432: connection refused") }
	cases := []struct {
		name       string
		db, store  func(context.Context) error
		wantStatus int
		wantChecks map[string]string
	}{
		{"all up", ok, ok, 200, map[string]string{"database": "ok", "storage": "ok"}},
		{"database down", down, ok, 503, map[string]string{"database": "unavailable", "storage": "ok"}},
		{"storage down", ok, down, 503, map[string]string{"database": "ok", "storage": "unavailable"}},
		{"both down", down, down, 503, map[string]string{"database": "unavailable", "storage": "unavailable"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, logs := newTestRouter(t, Deps{Ready: []Check{{"database", tc.db}, {"storage", tc.store}}})
			rec := get(t, h, "/readyz")
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			var body struct {
				Status string            `json:"status"`
				Checks map[string]string `json:"checks"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			for k, v := range tc.wantChecks {
				if body.Checks[k] != v {
					t.Errorf("checks[%s] = %q, want %q", k, body.Checks[k], v)
				}
			}
			if strings.Contains(rec.Body.String(), "10.0.0.5") {
				t.Error("readiness response leaks internal error details")
			}
			if tc.wantStatus == 503 && !strings.Contains(logs.String(), "10.0.0.5") {
				t.Error("failure cause was not logged")
			}
		})
	}
}

func TestReadyzTimesOutSlowChecks(t *testing.T) {
	slow := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	h, _ := newTestRouter(t, Deps{Ready: []Check{{"database", slow}}})
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	ctx, cancel := context.WithCancel(req.Context())
	cancel() // stands in for the 3 s deadline
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req.WithContext(ctx))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestMetricsAndTraceID(t *testing.T) {
	h, logs := newTestRouter(t, Deps{})
	rec := get(t, h, "/healthz")
	traceID := rec.Header().Get("X-Trace-Id")
	if len(traceID) != 32 {
		t.Fatalf("X-Trace-Id = %q", traceID)
	}
	if !strings.Contains(logs.String(), `"trace_id":"`+traceID+`"`) {
		t.Errorf("access log lacks the trace id: %s", logs)
	}

	// An incoming W3C traceparent is continued.
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Header.Set("traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("X-Trace-Id"); got != "0af7651916cd43dd8448eb211c80319c" {
		t.Errorf("trace not continued: X-Trace-Id = %q", got)
	}

	body := get(t, h, "/metrics").Body.String()
	for _, want := range []string{
		`mailsail_http_request_duration_seconds_count{method="GET",route="/healthz",status="200"} 2`,
		"go_goroutines",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics lacks %q", want)
		}
	}
}

func TestAccessLogOmitsQueryString(t *testing.T) {
	h, logs := newTestRouter(t, Deps{})
	get(t, h, "/api/anything?token=supersecret")
	if strings.Contains(logs.String(), "supersecret") {
		t.Fatalf("query string leaked into logs: %s", logs)
	}
}

func TestUnknownAPIRouteIsJSON404(t *testing.T) {
	h, _ := newTestRouter(t, Deps{Web: fstest.MapFS{"index.html": {Data: []byte("<html>")}}})
	rec := get(t, h, "/api/v1/nope")
	if rec.Code != 404 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("GET /api/v1/nope = %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestWithoutEmbeddedFrontend(t *testing.T) {
	h, _ := newTestRouter(t, Deps{})
	if rec := get(t, h, "/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Mailsail is running") {
		t.Fatalf("GET / = %d %s", rec.Code, rec.Body)
	}
	if rec := get(t, h, "/inbox"); rec.Code != 404 {
		t.Fatalf("GET /inbox = %d, want 404", rec.Code)
	}
}

func TestSPA(t *testing.T) {
	web := fstest.MapFS{
		"index.html":        {Data: []byte("<html>app</html>")},
		"assets/app-abc.js": {Data: []byte("console.log(1)")},
	}
	h, _ := newTestRouter(t, Deps{Web: web})

	for _, path := range []string{"/", "/mail/inbox"} {
		rec := get(t, h, path)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "app") {
			t.Fatalf("GET %s = %d %q", path, rec.Code, rec.Body)
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") || strings.Contains(csp, "unsafe") {
			t.Errorf("GET %s: CSP = %q", path, csp)
		}
		if rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("GET %s: index must not be cached", path)
		}
	}

	rec := get(t, h, "/assets/app-abc.js")
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("asset: %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("asset lacks nosniff")
	}
	if rec := get(t, h, "/assets/missing.js"); rec.Code != 404 {
		t.Fatalf("missing asset = %d, want 404", rec.Code)
	}

	post := httptest.NewRecorder()
	h.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/mail/inbox", nil))
	if post.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST to SPA route = %d, want 405", post.Code)
	}
}

func TestAuthenticationPagesNoIndex(t *testing.T) {
	h, _ := newTestRouter(t, Deps{Web: fstest.MapFS{
		"index.html":        {Data: []byte("<html>app</html>")},
		"assets/app-abc.js": {Data: []byte("console.log(1)")},
	}})
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for _, target := range []string{
			"/", "/sign-in", "/sign-in?add", "/forgot", "/forgot/",
			"/reset?token=example", "/recovery/confirm?token=example",
			"/setup", "/oauth/authorize?client_id=example",
		} {
			t.Run(method+" "+target, func(t *testing.T) {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200", rec.Code)
				}
				if got := rec.Header().Get("X-Robots-Tag"); got != "noindex" {
					t.Errorf("X-Robots-Tag = %q, want noindex", got)
				}
				if method == http.MethodGet && rec.Body.String() != "<html>app</html>" {
					t.Errorf("app body changed: %q", rec.Body.String())
				}
				if method == http.MethodHead && rec.Body.Len() != 0 {
					t.Error("HEAD returned a body")
				}
			})
		}
	}
	// The direct index URL redirects to /, which also carries noindex.
	if rec := get(t, h, "/index.html"); rec.Code != http.StatusMovedPermanently || rec.Header().Get("X-Robots-Tag") != "noindex" {
		t.Fatalf("index redirect: status = %d, headers = %v", rec.Code, rec.Header())
	}
	for _, target := range []string{"/book/alex/intro", "/s/example", "/assets/app-abc.js"} {
		rec := get(t, h, target)
		if rec.Code != http.StatusOK || rec.Header().Get("X-Robots-Tag") != "" {
			t.Errorf("GET %s: status = %d, X-Robots-Tag = %q", target, rec.Code, rec.Header().Get("X-Robots-Tag"))
		}
	}
}

func TestRobotsTxt(t *testing.T) {
	for _, embedded := range []bool{false, true} {
		d := Deps{}
		if embedded {
			d.Web = fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}}
		}
		h, _ := newTestRouter(t, d)
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(method, "/robots.txt", nil))
			if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
				t.Fatalf("embedded=%v, %s /robots.txt: status = %d, Content-Type = %q", embedded, method, rec.Code, rec.Header().Get("Content-Type"))
			}
			if method == http.MethodGet && rec.Body.String() != "User-agent: *\nDisallow:\n" {
				t.Errorf("robots must permit crawling to read noindex, got %q", rec.Body.String())
			}
			if method == http.MethodHead && rec.Body.Len() != 0 {
				t.Error("HEAD /robots.txt returned a body")
			}
		}
	}
}

func TestRecovererReturns500(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	h := recoverer(logger)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("kaboom") }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != 500 {
		t.Fatalf("status = %d", rec.Code)
	}
	if body, _ := io.ReadAll(rec.Body); strings.Contains(string(body), "kaboom") {
		t.Error("panic value leaked to the client")
	}
	if !strings.Contains(logs.String(), "kaboom") {
		t.Error("panic was not logged")
	}
}
