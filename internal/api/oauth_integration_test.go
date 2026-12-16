//go:build integration

package api

import (
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// oauthApp is an app that connects to /mcp by OAuth.
type oauthApp struct {
	e            *env
	ID, Secret   string
	redirect     string
	verifier     string
	basic        bool
	access, next string // its tokens
}

func (e *env) oauthApp(method string) *oauthApp {
	e.t.Helper()
	o := &oauthApp{e: e, redirect: "https://app.example/cb?keep=1", verifier: strings.Repeat("v", 50), basic: method == "client_secret_basic"}
	var out struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		Method       string `json:"token_endpoint_auth_method"`
	}
	// Metadata this server does not know is ignored.
	body := map[string]any{"client_name": "Grok", "redirect_uris": []string{o.redirect}, "logo_uri": "https://app.example/l.png"}
	if method != "" {
		body["token_endpoint_auth_method"] = method
	}
	c := e.client()
	c.origin = ""
	c.post("!/oauth/register", body).want(201).decode(&out)
	if out.ClientID == "" || (method == "none") != (out.ClientSecret == "") {
		e.t.Fatalf("registered %+v", out)
	}
	o.ID, o.Secret = out.ClientID, out.ClientSecret
	return o
}

func (o *oauthApp) request() map[string]any {
	sum := sha256.Sum256([]byte(o.verifier))
	return map[string]any{
		"client_id": o.ID, "redirect_uri": o.redirect, "response_type": "code", "scope": "mail mail:read openid offline_access",
		"state": "s&1", "code_challenge": base64.RawURLEncoding.EncodeToString(sum[:]), "code_challenge_method": "S256",
		"resource": o.e.origin + "/mcp",
	}
}

