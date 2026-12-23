//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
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
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/ai"
	"github.com/mailsail-app/mailsail/internal/aitools"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/backup"
	"github.com/mailsail-app/mailsail/internal/booking"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/calendar/itip"
	"github.com/mailsail-app/mailsail/internal/contacts"
	"github.com/mailsail-app/mailsail/internal/control"
	"github.com/mailsail-app/mailsail/internal/dav"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/domain"
	"github.com/mailsail-app/mailsail/internal/domain/domaintest"
	"github.com/mailsail-app/mailsail/internal/drive"
	"github.com/mailsail-app/mailsail/internal/export"
	"github.com/mailsail-app/mailsail/internal/jmap"
	"github.com/mailsail-app/mailsail/internal/mail/blocklist"
	"github.com/mailsail-app/mailsail/internal/mail/directory"
	"github.com/mailsail-app/mailsail/internal/mail/importer"
	"github.com/mailsail-app/mailsail/internal/mail/inbound"
	"github.com/mailsail-app/mailsail/internal/mail/labels"
	"github.com/mailsail-app/mailsail/internal/mail/msgauth"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
	"github.com/mailsail-app/mailsail/internal/mail/reader"
	"github.com/mailsail-app/mailsail/internal/mail/relay"
	"github.com/mailsail-app/mailsail/internal/mail/rules"
	"github.com/mailsail-app/mailsail/internal/mail/snooze"
	"github.com/mailsail-app/mailsail/internal/mail/subscriptions"
	"github.com/mailsail-app/mailsail/internal/mail/templates"
	"github.com/mailsail-app/mailsail/internal/mcp"
	"github.com/mailsail-app/mailsail/internal/obs"
	"github.com/mailsail-app/mailsail/internal/policy"
	"github.com/mailsail-app/mailsail/internal/push"
	"github.com/mailsail-app/mailsail/internal/queue"
	"github.com/mailsail-app/mailsail/internal/recovery"
	"github.com/mailsail-app/mailsail/internal/secretbox"
	"github.com/mailsail-app/mailsail/internal/sso"
	"github.com/mailsail-app/mailsail/internal/storage"
	"github.com/mailsail-app/mailsail/internal/tenant"
	"github.com/mailsail-app/mailsail/internal/testutil"
	"github.com/mailsail-app/mailsail/internal/vault"
	"github.com/mailsail-app/mailsail/internal/webhook"
)

func TestMain(m *testing.M) { os.Exit(testutil.RunWithPostgres(m)) }

const (
	testOrigin   = "https://mail.test"
	testMailHost = "mx.mail.test"
	testPassword = "correct horse battery staple"
)

var testControlKey = []byte("control-plane-test-key-0123456789abcdef")

// env is a complete server on a fresh database, with a scriptable DNS
// resolver and clock.
type env struct {
	t        *testing.T
	srv      *httptest.Server
	store    *db.Store
	auth     *auth.Service
	domains  *domain.Service
	dns      *domaintest.Resolver
	tenants  *tenant.Service
	routes   []Route
	inbound  *inbound.Service
	sender   *outbound.Service
	relays   *relay.Service
	subs     *subscriptions.Service
	jmap     *jmap.Server
	imports  *importer.Service
	drive    *drive.Service
	control  *control.Service
	recovery *recovery.Service
	booking  *booking.Service
	sso      *sso.Service
	vault    *vault.Service
	webhooks *webhook.Service
	exports  *export.Service
	snoozes  *snooze.Service
	backups  *backup.Service
	blobs    storage.Store
	blobDir  string
	cals     *calendar.Service
	cards    *contacts.Service
	ai       *ai.Service
	sched    *itip.Scheduler
	push     *push.Service
	relayer  *fakePushRelay
	// official is a real push relay in front of a fake APNs.
	official *officialRelay
	// relay is a local SMTP relay that accepts everything.
	relay *testRelay
	// deps are the router's dependencies; origin is the public URL.
	deps    Deps
	handler http.Handler
	origin  string

	mu  sync.Mutex
	now time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWith(t, testOrigin, fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}, "assets/app.js": {Data: []byte("1")}})
}

// newEnvWith is newEnv at another public URL, serving another frontend.
func newEnvWith(t *testing.T, origin string, web fs.FS) *env {
	t.Helper()
	return newEnvAt(t, origin, web, testutil.NewDatabase(t), t.TempDir())
}

// newEnvOn is newEnv over an existing database and blob directory, such as
// one a backup was restored into.
func newEnvOn(t *testing.T, dbURL, blobDir string) *env {
	t.Helper()
	return newEnvAt(t, testOrigin, fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}, "assets/app.js": {Data: []byte("1")}}, dbURL, blobDir)
}

