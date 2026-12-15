//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/control"
	"github.com/mailsail-app/mailsail/internal/domain"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
	"github.com/mailsail-app/mailsail/internal/mail/relay"
	"github.com/mailsail-app/mailsail/internal/tenant"
)

// ctl calls the control-plane API, signed as operator with key.
func (e *env) ctlAs(key []byte, operator, method, path string, body any) *response {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.srv.URL+control.Prefix+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if key != nil {
		if err := control.Sign(req, key, operator, e.clock()); err != nil {
			e.t.Fatal(err)
		}
	}
	return send(e.t, req)
}

func (e *env) ctl(method, path string, body any) *response {
	e.t.Helper()
	return e.ctlAs(testControlKey, "ops@mailsail.test", method, path, body)
}

func send(t *testing.T, req *http.Request) *response {
	t.Helper()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return &response{t: t, Status: res.StatusCode, Body: b, Header: res.Header}
}

func (e *env) provision(sub, local string) control.Provisioned {
	e.t.Helper()
	trial := e.clock().Add(14 * 24 * time.Hour)
	var p control.Provisioned
	e.ctl("POST", "/tenants", map[string]any{
		"name": "Acme " + sub, "subdomain": sub, "plan": "trial", "quota_users": 5, "quota_storage_bytes": 30 << 30,
		"trial_ends_at": trial, "owner": map[string]any{"local_part": local, "display_name": "Ana", "password": testPassword},
	}).want(200).decode(&p)
	return p
}

// M7: only correctly signed, fresh, never-replayed requests are served.
func TestControlSignatures(t *testing.T) {
	e := newEnv(t)
	e.ctlAs(nil, "", "GET", "/tenants", nil).wantError(401, "invalid_signature")
	e.ctlAs([]byte("not-the-key-not-the-key-not-the-key!!"), "ops", "GET", "/tenants", nil).wantError(401, "invalid_signature")
	e.ctl("GET", "/tenants", nil).want(200)

	// A signed request cannot be sent twice, changed, or kept for later.
	req, _ := http.NewRequest("PUT", e.srv.URL+control.Prefix+"/tenants/00000000-0000-0000-0000-000000000000/status", strings.NewReader(`{"status":"active"}`))
	if err := control.Sign(req, testControlKey, "ops", e.clock()); err != nil {
		t.Fatal(err)
	}
	replay := req.Clone(context.Background())
	replay.Body = io.NopCloser(strings.NewReader(`{"status":"active"}`))
	send(t, req).wantError(404, "not_found")
	send(t, replay).wantError(401, "invalid_signature")

	signed, _ := http.NewRequest("PUT", e.srv.URL+control.Prefix+"/tenants/00000000-0000-0000-0000-000000000000/status", strings.NewReader(`{"status":"active"}`))
	_ = control.Sign(signed, testControlKey, "ops", e.clock())
	tampered, _ := http.NewRequest("PUT", signed.URL.String(), strings.NewReader(`{"status":"suspended"}`))
	tampered.Header = signed.Header.Clone()
	send(t, tampered).wantError(401, "invalid_signature")

	stale, _ := http.NewRequest("GET", e.srv.URL+control.Prefix+"/tenants", nil)
	_ = control.Sign(stale, testControlKey, "ops", e.clock().Add(-10*time.Minute))
	send(t, stale).wantError(401, "invalid_signature")
}