func with(m map[string]any, kv ...any) map[string]any {
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

// approve has the user allow the app, and returns the code it gets.
func (o *oauthApp) approve(c *client, userID any, kv ...any) string {
	o.e.t.Helper()
	var out struct{ URL string }
	c.post("/oauth/decide", with(with(o.request(), "user_id", userID, "mail", "mail:draft", "calendar", "calendar:read"), kv...)).want(200).decode(&out)
	u, err := url.Parse(out.URL)
	if err != nil || !strings.HasPrefix(out.URL, o.redirect+"&") || u.Query().Get("state") != "s&1" || u.Query().Get("iss") != o.e.origin || u.Query().Get("keep") != "1" {
		o.e.t.Fatalf("sent to %s", out.URL)
	}
	return u.Query().Get("code")
}

// form posts to an endpoint for programs.
func (o *oauthApp) form(path string, kv ...string) *response {
	o.e.t.Helper()
	f := url.Values{}
	for i := 0; i < len(kv); i += 2 {
		f.Set(kv[i], kv[i+1])
	}
	if !o.basic {
		f.Set("client_id", o.ID)
		if o.Secret != "" {
			f.Set("client_secret", o.Secret)
		}
	}
	req, _ := http.NewRequest("POST", o.e.srv.URL+path, strings.NewReader(f.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if o.basic {
		req.SetBasicAuth(o.ID, o.Secret)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		o.e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return &response{t: o.e.t, Status: res.StatusCode, Body: b, Header: res.Header}
}

func (o *oauthApp) exchange(code string) *response {
	return o.form("/oauth/token", "grant_type", "authorization_code", "code", code, "redirect_uri", o.redirect, "code_verifier", o.verifier, "resource", o.e.origin+"/mcp")
}

func (o *oauthApp) refresh(token string) *response {
	return o.form("/oauth/token", "grant_type", "refresh_token", "refresh_token", token)
}

func (o *oauthApp) accept(r *response) {
	o.e.t.Helper()
	var t struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Type    string `json:"token_type"`
		Expires int    `json:"expires_in"`
		Scope   string `json:"scope"`
	}
	r.want(200).decode(&t)
	if t.Type != "Bearer" || t.Expires != 3600 || t.Access == "" || t.Refresh == "" || t.Scope == "" || r.Header.Get("Cache-Control") != "no-store" {
		o.e.t.Fatalf("tokens %s %v", r.Body, r.Header)
	}
	o.access, o.next = t.Access, t.Refresh
}

func (r *response) wantOAuth(status int, code string) {
	r.t.Helper()
	var e struct{ Error string }
	r.decode(&e)
	if r.Status != status || e.Error != code {
		r.t.Fatalf("got %d %s, want %d %s", r.Status, r.Body, status, code)
	}
}

// works reports whether the token is accepted at /mcp.
func (o *oauthApp) works(token string) bool {
	o.e.t.Helper()
	c := o.e.client()
	c.bearer, c.origin = token, ""
	s := c.post("!/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}).Status
	if s != 200 && s != 401 {
		o.e.t.Fatalf("ping: %d", s)
	}
	return s == 200
}

// From only the /mcp address to reading mail, for each kind of client.
func TestOAuthFlow(t *testing.T) {
	w := newJMAPWorld(t)
	e, owner := w.e, w.owner

	// The 401 leads to the metadata, and that to the endpoints.
	anon := e.client()
	anon.origin = ""
	for _, res := range []*response{anon.get("!/mcp"), anon.post("!/mcp", map[string]any{})} {
		h := res.want(401).Header.Get("WWW-Authenticate")
		if !strings.Contains(h, `resource_metadata="`+e.origin+`/.well-known/oauth-protected-resource/mcp"`) || strings.Contains(h, "error=") {
			t.Fatalf("challenge %s", h)
		}
	}
	var prm struct {
		Resource string
		Servers  []string `json:"authorization_servers"`
	}
	anon.get("!/.well-known/oauth-protected-resource/mcp").want(200).decode(&prm)
	if prm.Resource != e.origin+"/mcp" || !slices.Equal(prm.Servers, []string{e.origin}) {
		t.Fatalf("%+v", prm)
	}
	var meta map[string]any
	anon.get("!/.well-known/oauth-authorization-server").want(200).decode(&meta)
	if meta["issuer"] != e.origin || meta["token_endpoint"] != e.origin+"/oauth/token" || meta["registration_endpoint"] != e.origin+"/oauth/register" || meta["authorization_endpoint"] != e.origin+"/oauth/authorize" {
		t.Fatalf("%+v", meta)
	}

	for _, method := range []string{"none", "client_secret_post", "client_secret_basic", ""} {
		o := e.oauthApp(method)
		o.basic = o.basic || method == ""
		var view oauthRequestView
		owner.post("/oauth/request", o.request()).want(200).decode(&view)
		if view.Name != "Grok" || view.ReturnTo != "app.example" || !slices.Equal(view.Scopes, []string{"mail", "mail:read"}) ||
			len(view.Accounts) != 1 || view.Accounts[0].UserID != w.ownerID || len(view.Accounts[0].Mailboxes) != 1 {
			t.Fatalf("%+v", view)
		}
		o.accept(o.exchange(o.approve(owner, w.ownerID)))
		names := e.mcpClient(o.access).toolNames()
		if !slices.Contains(names, "create_draft") || slices.Contains(names, "send_message") || !slices.Contains(names, "list_events") || slices.Contains(names, "create_event") {
			t.Fatalf("tools %v", names)
		}
		e.mcpClient(o.access).must("list_mailboxes", map[string]any{}, nil)
		first := o.next
		o.accept(o.refresh(o.next))
		if o.next == first || !o.works(o.access) {
			t.Fatal("refresh gave nothing new")
		}
	}

	var apps []struct {
		ID, Name string
		Scopes   []string
		LastUsed *time.Time `json:"last_used_at"`
	}
	owner.get("/account/apps").want(200).decode(&apps)
	if len(apps) != 4 || apps[0].Name != "Grok" || !slices.Equal(apps[0].Scopes, []string{"mail:draft", "calendar:read"}) || apps[0].LastUsed == nil {
		t.Fatalf("%+v", apps)
	}
	// API keys are a list of their own.
	var keys []any
	owner.get("/account/api-keys").want(200).decode(&keys)
	if len(keys) != 0 {
		t.Errorf("keys %v", keys)
	}
}

// What goes wrong, or is meant to.
func TestOAuthRefusals(t *testing.T) {
	w := newJMAPWorld(t)
	e, owner := w.e, w.owner
	o := e.oauthApp("none")
	anon := e.client()

	// Registration.
	for _, uris := range [][]string{nil, {"http://evil.example/cb"}, {"javascript:alert(1)"}, {"https://ok.example/cb", "data:text/html,x"}} {
		anon.post("!/oauth/register", map[string]any{"redirect_uris": uris, "token_endpoint_auth_method": "none"}).wantOAuth(400, "invalid_redirect_uri")
	}
	anon.post("!/oauth/register", map[string]any{"redirect_uris": []string{"https://a.example/"}, "token_endpoint_auth_method": "private_key_jwt"}).wantOAuth(400, "invalid_client_metadata")

	// Requests the page must not act on.
	for _, kv := range [][]any{
		{"redirect_uri", "https://evil.example/cb"}, {"response_type", "token"}, {"code_challenge", ""}, {"code_challenge_method", "plain"},
		{"resource", "https://other.example/mcp"}, {"resource", e.origin + "/api"},
	} {
		bad := with(o.request(), kv...)
		owner.post("/oauth/request", bad).wantError(400, "invalid_oauth_request")
		owner.post("/oauth/decide", with(bad, "user_id", w.ownerID, "mail", "mail:read")).wantError(400, "invalid_oauth_request")
	}
	owner.post("/oauth/request", with(o.request(), "client_id", "3f8e0f9c-0000-4000-8000-000000000000")).wantError(404, "oauth_client_unknown")

	// Only a signed-in account of this browser approves, from this site.
	decide := with(o.request(), "user_id", w.ownerID, "mail", "mail:read")
	var view oauthRequestView
	anon.post("/oauth/request", o.request()).want(200).decode(&view)
	if len(view.Accounts) != 0 {
		t.Errorf("accounts %v", view.Accounts)
	}
	anon.post("/oauth/decide", decide).want(401)
	other, _ := e.member(owner, "ben@northquay.co", "admin")
	other.post("/oauth/decide", decide).want(401)
	owner.origin = "https://evil.example"
	owner.post("/oauth/decide", decide).wantError(403, "cross_site_request")
	owner.origin = e.origin
	owner.post("/oauth/decide", with(decide, "mail", "")).wantError(400, "invalid_scope")
	owner.post("/oauth/decide", with(decide, "mail", "admin")).wantError(400, "invalid_scope")
	owner.post("/oauth/decide", with(decide, "mail", "mail", "mailboxes", []string{"3f8e0f9c-0000-4000-8000-000000000000"})).want(404)

	// Refusing sends the app an error and no code.
	var out struct{ URL string }
	owner.post("/oauth/decide", with(o.request(), "deny", true)).want(200).decode(&out)
	if !strings.HasPrefix(out.URL, o.redirect) || !strings.Contains(out.URL, "error=access_denied") || strings.Contains(out.URL, "code=") {
		t.Errorf("denied: %s", out.URL)
	}

	// Codes: bound to the app, the address and the verifier.
	code := o.approve(owner, w.ownerID)
	thief := e.oauthApp("none")
	thief.exchange(code).wantOAuth(400, "invalid_grant")
	o.form("/oauth/token", "grant_type", "authorization_code", "code", code, "redirect_uri", o.redirect, "code_verifier", strings.Repeat("x", 50)).wantOAuth(400, "invalid_grant")
	o.form("/oauth/token", "grant_type", "authorization_code", "code", code, "redirect_uri", o.redirect).wantOAuth(400, "invalid_grant")
	o.form("/oauth/token", "grant_type", "authorization_code", "code", code, "redirect_uri", "https://app.example/", "code_verifier", o.verifier).wantOAuth(400, "invalid_grant")
	o.form("/oauth/token", "grant_type", "password").wantOAuth(400, "unsupported_grant_type")
	anon.post("!/oauth/token", map[string]any{"grant_type": "authorization_code"}).wantOAuth(400, "invalid_request")
	o.accept(o.exchange(code))
	// Used twice, the code ends what it gave.
	if !o.works(o.access) {
		t.Fatal("the token does not work")
	}
	o.exchange(code).wantOAuth(400, "invalid_grant")
	if o.works(o.access) {
		t.Error("a replayed code left its tokens alive")
	}
	// Codes expire.
	code = o.approve(owner, w.ownerID)
	e.advance(6 * time.Minute)
	o.exchange(code).wantOAuth(400, "invalid_grant")

	// A confidential app needs its secret.
	conf := e.oauthApp("client_secret_post")
	code = conf.approve(owner, w.ownerID)
	secret := conf.Secret
	for _, s := range []string{"", "wrong"} {
		conf.Secret = s
		conf.exchange(code).wantOAuth(401, "invalid_client")
	}
	conf.Secret = secret
	conf.accept(conf.exchange(code))

	// Tokens are for /mcp alone, and a refresh token is not an access token.
	for _, tok := range []string{conf.access, conf.next} {
		c := e.client()
		c.bearer = tok
		c.get("/session").want(200).decode(&struct{}{})
		c.get("/account/apps").want(401)
		c.get("!/.well-known/jmap").want(401)
	}
	if conf.works(conf.next) {
		t.Error("a refresh token opened /mcp")
	}
	if !conf.works(conf.access) {
		t.Error("the access token stopped working")
	}
}

// Expiry, rotation and the ways access ends.
func TestOAuthLifetime(t *testing.T) {
	w := newJMAPWorld(t)
	e, owner := w.e, w.owner
	connect := func() *oauthApp {
		t.Helper()
		o := e.oauthApp("none")
		o.accept(o.exchange(o.approve(owner, w.ownerID)))
		return o
	}

	o := connect()
	old := o.access
	e.advance(61 * time.Minute)
	// Stale tokens are routine: they never lock the address out.
	for range 15 {
		if o.works(old) {
			t.Fatal("an expired access token works")
		}
	}
	first := o.next
	o.accept(o.refresh(first))
	if !o.works(o.access) {
		t.Fatal("no access after a refresh")
	}
	// The answer got lost: the app may ask again at once.
	o.accept(o.refresh(first))
	// Much later, it is somebody else's copy: everything ends.
	e.advance(5 * time.Minute)
	o.refresh(first).wantOAuth(400, "invalid_grant")
	if o.works(o.access) {
		t.Error("a replayed refresh token left the access alive")
	}
	o.refresh(o.next).wantOAuth(400, "invalid_grant")

	// Another app cannot refresh or revoke it.
	o = connect()
	thief := e.oauthApp("none")
	thief.refresh(o.next).wantOAuth(400, "invalid_grant")
	thief.form("/oauth/revoke", "token", o.next).want(200)
	if !o.works(o.access) {
		t.Fatal("another app ended the access")
	}
	o.form("/oauth/revoke", "token", o.next).want(200)
	o.form("/oauth/revoke", "token", "unknown").want(200)
	if o.works(o.access) {
		t.Error("revoked, and still works")
	}

	// Approving an app again replaces its earlier approval.
	o = connect()
	was := o.access
	o.accept(o.exchange(o.approve(owner, w.ownerID, "mail", "mail:read", "mailboxes", []string{w.account})))
	if o.works(was) || !o.works(o.access) {
		t.Error("approved twice")
	}
	var apps []struct{ ID string }
	owner.get("/account/apps").want(200).decode(&apps)
	if len(apps) != 1 {
		t.Fatalf("%d apps", len(apps))
	}
	// The user takes it back.
	owner.do("DELETE", "/account/apps/"+apps[0].ID, nil).want(204)
	if o.works(o.access) {
		t.Error("removed, and still works")
	}
	o.refresh(o.next).wantOAuth(400, "invalid_grant")

	// A suspended member's apps stop; so do all on a new password.
	ben, m := e.member(owner, "ben@northquay.co", "member")
	o = e.oauthApp("none")
	o.accept(o.exchange(o.approve(ben, m.ID)))
	owner.do("PATCH", "/admin/members/"+m.ID.String(), map[string]string{"status": "suspended"}).want(200)
	if o.works(o.access) {
		t.Error("a suspended member's app works")
	}
	o.refresh(o.next).wantOAuth(400, "invalid_grant")
	o = connect()
	owner.post("/account/password", map[string]string{"current_password": testPassword, "new_password": testPassword + "2"}).want(204)
	if o.works(o.access) {
		t.Error("a new password left the app signed in")
	}

	// Cleaning up keeps what is in use.
	o = connect()
	if _, err := e.auth.PurgeExpiredSessions(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !o.works(o.access) {
		t.Error("cleaning up ended a live app")
	}
	if _, err := e.store.Pool().Exec(t.Context(), `UPDATE oauth_tokens SET expires_at = now() - interval '1 second'; UPDATE credentials SET created_at = now() - interval '2 hours';
		UPDATE oauth_clients SET created_at = now() - interval '8 days'; UPDATE oauth_clients SET last_used_at = now() - interval '2 years' WHERE last_used_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.auth.PurgeExpiredSessions(t.Context()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.store.Pool().QueryRow(t.Context(), `SELECT (SELECT count(*) FROM oauth_tokens) + (SELECT count(*) FROM credentials WHERE kind = 'oauth') + (SELECT count(*) FROM oauth_clients)`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d rows left (%v)", n, err)
	}
}

// On a hosted install a workspace's own address works as the resource; the
// approval page is at the public address, with every account of the browser.
func TestOAuthWorkspaceHost(t *testing.T) {
	e := newEnv(t)
	e.tenants.SetHostedDomain("hosted.test")
	e.provision("acme", "ana")
	c := e.client()
	c.host, c.origin = "acme.hosted.test", ""
	if h := c.get("!/mcp").want(401).Header.Get("WWW-Authenticate"); !strings.Contains(h, "//acme.hosted.test/.well-known/oauth-protected-resource/mcp") {
		t.Errorf("challenge %s", h)
	}
	var prm struct {
		Resource string
		Servers  []string `json:"authorization_servers"`
	}
	c.get("!/.well-known/oauth-protected-resource/mcp").want(200).decode(&prm)
	if !strings.HasSuffix(prm.Resource, "//acme.hosted.test/mcp") || !slices.Equal(prm.Servers, []string{e.origin}) {
		t.Errorf("%+v", prm)
	}
	ana := e.client()
	ana.login("ana@acme.hosted.test", testPassword).want(200)
	delete(ana.cookies, sessionCookie) // in use at the workspace's address only
	o := e.oauthApp("none")
	req := with(o.request(), "resource", prm.Resource)
	var view oauthRequestView
	ana.post("/oauth/request", req).want(200).decode(&view)
	if len(view.Accounts) != 1 || view.Accounts[0].Email != "ana@acme.hosted.test" {
		t.Fatalf("%+v", view)
	}
	o.accept(o.exchange(o.approve(ana, view.Accounts[0].UserID, "resource", prm.Resource)))
	if !o.works(o.access) {
		t.Error("no access")
	}
}