func newEnvAt(t *testing.T, origin string, web fs.FS, dbURL, blobDir string) *env {
	t.Helper()
	ctx := context.Background()
	pool, err := db.Open(ctx, dbURL)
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
	publicURL, _ := url.Parse(origin)
	e := &env{t: t, store: db.NewStore(pool), dns: domaintest.New(), now: time.Now(), origin: origin}
	if e.auth, err = auth.New(e.store, box, publicURL); err != nil {
		t.Fatal(err)
	}
	e.auth.SetClock(e.clock)
	// MAILSAIL_TEST_LOG=1 shows the server's errors while debugging a test
	// (=info for more).
	var logOut io.Writer = io.Discard
	level := slog.LevelError
	if v := os.Getenv("MAILSAIL_TEST_LOG"); v != "" {
		logOut = os.Stderr
		if v == "info" {
			level = slog.LevelInfo
		}
	}
	logger := obs.NewLogger(logOut, level, "json")
	e.domains = domain.New(e.store, box, e.dns, testMailHost, logger)
	e.domains.SetDKIMKeyBits(1024) // fast; production uses 2048

	reg := obs.NewRegistry()
	blobs, err := storage.NewLocal(blobDir)
	e.blobs = blobs
	e.blobDir = blobDir
	if err != nil {
		t.Fatal(err)
	}
	metrics := inbound.NewMetrics(reg)
	e.inbound = inbound.New(e.store, blobs, msgauth.New(e.dns), metrics, logger)
	relays := relay.New(e.store, box, e.inbound, metrics, publicURL, logger)
	e.sender = outbound.New(e.store, blobs, box, relays, outbound.NewMetrics(reg), logger, outbound.Options{})
	relays.SetEventSink(e.sender)
	e.relays = relays
	e.inbound.SetAutoReplier(e.sender)
	e.inbound.SetForwarder(e.sender)
	e.relay = startTestRelay(t)
	e.jmap = jmap.New(e.store, blobs, e.sender, publicURL, logger)
	e.imports = importer.New(e.store, blobs, box, logger)
	e.drive = drive.New(e.store, blobs, box, logger)
	e.drive.SetClock(e.clock)
	e.exports = export.New(e.store, blobs, logger)
	e.exports.TempDir = t.TempDir()
	e.exports.SetClock(e.clock)
	e.backups = backup.NewService(pool, blobs, bytes.Repeat([]byte{3}, 32), "test", logger)
	e.backups.TempDir = t.TempDir()
	e.backups.SetClock(e.clock)
	e.cals = calendar.New(e.store, logger)
	e.snoozes = snooze.New(e.store, logger)
	e.snoozes.SetClock(e.clock)
	e.cards = contacts.New(e.store)
	e.imports.SetTargets(e.cals, e.cards, e.drive)
	mailReader := reader.New(e.store, blobs)
	blocks := blocklist.New(e.store)
	e.subs = subscriptions.New(e.store, e.sender, blocks, logger)
	e.sched = itip.New(e.cals, e.sender, logger)
	e.sched.SetMessages(mailReader)
	e.inbound.SetScheduling(e.sched)
	e.relayer = startFakePushRelay(t)
	e.official = startOfficialRelay(t)
	e.push = push.New(e.store, []string{e.relayer.URL(), e.official.URL()}, logger, reg)
	e.push.SetAvatars(e.jmap.MessageAvatar)
	if vk, err := push.DeriveVAPIDKey(bytes.Repeat([]byte{9}, 32)); err != nil {
		t.Fatal(err)
	} else if err := e.push.SetWebPush(vk, "https://mail.example.test"); err != nil {
		t.Fatal(err)
	}
	e.inbound.SetPusher(e.push)
	e.webhooks = webhook.New(e.store, box, blobs, logger)
	e.webhooks.SetMailer(e.sender)
	e.inbound.SetEvents(e.webhooks)
	e.sender.SetEvents(e.webhooks)
	hubCtx, stopHub := context.WithCancel(context.Background())
	t.Cleanup(stopHub)
	go e.jmap.Hub().Run(hubCtx)
	q, err := queue.New(pool, logger, reg, queue.Config{Register: []func(*river.Workers){e.inbound.Register, e.sender.Register, e.imports.Register, e.cals.Register, e.push.RegisterWorkers, e.exports.Register, e.webhooks.Register, e.snoozes.Register, e.backups.Register}})
	if err != nil {
		t.Fatal(err)
	}
	e.inbound.SetQueue(q)
	e.sender.SetQueue(q)
	e.imports.SetQueue(q)
	e.exports.SetQueue(q)
	e.backups.SetQueue(q)
	e.push.SetQueue(q)
	e.webhooks.SetQueue(q)
	if err := q.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = q.Stop(c)
	})

	dir := directory.New(e.store)
	dir.SetEvents(e.webhooks)
	e.tenants = tenant.New(e.store)
	e.tenants.SetEvents(e.webhooks)
	e.domains.SetEvents(e.webhooks)
	deps := Deps{
		Logger:         logger,
		Registry:       reg,
		Web:            web,
		PublicURL:      publicURL,
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128")},
		Auth:           e.auth,
		Tenants:        e.tenants,
		Domains:        e.domains,
		Directory:      dir,
		Reader:         mailReader,
		Relays:         relays,
		InboundHTTP:    e.inbound.NewHTTPReceiver(testInboundSecret, "mx.test", 1<<20),
		Sender:         e.sender,
		JMAP:           e.jmap,
		Rules:          rules.New(e.store),
		Imports:        e.imports,
		DAV:            dav.New(e.store, e.cals, e.cards, logger),
		Calendars:      e.cals,
		Scheduler:      e.sched,
		Blocklist:      blocks,
		Subscriptions:  e.subs,
		Labels:         labels.New(e.store),
		Contacts:       e.cards,
		Push:           e.push,
		Drive:          e.drive,
		Exports:        e.exports,
		Webhooks:       e.webhooks,
		Templates:      templates.New(e.store),
		Backups:        e.backups,
	}
	e.control = control.New(e.store, e.domains, deps.Directory, relays, "hosted.test", logger)
	e.control.SetClock(e.clock)
	e.control.SetStorage(blobs)
	e.recovery = recovery.New(e.store, e.sender, origin, logger)
	e.control.SetRecovery(e.recovery)
	e.control.SetSignInLinks(e.auth)
	e.control.SetNameCheck(e.tenants.CheckName)
	deps.Workspaces = e.control
	deps.Recovery = e.recovery
	toolbox := aitools.New(e.store, mailReader, e.jmap, e.cals, e.sender)
	e.ai = ai.New(e.store, box, toolbox, logger)
	e.ai.SetClock(e.clock)
	deps.AI = e.ai
	deps.MCP = mcp.New(mcp.Options{Auth: e.auth, Tools: toolbox, Logger: logger, PublicURL: publicURL, ClientIP: deps.ClientIP, WorkspaceHost: e.tenants.IsWorkspaceHost})
	e.booking = booking.New(e.store, e.cals, e.sender, e.tenants, origin, []byte("booking-form-test-key"), logger)
	deps.Booking = e.booking
	e.sso = sso.New(e.store, box, e.auth, publicURL, logger)
	e.sso.SetDirectory(dir)
	e.sso.SetEvents(e.webhooks)
	e.sso.SetClock(e.clock)
	e.auth.SetSSOPolicy(e.sso.Required)
	deps.SSO = e.sso
	e.vault = vault.New(e.store, blobs, logger)
	e.vault.SetClock(e.clock)
	deps.Vault = e.vault
	deps.Policy = policy.New(e.store)
	deps.Policy.SetSSOPolicy(e.sso.Required)
	e.auth.SetSecondFactorPolicy(deps.Policy.SecondFactor)
	dir.SetDelegationPolicy(deps.Policy.DelegationAllowed)
	e.drive.SetLinkPolicy(deps.Policy.LinksAllowed)
	e.sender.SetContentCheck(func(ctx context.Context, tenantID uuid.UUID, m outbound.Outgoing) error {
		return deps.Policy.CheckOutgoing(ctx, tenantID, policy.Outgoing(m))
	})
	deps.Control = control.NewHandler(e.control, testControlKey, deps.ClientIP)
	e.deps = deps
	e.routes = (&app{d: deps}).routes()
	e.handler = NewRouter(deps)
	e.srv = httptest.NewServer(e.handler)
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
	// bearer, when set, is sent as Authorization: Bearer (device keys).
	bearer string
	// host, when set, replaces the request's Host header.
	host string
}

