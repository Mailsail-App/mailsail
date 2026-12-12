//go:build integration

package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/control"
	"github.com/mailsail-app/mailsail/internal/mail/outbound/provider"
	"github.com/mailsail-app/mailsail/internal/recovery"
)

var (
	linkToken   = regexp.MustCompile(`token=([A-Za-z0-9_-]{40,})`)
	fromNoReply = regexp.MustCompile(`(?m)^From: "?Mailsail"? <no-reply@[a-z0-9.-]+>\r?$`)
)

// waitLink waits for the n-th message the relay gets for to and returns
// the token in its link.
func (e *env) waitLink(to string, n int) string {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var got []string
		for _, m := range e.relay.messages() {
			if len(m.To) == 1 && m.To[0] == to {
				// Undo quoted-printable before matching.
				got = append(got, strings.NewReplacer("=\r\n", "", "=3D", "=").Replace(string(m.Raw)))
			}
		}
		if len(got) >= n {
			if !fromNoReply.MatchString(got[n-1]) || !strings.Contains(got[n-1], "Auto-Submitted: auto-generated") {
				e.t.Fatalf("system mail headers: %s", got[n-1])
			}
			m := linkToken.FindStringSubmatch(got[n-1])
			if m == nil {
				e.t.Fatalf("no link in: %s", got[n-1])
			}
			return m[1]
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("%d messages to %s, want %d", len(got), to, n)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (e *env) sentTo(to string) int {
	n := 0
	for _, m := range e.relay.messages() {
		if len(m.To) == 1 && m.To[0] == to {
			n++
		}
	}
	return n
}

// A user sets a personal recovery address, confirms it from the link sent
// there, and later resets a forgotten password through it.
func TestRecoveryAddressAndPasswordReset(t *testing.T) {
	w := newJMAPWorld(t)
	e, owner := w.e, w.owner
	const personal = "harriet.personal@example.net"

	var v recovery.View
	owner.get("/account/recovery").want(200).decode(&v)
	if v.Email != "" || v.Verified {
		t.Fatalf("fresh: %+v", v)
	}
	owner.do("PUT", "/account/recovery", map[string]any{"email": personal, "password": "wrong password!"}).wantError(400, "wrong_password")
	owner.do("PUT", "/account/recovery", map[string]any{"email": "owner@northquay.co", "password": testPassword}).wantError(400, "recovery_in_workspace")
	owner.do("PUT", "/account/recovery", map[string]any{"email": "not an address", "password": testPassword}).wantError(400, "invalid_email")
	owner.do("PUT", "/account/recovery", map[string]any{"email": " Harriet.Personal@Example.net", "password": testPassword}).want(200).decode(&v)
	if v.Email != personal || v.Verified || !v.Sent {
		t.Fatalf("set: %+v", v)
	}
	verify := e.waitLink(personal, 1)

	// Until it is confirmed, it cannot be used to reset the password.
	anon := e.client()
	anon.post("/auth/forgot", map[string]string{"email": "owner@northquay.co"}).want(204)
	time.Sleep(300 * time.Millisecond)
	if n := e.sentTo(personal); n != 1 {
		t.Fatalf("reset link sent to an unconfirmed address (%d messages)", n)
	}

	anon.post("/auth/recovery/confirm", map[string]string{"token": verify}).want(200).decode(&v)
	if !v.Verified || v.Email != personal {
		t.Fatalf("confirmed: %+v", v)
	}
	anon.post("/auth/recovery/confirm", map[string]string{"token": verify}).wantError(400, "invalid_link")
	anon.post("/auth/recovery/confirm", map[string]string{"token": "x"}).wantError(400, "invalid_link")

	// Unknown accounts get the same answer and no mail.
	anon.post("/auth/forgot", map[string]string{"email": "nobody@northquay.co"}).want(204)
	anon.post("/auth/forgot", map[string]string{"email": "Owner@NorthQuay.co"}).want(204)
	reset := e.waitLink(personal, 2)

	anon.post("/auth/reset", map[string]string{"token": reset, "password": "short"}).wantError(400, "weak_password")
	anon.post("/auth/reset", map[string]string{"token": verify, "password": "a brand new password"}).wantError(400, "invalid_link")
	anon.post("/auth/reset", map[string]string{"token": reset, "password": "a brand new password"}).want(204)
	anon.post("/auth/reset", map[string]string{"token": reset, "password": "another new password"}).wantError(400, "invalid_link")

	// Every session ended; only the new password works.
	owner.get("/account/recovery").wantError(401, "unauthorized")
	e.client().login("owner@northquay.co", testPassword).wantError(401, "invalid_credentials")
	e.client().login("owner@northquay.co", "a brand new password").want(200)

	// At most PerHour reset links an hour; the answer stays the same.
	for range recovery.PerHour + 1 {
		anon.post("/auth/forgot", map[string]string{"email": "owner@northquay.co"}).want(204)
	}
	// The links are sent in the background: wait for the allowed ones, then
	// make sure no more follow.
	want := 2 + recovery.PerHour - 1
	for deadline := time.Now().Add(10 * time.Second); e.sentTo(personal) < want && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	if n := e.sentTo(personal); n != want {
		t.Fatalf("%d messages after the limit, want %d", n, want)
	}

	// Removing it.
	signedIn := e.client()
	signedIn.login("owner@northquay.co", "a brand new password").want(200)
	signedIn.do("PUT", "/account/recovery", map[string]any{"email": "", "password": "a brand new password"}).want(200).decode(&v)
	if v.Email != "" || v.Verified {
		t.Fatalf("removed: %+v", v)
	}
}

// Sign-up can bring the workspace's own domain, the owner's recovery
// address and the team size along with the free subdomain.
func TestControlProvisionWithDomainAndRecovery(t *testing.T) {
	e := newEnv(t)
	var p control.Provisioned
	e.ctl("POST", "/tenants", map[string]any{
		"name": "Acme", "subdomain": "acme", "trial_ends_at": e.clock().Add(7 * 24 * time.Hour),
		"domain": "Acme.example", "team_size": "2-10", "relay": e.smtpRelay("Hosted relay"),
		"owner": map[string]any{"local_part": "ana", "password": testPassword, "recovery_email": "ana@personal.example"},
	}).want(200).decode(&p)
	if p.CustomDomain == nil || p.CustomDomain.Name != "acme.example" || p.CustomDomain.Status != "pending" || len(p.CustomDomain.Records) == 0 {
		t.Fatalf("custom domain: %+v", p.CustomDomain)
	}
	if p.Tenant.TeamSize == nil || *p.Tenant.TeamSize != "2-10" {
		t.Fatalf("tenant: %+v", p.Tenant)
	}
	// The owner's address is on the workspace's own domain; the free
	// subdomain is only its web address, with no mail domain or alias.
	if p.OwnerEmail != "ana@acme.example" || p.Host != "acme.hosted.test" || p.Domain.Name != "" {
		t.Fatalf("owner %q host %q domain %+v", p.OwnerEmail, p.Host, p.Domain)
	}
	ana := e.client()
	ana.login("ana@acme.example", testPassword).want(200)
	var boxes []struct {
		ID      string `json:"id"`
		Address string `json:"address"`
	}
	ana.get("/mail/mailboxes").want(200).decode(&boxes)
	if len(boxes) != 1 || boxes[0].Address != "ana@acme.example" {
		t.Fatalf("%+v", boxes)
	}
	var doms []struct {
		Name string `json:"name"`
	}
	ana.get("/admin/domains").want(200).decode(&doms)
	if len(doms) != 1 || doms[0].Name != "acme.example" {
		t.Fatalf("domains: %+v", doms)
	}
	// The recovery address is kept; its link waits for mail to go out from
	// the workspace's verified domain.
	var v recovery.View
	ana.get("/account/recovery").want(200).decode(&v)
	if v.Email != "ana@personal.example" || v.Verified || p.RecoverySent {
		t.Fatalf("recovery %+v sent %v", v, p.RecoverySent)
	}

	bad := func(field string, value any, code string) {
		t.Helper()
		body := map[string]any{"name": "Bad", "subdomain": "bad", "trial_ends_at": e.clock(),
			"owner": map[string]any{"local_part": "x", "password": testPassword}}
		if field == "recovery_email" {
			body["owner"].(map[string]any)[field] = value
		} else {
			body[field] = value
		}
		e.ctl("POST", "/tenants", body).wantError(400, code)
	}
	// Without a relay the address is kept, and the answer says no link went out.
	var plain control.Provisioned
	e.ctl("POST", "/tenants", map[string]any{"name": "Plain", "subdomain": "plain", "trial_ends_at": e.clock().Add(time.Hour),
		"owner": map[string]any{"local_part": "bo", "password": testPassword, "recovery_email": "bo@personal.example"}}).want(200).decode(&plain)
	if plain.RecoverySent {
		t.Error("recovery link reported sent without a relay")
	}
	bo := e.client()
	bo.login("bo@plain.hosted.test", testPassword).want(200)
	bo.get("/account/recovery").want(200).decode(&v)
	if v.Email != "bo@personal.example" || v.Verified {
		t.Errorf("%+v", v)
	}

	bad("domain", "shop.hosted.test", "invalid_domain")
	bad("domain", "not a domain", "invalid_domain")
	bad("team_size", "lots", "invalid_team_size")
	bad("recovery_email", "x@bad.hosted.test", "invalid_recovery_email")
	// A domain nobody has verified yet does not block other workspaces, but
	// an address already taken does, and nothing of the attempt is kept.
	e.ctl("POST", "/tenants", map[string]any{"name": "Copy", "subdomain": "copy", "trial_ends_at": e.clock(), "domain": "acme.example",
		"owner": map[string]any{"local_part": "ana", "password": testPassword}}).wantError(409, "email_taken")
}

// With a system sender set, Mailsail's own messages go out through Resend
// from one address, even for a workspace without a relay of its own.
func TestSystemMailThroughResend(t *testing.T) {
	e := newEnv(t)
	type sent struct {
		Key  string
		Body map[string]any
	}
	var (
		mu  sync.Mutex
		got []sent
	)
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/emails" || r.Header.Get("Authorization") != "Bearer re_test" {
			http.Error(w, `{"name":"unexpected","message":"unexpected"}`, 400)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		got = append(got, sent{r.Header.Get("Idempotency-Key"), body})
		mu.Unlock()
		_, _ = w.Write([]byte(`{"id":"re-msg-1"}`))
	}))
	defer fake.Close()
	e.sender.SetSystemSender(&mail.Address{Name: "Mailsail", Address: "no-reply@mailsail.test"}, provider.NewResend(provider.ResendConfig{APIKey: "re_test"}, fake.URL, nil))

	var p control.Provisioned
	e.ctl("POST", "/tenants", map[string]any{"name": "Plain", "subdomain": "plain", "trial_ends_at": e.clock().Add(time.Hour),
		"owner": map[string]any{"local_part": "bo", "password": testPassword, "recovery_email": "bo@personal.example"}}).want(200).decode(&p)
	if !p.RecoverySent {
		t.Fatal("link not sent through the system sender")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0].Key == "" {
		t.Fatalf("%+v", got)
	}
	b := got[0].Body
	to, _ := b["to"].([]any)
	if !strings.Contains(b["from"].(string), "no-reply@mailsail.test") || len(to) != 1 || to[0] != "bo@personal.example" || b["subject"] != "Confirm your recovery address" {
		t.Fatalf("%v", b)
	}
	m := linkToken.FindStringSubmatch(b["text"].(string))
	if m == nil {
		t.Fatalf("no link: %v", b["text"])
	}
	var v recovery.View
	e.client().post("/auth/recovery/confirm", map[string]string{"token": m[1]}).want(200).decode(&v)
	if !v.Verified {
		t.Fatalf("%+v", v)
	}
	if e.relay.count() != 0 {
		t.Error("system mail also went through a workspace relay")
	}
}