// M7 acceptance: sign-up gives a workspace a free subdomain that receives
// mail as soon as it exists (well inside 10 minutes).
func TestControlProvision(t *testing.T) {
	e := newEnv(t)
	start := time.Now()
	p := e.provision("acme", "ana")
	if p.OwnerEmail != "ana@acme.hosted.test" || p.Domain.Name != "acme.hosted.test" || p.Domain.Status != "active" ||
		p.Tenant.Plan != "trial" || p.Tenant.BillingStatus != "trialing" || *p.Tenant.QuotaUsers != 5 {
		t.Fatalf("%+v", p)
	}
	dkim := false
	for _, r := range p.Domain.Records {
		dkim = dkim || (r.Type == "dkim" && strings.HasSuffix(r.Host, "._domainkey.acme.hosted.test"))
	}
	if !dkim {
		t.Errorf("no DKIM record to publish: %+v", p.Domain.Records)
	}

	e.deliver("From: Bob <bob@example.org>\r\nTo: ana@acme.hosted.test\r\nSubject: Welcome aboard\r\n\r\nFirst mail.\r\n", "ana@acme.hosted.test")
	ana := e.client()
	ana.login("ana@acme.hosted.test", testPassword).want(200)
	var boxes []struct {
		ID      string `json:"id"`
		Address string `json:"address"`
	}
	ana.get("/mail/mailboxes").want(200).decode(&boxes)
	if len(boxes) != 1 || boxes[0].Address != "ana@acme.hosted.test" {
		t.Fatalf("%+v", boxes)
	}
	got := ana.call("Email/query", map[string]any{"accountId": boxes[0].ID})
	if ids, _ := got["ids"].([]any); len(ids) != 1 {
		t.Fatalf("inbox: %v", got)
	}
	if d := time.Since(start); d > 10*time.Minute {
		t.Errorf("sign-up to first mail took %v", d)
	}

	e.ctl("POST", "/tenants", map[string]any{"name": "Again", "subdomain": "ACME", "trial_ends_at": e.clock(),
		"owner": map[string]any{"local_part": "x", "password": testPassword}}).wantError(409, "subdomain_taken")
	for _, bad := range []string{"www", "cloud", "send", "-x", "a--b", "a.b", strings.Repeat("a", 33)} {
		e.ctl("POST", "/tenants", map[string]any{"name": "Bad", "subdomain": bad, "trial_ends_at": e.clock(),
			"owner": map[string]any{"local_part": "x", "password": testPassword}}).wantError(400, "invalid_subdomain")
	}
	// A failure part-way leaves nothing behind.
	e.ctl("POST", "/tenants", map[string]any{"name": "Half", "subdomain": "half", "trial_ends_at": e.clock(),
		"owner": map[string]any{"local_part": "x", "password": testPassword},
		"relay": map[string]any{"kind": "nonsense", "name": "Hosted relay", "send": true}}).wantError(400, "invalid_kind")
	var n int
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM tenants WHERE hosted_subdomain = 'half'`).Scan(&n)
	if n != 0 {
		t.Errorf("half-provisioned workspace kept")
	}
}

// The server's own relay is attached to every hosted workspace, old and
// new, without the workspace seeing it or its credentials.
func TestControlPlatformRelay(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	old := e.provision("before", "ana")
	rows := func(id uuid.UUID) (n, def, secret int) {
		t.Helper()
		if err := e.store.Pool().QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE is_default AND platform), coalesce(sum(length(config_enc)), 0)
		  FROM sender_providers WHERE tenant_id = $1`, id).Scan(&n, &def, &secret); err != nil {
			t.Fatal(err)
		}
		return
	}
	if n, _, _ := rows(old.Tenant.ID); n != 0 {
		t.Fatalf("relay without a platform one: %d", n)
	}
	if err := e.relays.SetPlatform(relay.Platform{Region: "us-east-1", AccessKeyID: "AKIATEST", SecretAccessKey: "s"}); err != nil {
		t.Fatal(err)
	}
	// At startup existing hosted workspaces get it, once; others do not.
	for _, want := range []int64{1, 0} {
		if n, err := e.relays.AttachPlatform(ctx, uuid.Nil); err != nil || n != want {
			t.Fatalf("attached %d, want %d: %v", n, want, err)
		}
	}
	fresh := e.provision("after", "ben")
	for _, id := range []uuid.UUID{old.Tenant.ID, fresh.Tenant.ID} {
		if n, def, secret := rows(id); n != 1 || def != 1 || secret != 0 {
			t.Errorf("rows %d, default %d, stored settings %d", n, def, secret)
		}
	}
	ben := e.client()
	ben.login("ben@after.hosted.test", testPassword).want(200)
	e.tenants.SetHosted() // as main does on a multi-tenant server
	ben.get("/admin/relays").want(404)

	// Free subdomains cannot send, as main sets with a platform relay.
	msg := map[string]any{"from": "ben@after.hosted.test", "to": []string{"x@elsewhere.test"}, "subject": "Hi", "text": "Hi"}
	e.sender.SetReceiveOnly("hosted.test")
	e.domains.SetHostedDomain("hosted.test")
	e.domains.SetHostedReceiveOnly()
	ben.post("/mail/send", msg).wantError(403, "free_domain_receive_only")
	var list []domain.View
	ben.get("/admin/domains").want(200).decode(&list)
	if len(list) != 1 || !list[0].Hosted || list[0].Sending {
		t.Errorf("%+v", list)
	}
	// Mailsail's own messages still go out.
	var tenantID, userID uuid.UUID
	if err := e.store.Pool().QueryRow(ctx, `SELECT tenant_id, id FROM users WHERE email = 'ben@after.hosted.test'`).Scan(&tenantID, &userID); err != nil {
		t.Fatal(err)
	}
	if err := e.sender.SendSystem(ctx, outbound.SystemMail{TenantID: tenantID, UserID: userID, To: "x@elsewhere.test", Subject: "Reset", Text: "Reset"}); err != nil {
		t.Errorf("system mail: %v", err)
	}
}