func (e *env) client() *client {
	return &client{e: e, cookies: map[string]string{}, ip: "203.0.113.10", origin: e.origin}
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
	contentType := "application/json"
	if b, ok := body.([]byte); ok {
		rd, contentType = bytes.NewReader(b), "application/octet-stream"
	} else if body != nil {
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
		req.Header.Set("Content-Type", contentType)
	}
	if c.host != "" {
		req.Host = c.host
	}
	if c.origin != "" && method != http.MethodGet {
		req.Header.Set("Origin", c.origin)
	}
	req.Header.Set("X-Forwarded-For", c.ip)
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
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

// verifyDomain adds a domain and makes it pass its DNS checks, so it can
// receive mail.
func (e *env) verifyDomain(admin *client, name string) domain.View {
	e.t.Helper()
	v := e.addDomain(admin, name)
	e.publishDNS(v)
	admin.post("/admin/domains/"+v.ID.String()+"/check", nil).want(200).decode(&v)
	if v.VerifiedAt == nil {
		e.t.Fatalf("domain %s did not verify", name)
	}
	return v
}

// deliver receives raw for the given addresses, as if over SMTP, and waits
// until it is filed.
func (e *env) deliver(raw string, to ...string) {
	e.t.Helper()
	ctx := context.Background()
	var rcpts []inbound.Recipient
	for _, a := range to {
		r, err := e.inbound.Resolve(ctx, a)
		if err != nil {
			e.t.Fatalf("resolve %s: %v", a, err)
		}
		rcpts = append(rcpts, r)
	}
	var before int
	_ = e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM messages`).Scan(&before)
	if err := e.inbound.Accept(ctx, inbound.Envelope{Source: inbound.SourceSMTP, Recipients: rcpts}, []byte(raw)); err != nil {
		e.t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		var n int
		_ = e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM messages`).Scan(&n)
		if n > before {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatal("message not filed")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