// On a hosted install each workspace has a web address under the hosted
// domain: its sign-in page names the workspace, sign-in works there, and the
// TLS proxy may get a certificate for it but not for a name nobody holds.
func TestWorkspaceWebAddress(t *testing.T) {
	e := newEnv(t)
	e.tenants.SetHostedDomain("hosted.test")
	e.domains.SetHostedDomain("hosted.test")
	e.ctl("POST", "/tenants", map[string]any{"name": "Acme", "subdomain": "acme", "trial_ends_at": e.clock().Add(7 * 24 * time.Hour),
		"owner": map[string]any{"local_part": "ana", "password": testPassword}}).want(200)

	tls := func(host string, want int) {
		t.Helper()
		e.client().page("/tls/allowed?domain=" + host).want(want)
	}
	tls("acme.hosted.test", 200)
	tls("mail.test", 200)
	tls("nobody.hosted.test", 404)
	tls("x.acme.hosted.test", 404)
	tls("evil.example", 404)

	c := e.client()
	c.host, c.origin = "acme.hosted.test", "https://acme.hosted.test"
	var s struct {
		Host          string `json:"host"`
		HostWorkspace string `json:"host_workspace"`
		Passkeys      bool   `json:"passkeys"`
	}
	c.get("/session").want(200).decode(&s)
	if s.Host != "acme.hosted.test" || s.HostWorkspace != "Acme" || s.Passkeys {
		t.Fatalf("%+v", s)
	}
	c.login("ana@acme.hosted.test", testPassword).want(200)

	// The free subdomain is marked hosted and stays active through checks,
	// though none of its own records are published.
	var doms []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Status string `json:"status"`
		Hosted bool   `json:"hosted"`
	}
	c.get("/admin/domains").want(200).decode(&doms)
	if len(doms) != 1 || !doms[0].Hosted || doms[0].Status != "active" {
		t.Fatalf("%+v", doms)
	}
	c.post("/admin/domains/"+doms[0].ID+"/check", nil).want(200).decode(&doms[0])
	if doms[0].Status != "active" {
		t.Fatalf("after a check: %+v", doms[0])
	}

	// JMAP answers with URLs at the workspace's address, and accepts calls
	// from a page served there.
	var sess struct {
		APIURL      string `json:"apiUrl"`
		DownloadURL string `json:"downloadUrl"`
	}
	c.get("!/.well-known/jmap").want(200).decode(&sess)
	if !strings.HasPrefix(sess.APIURL, "https://acme.hosted.test/") || !strings.HasPrefix(sess.DownloadURL, "https://acme.hosted.test/") {
		t.Fatalf("jmap session: %+v", sess)
	}
	c.post("!/jmap/api", map[string]any{"using": []string{"urn:ietf:params:jmap:core"}, "methodCalls": []any{}}).want(200)

	// Another workspace's address, or a look-alike, still cannot post here.
	other := e.client()
	other.host, other.origin = "acme.hosted.test", "https://nobody.hosted.test"
	other.login("ana@acme.hosted.test", testPassword).wantError(403, "cross_site_request")

	// The public address keeps passkeys and names no workspace.
	s.HostWorkspace = ""
	e.client().get("/session").want(200).decode(&s)
	if s.Host != "mail.test" || s.HostWorkspace != "" || !s.Passkeys {
		t.Fatalf("%+v", s)
	}
}
