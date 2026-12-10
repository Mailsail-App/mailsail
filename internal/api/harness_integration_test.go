//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/domain"
	"github.com/mailsail-app/mailsail/internal/domain/domaintest"
	"github.com/mailsail-app/mailsail/internal/mail/directory"
	"github.com/mailsail-app/mailsail/internal/obs"
	"github.com/mailsail-app/mailsail/internal/secretbox"
	"github.com/mailsail-app/mailsail/internal/tenant"
	"github.com/mailsail-app/mailsail/internal/testutil"
)

func TestMain(m *testing.M) { os.Exit(testutil.RunWithPostgres(m)) }

const (
	testOrigin   = "https://mail.test"
	testMailHost = "mx.mail.test"
	testPassword = "correct horse battery staple"
)

// env is a complete server on a fresh database, with a scriptable DNS
// resolver and clock.
type env struct {
	t       *testing.T
	srv     *httptest.Server
	store   *db.Store
	auth    *auth.Service
	domains *domain.Service
	dns     *domaintest.Resolver
	routes  []Route

	mu  sync.Mutex
	now time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	pool, err := db.Open(ctx, testutil.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	box, err := secretbox.New(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	publicURL, _ := url.Parse(testOrigin)
	e := &env{t: t, store: db.NewStore(pool), dns: domaintest.New(), now: time.Now()}
	if e.auth, err = auth.New(e.store, box, publicURL); err != nil {
		t.Fatal(err)
	}
	e.auth.SetClock(e.clock)
	logger := obs.NewLogger(io.Discard, slog.LevelError, "json")
	e.domains = domain.New(e.store, box, e.dns, testMailHost, logger)
	e.domains.SetDKIMKeyBits(1024) // fast; production uses 2048

	deps := Deps{
		Logger:         logger,
		Registry:       obs.NewRegistry(),
		Web:            fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}, "assets/app.js": {Data: []byte("1")}},
		PublicURL:      publicURL,
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128")},
		Auth:           e.auth,
		Tenants:        tenant.New(e.store),
		Domains:        e.domains,
		Directory:      directory.New(e.store),
	}
	e.routes = (&app{d: deps}).routes()
	e.srv = httptest.NewServer(NewRouter(deps))
	t.Cleanup(e.srv.Close)
	return e
}

func (e *env) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *env) advance(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = e.now.Add(d)
}

// client is a browser stand-in with its own cookies and source IP.
type client struct {
	e       *env
	cookies map[string]string
	ip      string
	origin  string
}

func (e *env) client() *client {
	return &client{e: e, cookies: map[string]string{}, ip: "203.0.113.10", origin: testOrigin}
}

type response struct {
	t      *testing.T
	Status int
	Body   []byte
	Header http.Header
}

// code is the machine-readable error code of an error response.
func (r *response) code() string {
	var body errorBody
	_ = json.Unmarshal(r.Body, &body)
	return body.Error.Code
}

func (r *response) decode(v any) {
	r.t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		r.t.Fatalf("decode %s: %v", r.Body, err)
	}
}

func (r *response) want(status int) *response {
	r.t.Helper()
	if r.Status != status {
		r.t.Fatalf("status = %d, want %d; body: %s", r.Status, status, r.Body)
	}
	return r
}

func (r *response) wantError(status int, code string) {
	r.t.Helper()
	if r.Status != status || r.code() != code {
		r.t.Fatalf("got %d %q, want %d %q; body: %s", r.Status, r.code(), status, code, r.Body)
	}
}

func (c *client) do(method, path string, body any) *response {
	c.e.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			c.e.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	// Paths are relative to /api/v1; a leading "!" marks a raw server path.
	target := path
	if !strings.HasPrefix(path, "/api/") && !strings.HasPrefix(path, "!") {
		target = "/api/v1" + path
	}
	target = strings.TrimPrefix(target, "!")
	req, err := http.NewRequest(method, c.e.srv.URL+target, rd)
	if err != nil {
		c.e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.origin != "" && method != http.MethodGet {
		req.Header.Set("Origin", c.origin)
	}
	req.Header.Set("X-Forwarded-For", c.ip)
	for k, v := range c.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := noRedirect.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer res.Body.Close()
	for _, ck := range res.Cookies() {
		if ck.MaxAge < 0 || ck.Value == "" {
			delete(c.cookies, ck.Name)
		} else {
			c.cookies[ck.Name] = ck.Value
		}
	}
	raw, _ := io.ReadAll(res.Body)
	return &response{t: c.e.t, Status: res.StatusCode, Body: raw, Header: res.Header}
}

func (c *client) get(path string) *response            { return c.do("GET", path, nil) }
func (c *client) post(path string, body any) *response { return c.do("POST", path, body) }

// page fetches a web page (not an API path).
func (c *client) page(path string) *response { return c.do("GET", "!"+path, nil) }

func (c *client) login(email, password string) *response {
	return c.post("/auth/login", map[string]string{"email": email, "password": password})
}

// setup runs the install wizard and returns the signed-in owner.
func (e *env) setup() *client {
	e.t.Helper()
	c := e.client()
	c.post("/setup", map[string]string{
		"workspace_name": "North Quay", "email": "owner@northquay.co",
		"display_name": "Harriet Chen", "password": testPassword,
	}).want(200)
	return c
}

// member has an admin create a user and returns that user, signed in.
func (e *env) member(admin *client, email, role string) (*client, tenant.Member) {
	e.t.Helper()
	var m tenant.Member
	admin.post("/admin/members", map[string]string{"email": email, "role": role, "password": testPassword}).want(200).decode(&m)
	c := e.client()
	c.login(email, testPassword).want(200)
	return c, m
}

// otherTenant creates a second workspace directly in the database (the
// install wizard only ever creates the first) and returns its signed-in owner.
func (e *env) otherTenant(name, email string) (*client, uuid.UUID) {
	e.t.Helper()
	ctx := context.Background()
	hash, err := auth.HashPassword(testPassword)
	if err != nil {
		e.t.Fatal(err)
	}
	tenantID := uuid.Must(uuid.NewV7())
	if err := e.store.System(ctx, func(q *dbgen.Queries) error {
		if _, err := q.CreateTenant(ctx, dbgen.CreateTenantParams{ID: tenantID, Name: name}); err != nil {
			return err
		}
		_, err := q.CreateUser(ctx, dbgen.CreateUserParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, Email: email, Role: auth.RoleOwner, PasswordHash: hash,
		})
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	c := e.client()
	c.login(email, testPassword).want(200)
	return c, tenantID
}

// publishDNS makes the fake resolver serve every record the domain expects.
func (e *env) publishDNS(v domain.View) {
	for _, rec := range v.Records {
		switch rec.Type {
		case domain.TypeMX:
			e.dns.SetMX(rec.Host, testMailHost+".")
		default:
			e.dns.AddTXT(rec.Host, rec.Expected)
		}
	}
}

func (e *env) addDomain(admin *client, name string) domain.View {
	e.t.Helper()
	var v domain.View
	admin.post("/admin/domains", map[string]string{"name": name}).want(200).decode(&v)
	return v
}

func recordStatuses(v domain.View) map[string]string {
	out := map[string]string{}
	for _, r := range v.Records {
		out[r.Type] = r.Status
	}
	return out
}
