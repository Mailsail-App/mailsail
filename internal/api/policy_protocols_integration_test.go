//go:build integration

package api

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-sasl"
)

// rawDo sends a request with an Authorization header of its own and
// returns the status and body.
func rawDo(t *testing.T, e *env, method, path, authz string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", authz)
	if method == "PROPFIND" {
		req.Header.Set("Depth", "0")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

func basic(user, pass string) string {
	req, _ := http.NewRequest("GET", "/", nil)
	req.SetBasicAuth(user, pass)
	return req.Header.Get("Authorization")
}

// wantRefused checks a refusal that names two-step sign-in.
func wantRefused(t *testing.T, what string, status int, body string) {
	t.Helper()
	if status != http.StatusForbidden || !strings.Contains(body, "two-step sign-in") {
		t.Errorf("%s: got %d %s, want 403 asking for two-step sign-in", what, status, body)
	}
}

// Requiring two-step sign-in holds for every way in, not only the web app:
// app passwords made before the policy (IMAP, SMTP, JMAP, CalDAV), API
// keys (JMAP, MCP), phones and the web session over JMAP all stop until
// the person sets it up.
func TestRequire2FAEveryWayIn(t *testing.T) {
	w := newIMAPWorld(t)
	e, owner := w.e, w.owner
	smtpAddr := startSubmission(t, w)
	ana, anaM := e.member(owner, "ana@northquay.co", "member")
	owner.post("/admin/mailboxes", map[string]any{"address": "ana@northquay.co", "type": "personal", "user_id": anaM.ID}).want(200)

	// Before the policy, Ana sets up a mail app, a script and a phone.
	var pw struct{ Secret string }
	ana.post("/account/app-passwords", map[string]string{"name": "Thunderbird"}).want(200).decode(&pw)
	key := newKey(ana, map[string]any{"name": "script", "scope": "mail"})
	phone := e.signInDevice("ana@northquay.co", "Ana's iPhone")

	imapLogin := func(user, pass string) error {
		t.Helper()
		c, err := imapclient.DialInsecure(w.addr, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		return c.Login(user, pass).Wait()
	}
	smtpAuth := func(user, pass string) error {
		t.Helper()
		return smtpDial(t, smtpAddr).Auth(sasl.NewPlainClient("", user, pass))
	}
	if err := imapLogin("ana@northquay.co", pw.Secret); err != nil {
		t.Fatalf("IMAP before the policy: %v", err)
	}
	if err := smtpAuth("ana@northquay.co", pw.Secret); err != nil {
		t.Fatalf("SMTP before the policy: %v", err)
	}
	if st, body := rawDo(t, e, "GET", "/.well-known/jmap", basic("ana@northquay.co", pw.Secret)); st != 200 {
		t.Fatalf("JMAP before the policy: %d %s", st, body)
	}

	turnOnTOTP(t, e, owner)
	owner.do("PUT", "/admin/security", map[string]any{"require_2fa": true, "external_links": true, "delegation": true}).want(200)

	// IMAP and SMTP with the app password.
	err := imapLogin("ana@northquay.co", pw.Secret)
	var ie *imap.Error
	if !errors.As(err, &ie) || ie.Code != imap.ResponseCodeAuthorizationFailed || !strings.Contains(ie.Text, "two-step sign-in") {
		t.Errorf("IMAP: %v, want NO [AUTHORIZATIONFAILED] about two-step sign-in", err)
	}
	if err := smtpAuth("ana@northquay.co", pw.Secret); smtpCode(err) != 535 || !strings.Contains(err.Error(), "two-step sign-in") {
		t.Errorf("SMTP: %v, want 535 about two-step sign-in", err)
	}
	// JMAP with the app password, the API key, the web session and the
	// phone's key.
	st, body := rawDo(t, e, "GET", "/.well-known/jmap", basic("ana@northquay.co", pw.Secret))
	wantRefused(t, "JMAP app password", st, body)
	st, body = rawDo(t, e, "GET", "/.well-known/jmap", "Bearer "+key)
	wantRefused(t, "JMAP API key", st, body)
	st, body = rawDo(t, e, "GET", "/.well-known/jmap", "Bearer "+phone.Token)
	wantRefused(t, "JMAP phone", st, body)
	if r := ana.get("!/.well-known/jmap"); r.Status != 403 || !strings.Contains(string(r.Body), "two-step sign-in") {
		t.Errorf("JMAP web session: %d %s", r.Status, r.Body)
	}
	// CalDAV and CardDAV.
	st, body = rawDo(t, e, "PROPFIND", "/dav/", basic("ana@northquay.co", pw.Secret))
	if st != 403 {
		t.Errorf("DAV app password: %d %s", st, body)
	}
	st, body = rawDo(t, e, "PROPFIND", "/dav/", "Bearer "+phone.Token)
	if st != 403 {
		t.Errorf("DAV phone: %d %s", st, body)
	}
	// MCP.
	if r := e.mcpClient(key).c.post("!/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}); r.Status != 403 ||
		!strings.Contains(string(r.Body), "two-step sign-in") {
		t.Errorf("MCP: %d %s", r.Status, r.Body)
	}
	// Phones: the app's own API refuses too, and a new phone cannot sign
	// in.
	phone.get(MobilePrefix+"/me").wantError(403, "two_factor_required")
	e.client().post(MobilePrefix+"/login", map[string]any{"email": "ana@northquay.co", "password": testPassword,
		"device": map[string]string{"name": "Ana's iPad", "platform": "ios", "model": "iPad", "app_version": "1.0"}}).
		wantError(403, "two_factor_required")

	// The owner, who has two-step sign-in, keeps their mail app.
	if err := imapLogin("owner@northquay.co", w.secret); err != nil {
		t.Errorf("owner's IMAP: %v", err)
	}
	// A wrong app password is still just wrong.
	if err := imapLogin("ana@northquay.co", "msp_wrong"); !errors.As(err, &ie) || ie.Code != imap.ResponseCodeAuthenticationFailed {
		t.Errorf("wrong app password: %v", err)
	}

	// Once Ana turns it on, everything she set up works again.
	turnOnTOTP(t, e, ana)
	if err := imapLogin("ana@northquay.co", pw.Secret); err != nil {
		t.Errorf("IMAP after setting up: %v", err)
	}
	if err := smtpAuth("ana@northquay.co", pw.Secret); err != nil {
		t.Errorf("SMTP after setting up: %v", err)
	}
	for what, authz := range map[string]string{"app password": basic("ana@northquay.co", pw.Secret), "API key": "Bearer " + key, "phone": "Bearer " + phone.Token} {
		if st, body := rawDo(t, e, "GET", "/.well-known/jmap", authz); st != 200 {
			t.Errorf("JMAP %s after setting up: %d %s", what, st, body)
		}
	}
	ana.get("!/.well-known/jmap").want(200)
	phone.get(MobilePrefix + "/me").want(200)
}

// A phone that must set up two-step sign-in can still sign itself out.
func TestRequire2FAPhoneSignsOut(t *testing.T) {
	w := newJMAPWorld(t)
	e, owner := w.e, w.owner
	_, anaM := e.member(owner, "ana@northquay.co", "member")
	owner.post("/admin/mailboxes", map[string]any{"address": "ana@northquay.co", "type": "personal", "user_id": anaM.ID}).want(200)
	phone := e.signInDevice("ana@northquay.co", "Ana's iPhone")
	turnOnTOTP(t, e, owner)
	owner.do("PUT", "/admin/security", map[string]any{"require_2fa": true, "external_links": true, "delegation": true}).want(200)
	phone.get(MobilePrefix+"/me").wantError(403, "two_factor_required")
	phone.do("DELETE", MobilePrefix+"/device", nil).want(204)
	phone.get(MobilePrefix+"/me").wantError(401, "device_signed_out")
}

// Where the workspace signs people in only through its identity provider,
// the provider's two-step sign-in counts for the app passwords people make;
// where single sign-on is only offered, it does not.
func TestRequire2FAWithSSO(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	e.verifyDomain(owner, "northquay.co")
	e.member(owner, "ana@northquay.co", "member")
	idp := newFakeIdP(t)
	owner.do("PUT", "/admin/sso", map[string]any{"issuer": idp.srv.URL, "client_id": "mailsail", "client_secret": "s3cret", "enforced": true}).want(200)

	ana := e.client()
	wantSSORedirect(t, idp.signIn(ana, "ana@northquay.co", idpLogin{verified: true}), "/")
	var pw struct{ Secret string }
	ana.post("/account/app-passwords", map[string]string{"name": "Apple Mail"}).want(200).decode(&pw)

	turnOnTOTP(t, e, owner)
	owner.do("PUT", "/admin/security", map[string]any{"require_2fa": true, "external_links": true, "delegation": true}).want(200)
	if st, body := rawDo(t, e, "PROPFIND", "/dav/", basic("ana@northquay.co", pw.Secret)); st != 207 {
		t.Fatalf("app password with enforced single sign-on: %d %s", st, body)
	}

	// Single sign-on offered but not required: passwords still sign in, so
	// the app password needs two-step sign-in of its own.
	owner.do("PUT", "/admin/sso", map[string]any{"issuer": idp.srv.URL, "client_id": "mailsail"}).want(200)
	st, body := rawDo(t, e, "PROPFIND", "/dav/", basic("ana@northquay.co", pw.Secret))
	if st != 403 {
		t.Fatalf("app password with optional single sign-on: %d %s", st, body)
	}
}