// M7 acceptance: plan changes apply at once; 14 days unpaid makes a
// workspace read-only, and paying makes it active again; operators can
// suspend and resume; every action is logged.
func TestControlPlansAndBilling(t *testing.T) {
	e := newEnv(t)
	p := e.provision("acme", "ana")
	id := p.Tenant.ID.String()
	ana := e.client()
	ana.login("ana@acme.hosted.test", testPassword).want(200)

	var tn control.Tenant
	fresh := func(r *response) *control.Tenant {
		t.Helper()
		tn = control.Tenant{}
		r.want(200).decode(&tn)
		return &tn
	}
	e.ctl("PUT", "/tenants/"+id+"/plan", map[string]any{"plan": "business", "quota_users": 1, "quota_storage_bytes": nil, "daily_send_limit": 500}).
		want(200).decode(&tn)
	if tn.Plan != "business" || *tn.QuotaUsers != 1 || tn.QuotaStorageBytes != nil {
		t.Fatalf("%+v", tn)
	}
	ana.post("/admin/members", map[string]any{"email": "ben@acme.hosted.test", "password": testPassword}).wantError(403, "user_limit_reached")

	// Payment failed: 14 days of grace, then read-only.
	fresh(e.ctl("PUT", "/tenants/"+id+"/billing", map[string]any{"status": "past_due"}))
	if tn.UnpaidSince == nil || tn.ReadOnlyAt == nil || tn.ReadOnlyAt.Sub(*tn.UnpaidSince) != control.UnpaidGrace {
		t.Fatalf("%+v", tn)
	}
	var ws tenant.Workspace
	ana.get("/admin/workspace").want(200).decode(&ws)
	if ws.Plan != "business" || !ws.Hosted || ws.BillingStatus != "past_due" || ws.ReadOnlyAt == nil || ws.Users != 1 || *ws.QuotaUsers != 1 {
		t.Fatalf("%+v", ws)
	}
	e.advance(13 * 24 * time.Hour)
	if n, err := e.control.EnforceBilling(context.Background()); err != nil || n != 0 {
		t.Fatalf("%d %v", n, err)
	}
	e.advance(2 * 24 * time.Hour)
	if n, err := e.control.EnforceBilling(context.Background()); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	fresh(e.ctl("GET", "/tenants/"+id, nil))
	if tn.Status != "read_only" || tn.StatusReason != "unpaid" {
		t.Fatalf("%+v", tn)
	}
	ana.post("/drive/folders", map[string]any{"name": "x"}).wantError(403, "workspace_read_only")
	ana.get("/drive/items").want(200)

	// Paid: active again, and the grace period is over.
	fresh(e.ctl("PUT", "/tenants/"+id+"/billing", map[string]any{"status": "active"}))
	if tn.Status != "active" || tn.UnpaidSince != nil || tn.ReadOnlyAt != nil {
		t.Fatalf("%+v", tn)
	}
	ana.post("/drive/folders", map[string]any{"name": "x"}).want(200)

	// A trial that ends unpaid counts the same way.
	e.ctl("PUT", "/tenants/"+id+"/billing", map[string]any{"status": "trialing", "trial_ends_at": e.clock().Add(-15 * 24 * time.Hour)}).want(200)
	if n, _ := e.control.EnforceBilling(context.Background()); n != 1 {
		t.Errorf("ended trial not enforced: %d", n)
	}
	e.ctl("PUT", "/tenants/"+id+"/billing", map[string]any{"status": "active"}).want(200)

	// An operator's read-only is not lifted by a payment.
	e.ctl("PUT", "/tenants/"+id+"/status", map[string]any{"status": "read_only"}).want(200)
	fresh(e.ctl("PUT", "/tenants/"+id+"/billing", map[string]any{"status": "active"}))
	if tn.Status != "read_only" || tn.StatusReason != "operator" {
		t.Errorf("%+v", tn)
	}

	// Suspended: signed out, and nobody can sign in; resumed: they can.
	e.ctl("PUT", "/tenants/"+id+"/status", map[string]any{"status": "suspended"}).want(200)
	ana.get("/drive/items").want(401)
	e.client().login("ana@acme.hosted.test", testPassword).want(401)
	e.ctl("PUT", "/tenants/"+id+"/status", map[string]any{"status": "active"}).want(200)
	e.client().login("ana@acme.hosted.test", testPassword).want(200)
	e.ctl("PUT", "/tenants/"+id+"/status", map[string]any{"status": "gone"}).wantError(400, "invalid_status")

	// Sending can be paused and resumed by an operator.
	fresh(e.ctl("POST", "/tenants/"+id+"/sending/pause", nil))
	if tn.SendingPausedAt == nil || tn.SendingPaused != "operator" {
		t.Fatalf("%+v", tn)
	}
	fresh(e.ctl("POST", "/tenants/"+id+"/sending/resume", nil))
	if tn.SendingPausedAt != nil {
		t.Fatalf("%+v", tn)
	}

	// Every request is in the operators' log, and each change in the
	// workspace's own audit log.
	var acts []control.Action
	e.ctl("GET", "/actions?tenant="+id+"&limit=500", nil).want(200).decode(&acts)
	seen := map[string]bool{}
	for _, a := range acts {
		seen[a.Action] = true
		if a.Operator != "ops@mailsail.test" && a.Operator != "system" {
			t.Errorf("%+v", a)
		}
	}
	for _, want := range []string{"tenants.provision", "tenants.plan", "tenants.billing", "tenants.view", "tenants.status", "tenants.sending_pause", "tenants.sending_resume", "tenant.read_only_unpaid"} {
		if !seen[want] {
			t.Errorf("%s not logged: %v", want, seen)
		}
	}
	var n int
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE tenant_id = $1 AND action LIKE 'operator.%'`, id).Scan(&n)
	if n < 8 {
		t.Errorf("workspace audit entries: %d", n)
	}
}

// M7 acceptance: operators see usage, never the contents of mail.
func TestControlUsageWithoutContents(t *testing.T) {
	e := newEnv(t)
	p := e.provision("acme", "ana")
	e.deliver("From: Bob <bob@example.org>\r\nTo: ana@acme.hosted.test\r\nSubject: Quarterly secret figures\r\n\r\nThe merger is on.\r\n", "ana@acme.hosted.test")
	ana := e.client()
	ana.login("ana@acme.hosted.test", testPassword).want(200)
	ana.uploadFile(nil, "plans.txt", []byte("confidential plans"))

	var list []control.Tenant
	res := e.ctl("GET", "/tenants?q=acme", nil).want(200)
	res.decode(&list)
	if len(list) != 1 || list[0].ID != p.Tenant.ID || list[0].Usage.Users != 1 || list[0].Usage.Mailboxes != 1 || list[0].Usage.StorageBytes < 18 {
		t.Fatalf("%+v", list)
	}
	bodies := string(res.Body) + string(e.ctl("GET", "/tenants/"+p.Tenant.ID.String(), nil).want(200).Body) +
		string(e.ctl("GET", "/actions?limit=500", nil).want(200).Body)
	for _, secret := range []string{"Quarterly", "merger", "plans.txt", "confidential", "bob@example.org"} {
		if strings.Contains(bodies, secret) {
			t.Errorf("control plane shows %q", secret)
		}
	}
	// Nothing in the API reaches messages, files, events or contacts.
	for _, path := range []string{"/tenants/" + p.Tenant.ID.String() + "/messages", "/messages", "/tenants/" + p.Tenant.ID.String() + "/files"} {
		e.ctl("GET", path, nil).want(404)
	}
}

// A sign-up page can ask for a one-time link that signs the new owner in
// on their workspace's address, so they land in their mail at once.
func TestControlSignInLink(t *testing.T) {
	e := newEnv(t)
	var p control.Provisioned
	e.ctl("POST", "/tenants", map[string]any{
		"name": "Acme", "subdomain": "acme", "plan": "trial", "trial_ends_at": e.clock().Add(time.Hour),
		"owner": map[string]any{"local_part": "ana", "display_name": "Ana", "password": testPassword}, "sign_in": true,
	}).want(200).decode(&p)
	if !strings.HasPrefix(p.SignInPath, control.SignInLinkPath+"?token=") {
		t.Fatalf("sign-in path %q", p.SignInPath)
	}
	if e.provision("other", "bo").SignInPath != "" {
		t.Error("a link was made without being asked for")
	}

	b := e.client()
	b.host = p.Host
	res := b.page(p.SignInPath).want(303)
	if loc := res.Header.Get("Location"); loc != "/" {
		t.Fatalf("redirect to %q", loc)
	}
	if whoAmI(b) != "ana@acme.hosted.test" {
		t.Fatal("not signed in by the link")
	}
	var list accountsList
	b.get("/auth/accounts").want(200).decode(&list)
	if got := list.emails(); len(got) != 1 || got[0] != "ana@acme.hosted.test*" {
		t.Fatalf("accounts %v", got)
	}

	// Each link works once; a used or made-up one opens the sign-in page.
	again := e.client()
	again.host = p.Host
	again.page(p.SignInPath).want(303)
	again.page(control.SignInLinkPath + "?token=nonsense").want(303)
	if whoAmI(again) != "" {
		t.Fatal("a used link signed in again")
	}
}
