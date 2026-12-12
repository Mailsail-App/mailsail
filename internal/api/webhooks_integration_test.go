//go:build integration

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/events"
	"github.com/mailsail-app/mailsail/internal/mail/directory"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
	"github.com/mailsail-app/mailsail/internal/mail/relay"
	"github.com/mailsail-app/mailsail/internal/webhook"
)

// hookRequest is one request the test receiver got.
type hookRequest struct {
	Header http.Header
	Body   []byte
	Event  struct {
		ID          string         `json:"id"`
		Type        string         `json:"type"`
		WorkspaceID string         `json:"workspace_id"`
		Data        map[string]any `json:"data"`
	}
}

// hookReceiver is an HTTPS endpoint that records what it is sent and
// answers with a status the test sets.
type hookReceiver struct {
	t      *testing.T
	srv    *httptest.Server
	status atomic.Int32
	mu     sync.Mutex
	reqs   []hookRequest
}

func startHookReceiver(t *testing.T) *hookReceiver {
	h := &hookReceiver{t: t}
	h.status.Store(200)
	h.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		req := hookRequest{Header: r.Header.Clone(), Body: body}
		_ = json.Unmarshal(body, &req.Event)
		h.mu.Lock()
		h.reqs = append(h.reqs, req)
		h.mu.Unlock()
		st := int(h.status.Load())
		if st == http.StatusFound {
			w.Header().Set("Location", "https://example.org/elsewhere")
		}
		w.WriteHeader(st)
		_, _ = w.Write([]byte("thanks"))
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *hookReceiver) URL() string { return h.srv.URL + "/hooks/mailsail" }

func (h *hookReceiver) requests() []hookRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]hookRequest(nil), h.reqs...)
}

// waitFor waits until a request of the given type arrives and returns it.
func (h *hookReceiver) waitFor(typ string, match func(hookRequest) bool) hookRequest {
	h.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		for _, r := range h.requests() {
			if r.Event.Type == typ && (match == nil || match(r)) {
				return r
			}
		}
		if time.Now().After(deadline) {
			var got []string
			for _, r := range h.requests() {
				got = append(got, r.Event.Type)
			}
			h.t.Fatalf("no %s request arrived; got %v", typ, got)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (h *hookReceiver) count(typ string) int {
	n := 0
	for _, r := range h.requests() {
		if r.Event.Type == typ {
			n++
		}
	}
	return n
}

// trustReceiver lets deliveries reach the local test receiver.
func (e *env) trustReceiver(h *hookReceiver) {
	e.webhooks.SetHTTPClient(h.srv.Client(), true)
}

func verifyHook(t *testing.T, secret string, r hookRequest) {
	t.Helper()
	if !webhook.Verify(secret, r.Header.Get(webhook.HeaderSignature), r.Header.Get(webhook.HeaderTimestamp), r.Body, 5*time.Minute, time.Now()) {
		t.Fatalf("signature %q does not verify for %s", r.Header.Get(webhook.HeaderSignature), r.Body)
	}
	if r.Header.Get(webhook.HeaderEvent) != r.Event.Type || r.Header.Get(webhook.HeaderEventID) != r.Event.ID || r.Header.Get(webhook.HeaderDelivery) == "" {
		t.Fatalf("headers do not match the event: %v", r.Header)
	}
}

func (c *client) createHook(in map[string]any) webhook.Created {
	c.e.t.Helper()
	var out webhook.Created
	c.post("/admin/webhooks", in).want(200).decode(&out)
	return out
}

func (c *client) hookDeliveries(id uuid.UUID) []webhook.Delivery {
	c.e.t.Helper()
	var list []webhook.Delivery
	c.get("/admin/webhooks/" + id.String() + "/deliveries").want(200).decode(&list)
	return list
}

// waitDelivery waits until the endpoint has a delivery the predicate likes.
func (c *client) waitDelivery(id uuid.UUID, ok func(webhook.Delivery) bool) webhook.Delivery {
	c.e.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		for _, d := range c.hookDeliveries(id) {
			if ok(d) {
				return d
			}
		}
		if time.Now().After(deadline) {
			c.e.t.Fatalf("no matching delivery; have %+v", c.hookDeliveries(id))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestWebhookEventsAndSignature(t *testing.T) {
	e := newEnv(t)
	rcv := startHookReceiver(t)
	e.trustReceiver(rcv)
	owner := e.setup()

	// Only https, only known events.
	owner.post("/admin/webhooks", map[string]any{"url": rcv.URL(), "events": []string{"message.exploded"}}).wantError(400, "invalid_event")
	owner.post("/admin/webhooks", map[string]any{"url": rcv.URL(), "events": []string{}}).wantError(400, "events_required")

	hook := owner.createHook(map[string]any{"url": rcv.URL(), "description": "CRM", "events": events.Types})
	if !strings.HasPrefix(hook.Secret, webhook.SecretPrefix) || !hook.Enabled || len(hook.Events) != len(events.Types) {
		t.Fatalf("created = %+v", hook)
	}
	// The secret is never shown again.
	if body := string(owner.get("/admin/webhooks").want(200).Body); strings.Contains(body, hook.Secret) || strings.Contains(body, "secret\"") {
		t.Fatalf("list shows the secret: %s", body)
	}

	// domain.verified
	dom := e.verifyDomain(owner, "northquay.co")
	r := rcv.waitFor(events.DomainVerified, nil)
	verifyHook(t, hook.Secret, r)
	if r.Event.Data["domain_id"] != dom.ID.String() || r.Event.Data["name"] != "northquay.co" {
		t.Fatalf("domain.verified data = %v", r.Event.Data)
	}
	var tenantID string
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT id::text FROM tenants`).Scan(&tenantID)
	if r.Event.WorkspaceID != tenantID {
		t.Fatalf("workspace_id = %s, want %s", r.Event.WorkspaceID, tenantID)
	}

	// mailbox.created, user.created
	var box directory.MailboxView
	owner.post("/admin/mailboxes", map[string]any{"address": "team@northquay.co", "type": "shared"}).want(200).decode(&box)
	verifyHook(t, hook.Secret, rcv.waitFor(events.MailboxCreated, func(r hookRequest) bool { return r.Event.Data["mailbox_id"] == box.ID.String() }))
	_, member := e.member(owner, "staff@northquay.co", "member")
	verifyHook(t, hook.Secret, rcv.waitFor(events.UserCreated, func(r hookRequest) bool { return r.Event.Data["user_id"] == member.ID.String() }))

	// message.received: metadata only.
	e.deliver("From: Ada <ada@sender.example>\r\nTo: team@northquay.co\r\nSubject: Quarterly numbers\r\nMessage-ID: <q1@sender.example>\r\n\r\nconfidential body text\r\n", "team@northquay.co")
	r = rcv.waitFor(events.MessageReceived, nil)
	verifyHook(t, hook.Secret, r)
	if r.Event.Data["mailbox_id"] != box.ID.String() || r.Event.Data["from"] != "ada@sender.example" || r.Event.Data["subject"] != "Quarterly numbers" ||
		r.Event.Data["message_id_header"] != "q1@sender.example" || r.Event.Data["folder"] != "inbox" {
		t.Fatalf("message.received data = %v", r.Event.Data)
	}
	if strings.Contains(string(r.Body), "confidential") {
		t.Fatalf("the body was sent without include_body: %s", r.Body)
	}

	// Opting in to bodies adds text and HTML to message.received.
	owner.do("PATCH", "/admin/webhooks/"+hook.ID.String(), map[string]any{"include_body": true}).want(200)
	e.deliver("From: ada@sender.example\r\nSubject: Second\r\nMessage-ID: <q2@sender.example>\r\n\r\nthe second body\r\n", "team@northquay.co")
	r = rcv.waitFor(events.MessageReceived, func(r hookRequest) bool { return r.Event.Data["subject"] == "Second" })
	if !strings.Contains(r.Event.Data["text"].(string), "the second body") {
		t.Fatalf("include_body did not add the text: %v", r.Event.Data)
	}
	owner.do("PATCH", "/admin/webhooks/"+hook.ID.String(), map[string]any{"include_body": false}).want(200)

	// message.sent
	var ownerID uuid.UUID
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT id FROM users WHERE role = 'owner'`).Scan(&ownerID)
	owner.do("PUT", "/admin/mailboxes/"+box.ID.String()+"/members/"+ownerID.String(), map[string]string{"permission": "write"}).want(204)
	owner.post("/admin/relays", e.smtpRelay("Relay")).want(200)
	var sent outbound.SendResult
	owner.post("/mail/send", map[string]any{"from": "team@northquay.co", "to": []string{"partner@example.org"}, "subject": "Hello", "text": "secret words"}).want(200).decode(&sent)
	e.waitSent(sent.JobID)
	r = rcv.waitFor(events.MessageSent, nil)
	verifyHook(t, hook.Secret, r)
	if r.Event.Data["outbound_id"] != sent.JobID.String() || strings.Contains(string(r.Body), "secret words") {
		t.Fatalf("message.sent = %s", r.Body)
	}

	// message.bounced, from a relay's report.
	reportBounce(t, e, sent.JobID, "partner@example.org")
	r = rcv.waitFor(events.MessageBounced, nil)
	verifyHook(t, hook.Secret, r)
	if r.Event.Data["recipient"] != "partner@example.org" || r.Event.Data["bounce_type"] != "hard" {
		t.Fatalf("message.bounced data = %v", r.Event.Data)
	}

	// mailbox.deleted, user.deleted
	owner.do("DELETE", "/admin/mailboxes/"+box.ID.String(), nil).want(204)
	rcv.waitFor(events.MailboxDeleted, func(r hookRequest) bool { return r.Event.Data["mailbox_id"] == box.ID.String() })
	owner.do("DELETE", "/admin/members/"+member.ID.String(), nil).want(204)
	rcv.waitFor(events.UserDeleted, func(r hookRequest) bool { return r.Event.Data["user_id"] == member.ID.String() })

	// A test event answers at once with the result.
	var test webhook.Delivery
	owner.post("/admin/webhooks/"+hook.ID.String()+"/test", nil).want(200).decode(&test)
	if test.Status != "succeeded" || test.ResponseStatus == nil || *test.ResponseStatus != 200 || test.ResponseBody != "thanks" || test.EventType != events.Test {
		t.Fatalf("test delivery = %+v", test)
	}
	verifyHook(t, hook.Secret, rcv.waitFor(events.Test, nil))

	// Rotation: for a day both the new and the old secret sign.
	var rotated webhook.Created
	owner.post("/admin/webhooks/"+hook.ID.String()+"/rotate-secret", nil).want(200).decode(&rotated)
	if rotated.Secret == hook.Secret || rotated.PreviousSecretUntil == nil {
		t.Fatalf("rotated = %+v", rotated)
	}
	before := rcv.count(events.Test)
	owner.post("/admin/webhooks/"+hook.ID.String()+"/test", nil).want(200)
	if rcv.count(events.Test) != before+1 {
		t.Fatal("no request after rotating")
	}
	last := rcv.requests()[len(rcv.requests())-1]
	verifyHook(t, rotated.Secret, last)
	verifyHook(t, hook.Secret, last)
	if !strings.Contains(last.Header.Get(webhook.HeaderSignature), ",") {
		t.Fatalf("want two signatures while rotating: %q", last.Header.Get(webhook.HeaderSignature))
	}

	// What a receiver must refuse: another body, a stale timestamp, the
	// wrong secret.
	if webhook.Verify(rotated.Secret, last.Header.Get(webhook.HeaderSignature), last.Header.Get(webhook.HeaderTimestamp), append(last.Body, ' '), 5*time.Minute, time.Now()) {
		t.Fatal("a changed body verified")
	}
	if webhook.Verify(rotated.Secret, last.Header.Get(webhook.HeaderSignature), last.Header.Get(webhook.HeaderTimestamp), last.Body, 5*time.Minute, time.Now().Add(10*time.Minute)) {
		t.Fatal("a stale request verified")
	}
	if webhook.Verify("mswh_wrong", last.Header.Get(webhook.HeaderSignature), last.Header.Get(webhook.HeaderTimestamp), last.Body, 5*time.Minute, time.Now()) {
		t.Fatal("the wrong secret verified")
	}

	// The log has every delivery, with status codes; a redelivery keeps
	// the event id.
	list := owner.hookDeliveries(hook.ID)
	if len(list) < 10 {
		t.Fatalf("deliveries = %d", len(list))
	}
	var received webhook.Delivery
	for _, d := range list {
		if d.EventType == events.MessageReceived {
			received = d
		}
		if d.Status == "succeeded" && (d.ResponseStatus == nil || *d.ResponseStatus != 200) {
			t.Fatalf("succeeded without a status: %+v", d)
		}
	}
	var again webhook.Delivery
	owner.post("/admin/webhooks/"+hook.ID.String()+"/deliveries/"+received.ID.String()+"/redeliver", nil).want(200).decode(&again)
	if again.EventID != received.EventID || again.RedeliveryOf == nil || *again.RedeliveryOf != received.ID {
		t.Fatalf("redelivery = %+v of %+v", again, received)
	}
	owner.waitDelivery(hook.ID, func(d webhook.Delivery) bool { return d.ID == again.ID && d.Status == "succeeded" })

	// An endpoint limited to one mailbox hears nothing of another.
	var other directory.MailboxView
	owner.post("/admin/mailboxes", map[string]any{"address": "sales@northquay.co", "type": "shared"}).want(200).decode(&other)
	var team directory.MailboxView
	owner.post("/admin/mailboxes", map[string]any{"address": "team2@northquay.co", "type": "shared"}).want(200).decode(&team)
	narrow := owner.createHook(map[string]any{"url": rcv.URL() + "?narrow", "events": []string{events.MessageReceived}, "mailbox_ids": []uuid.UUID{team.ID}})
	e.deliver("From: x@sender.example\r\nSubject: for sales\r\n\r\nhi\r\n", "sales@northquay.co")
	e.deliver("From: x@sender.example\r\nSubject: for team\r\n\r\nhi\r\n", "team2@northquay.co")
	owner.waitDelivery(narrow.ID, func(d webhook.Delivery) bool { return d.Status == "succeeded" })
	for _, d := range owner.hookDeliveries(narrow.ID) {
		var data map[string]any
		_ = json.Unmarshal(d.Data, &data)
		if data["mailbox_id"] != team.ID.String() {
			t.Fatalf("narrow endpoint got another mailbox's mail: %s", d.Data)
		}
	}

	// Members cannot see webhooks.
	staff, _ := e.member(owner, "staff2@northquay.co", "member")
	staff.get("/admin/webhooks").wantError(403, "forbidden")

	// Deleting the endpoint removes it and its log.
	owner.do("DELETE", "/admin/webhooks/"+narrow.ID.String(), nil).want(204)
	owner.get("/admin/webhooks/"+narrow.ID.String()).wantError(404, "not_found")
}

// reportBounce records a relay's hard-bounce report for an outbound job.
func reportBounce(t *testing.T, e *env, jobID uuid.UUID, rcpt string) {
	t.Helper()
	ctx := context.Background()
	var providerID uuid.UUID
	var msgID string
	if err := e.store.Pool().QueryRow(ctx, `SELECT provider_id, provider_msg_id FROM outbound_jobs WHERE id = $1`, jobID).Scan(&providerID, &msgID); err != nil {
		t.Fatal(err)
	}
	var prov dbgen.SenderProvider
	if err := e.store.System(ctx, func(q *dbgen.Queries) (err error) {
		prov, err = q.GetProvider(ctx, providerID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.sender.RecordEvents(ctx, prov, []relay.DeliveryEvent{{ProviderMessageID: msgID, Recipient: rcpt, Type: relay.EventBouncedHard, Detail: "550 no such user", ExternalID: "b1"}}); err != nil {
		t.Fatal(err)
	}
}

// recordingMailer stands in for system mail.
type recordingMailer struct {
	mu   sync.Mutex
	sent []outbound.SystemMail
}

func (m *recordingMailer) SendSystem(_ context.Context, mail outbound.SystemMail) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, mail)
	return nil
}

func (m *recordingMailer) all() []outbound.SystemMail {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]outbound.SystemMail(nil), m.sent...)
}

func TestWebhookRetriesAndAutoDisable(t *testing.T) {
	e := newEnv(t)
	rcv := startHookReceiver(t)
	e.trustReceiver(rcv)
	mailer := &recordingMailer{}
	e.webhooks.SetMailer(mailer)
	e.webhooks.SetRetryDelays([]time.Duration{time.Second, time.Second}) // three attempts
	owner := e.setup()
	e.verifyDomain(owner, "northquay.co")
	hook := owner.createHook(map[string]any{"url": rcv.URL(), "events": []string{events.MailboxCreated}})

	// A failure is retried, and the retry succeeds.
	rcv.status.Store(500)
	owner.post("/admin/mailboxes", map[string]any{"address": "a@northquay.co", "type": "shared"}).want(200)
	owner.waitDelivery(hook.ID, func(d webhook.Delivery) bool {
		return d.Attempts >= 1 && d.ResponseStatus != nil && *d.ResponseStatus == 500
	})
	rcv.status.Store(200)
	ok := owner.waitDelivery(hook.ID, func(d webhook.Delivery) bool { return d.Status == "succeeded" })
	if ok.Attempts != 2 || rcv.count(events.MailboxCreated) != 2 {
		t.Fatalf("delivery = %+v, requests = %d", ok, rcv.count(events.MailboxCreated))
	}
	// Retries carry the same event id.
	reqs := rcv.requests()
	if reqs[0].Event.ID != reqs[1].Event.ID {
		t.Fatal("a retry changed the event id")
	}

	// An endpoint that fails every attempt is turned off, and the admins
	// are told.
	rcv.status.Store(503)
	owner.post("/admin/mailboxes", map[string]any{"address": "b@northquay.co", "type": "shared"}).want(200)
	failed := owner.waitDelivery(hook.ID, func(d webhook.Delivery) bool { return d.Status == "failed" })
	if failed.Attempts != 3 || failed.ResponseStatus == nil || *failed.ResponseStatus != 503 {
		t.Fatalf("failed delivery = %+v", failed)
	}
	var ep webhook.Endpoint
	owner.get("/admin/webhooks/" + hook.ID.String()).want(200).decode(&ep)
	if ep.Enabled || ep.DisabledAt == nil || !strings.Contains(ep.DisabledReason, "HTTP 503") || ep.ConsecutiveFailures != 3 {
		t.Fatalf("endpoint after failing = %+v", ep)
	}
	notes := mailer.all()
	if len(notes) != 1 || notes[0].To != "owner@northquay.co" || !strings.Contains(notes[0].Text, rcv.URL()) {
		t.Fatalf("notices = %+v", notes)
	}
	if logs := string(owner.get("/admin/audit-logs").want(200).Body); !strings.Contains(logs, "webhook.disabled") {
		t.Fatalf("no audit entry: %s", logs)
	}

	// A disabled endpoint gets nothing new, and cannot be redelivered to.
	n := len(owner.hookDeliveries(hook.ID))
	owner.post("/admin/mailboxes", map[string]any{"address": "c@northquay.co", "type": "shared"}).want(200)
	if len(owner.hookDeliveries(hook.ID)) != n {
		t.Fatal("a disabled endpoint got a delivery")
	}
	owner.post("/admin/webhooks/"+hook.ID.String()+"/deliveries/"+failed.ID.String()+"/redeliver", nil).wantError(409, "webhook_disabled")

	// Turned on again it starts afresh, and the failed event can be sent
	// again.
	rcv.status.Store(204)
	owner.do("PATCH", "/admin/webhooks/"+hook.ID.String(), map[string]any{"enabled": true}).want(200).decode(&ep)
	if !ep.Enabled || ep.DisabledReason != "" || ep.ConsecutiveFailures != 0 {
		t.Fatalf("re-enabled = %+v", ep)
	}
	var again webhook.Delivery
	owner.post("/admin/webhooks/"+hook.ID.String()+"/deliveries/"+failed.ID.String()+"/redeliver", nil).want(200).decode(&again)
	owner.waitDelivery(hook.ID, func(d webhook.Delivery) bool { return d.ID == again.ID && d.Status == "succeeded" })

	// Turning it off by hand says so, and sends no notice.
	owner.do("PATCH", "/admin/webhooks/"+hook.ID.String(), map[string]any{"enabled": false}).want(200).decode(&ep)
	if ep.Enabled || ep.DisabledReason == "" || len(mailer.all()) != 1 {
		t.Fatalf("turned off = %+v", ep)
	}
}

func TestWebhookRefusesPrivateAddresses(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	for url, code := range map[string]string{
		"https://127.0.0.1/hook":          "private_address",
		"https://10.0.0.8/hook":           "private_address",
		"https://[::1]/hook":              "private_address",
		"https://169.254.169.254/latest":  "private_address",
		"https://localhost/hook":          "private_address",
		"https://db.internal/hook":        "private_address",
		"https://intranet/hook":           "private_address",
		"http://hooks.example.org/x":      "https_required",
		"ftp://hooks.example.org/x":       "https_required",
		"https://user:pw@example.org/x":   "invalid_webhook_url",
		"not a url":                       "invalid_webhook_url",
		"https://hooks.example.org/x#top": "invalid_webhook_url",
	} {
		owner.post("/admin/webhooks", map[string]any{"url": url, "events": []string{events.UserCreated}}).wantError(400, code)
	}

	// A name that passes the first check but connects to a private address
	// is refused when the request is made (as after a DNS change).
	rcv := startHookReceiver(t)
	e.trustReceiver(rcv)
	hook := owner.createHook(map[string]any{"url": rcv.URL(), "events": []string{events.UserCreated}})
	e.webhooks.SetHTTPClient(webhook.NewClient(), false)
	var d webhook.Delivery
	owner.post("/admin/webhooks/"+hook.ID.String()+"/test", nil).want(200).decode(&d)
	if d.Status != "failed" || d.ResponseStatus != nil || !strings.Contains(d.Error, "public internet") {
		t.Fatalf("delivery to a private address = %+v", d)
	}
	if len(rcv.requests()) != 0 {
		t.Fatal("the private address was reached")
	}

	// Redirects are not followed (they could point anywhere).
	e.trustReceiver(rcv)
	rcv.status.Store(http.StatusFound)
	owner.post("/admin/webhooks/"+hook.ID.String()+"/test", nil).want(200).decode(&d)
	if d.Status != "failed" || d.ResponseStatus == nil || *d.ResponseStatus != 302 || !strings.Contains(d.Error, "Redirects") {
		t.Fatalf("delivery answered with a redirect = %+v", d)
	}
	if len(rcv.requests()) != 1 {
		t.Fatalf("requests = %d, want 1 (the redirect not followed)", len(rcv.requests()))
	}
}

func TestWebhookTenantIsolation(t *testing.T) {
	e := newEnv(t)
	rcv := startHookReceiver(t)
	e.trustReceiver(rcv)
	ownerA := e.setup()
	ownerB, _ := e.otherTenant("Rival Ltd", "owner@rival.example")
	e.verifyDomain(ownerA, "northquay.co")
	e.verifyDomain(ownerB, "rival.example")
	var boxA directory.MailboxView
	ownerA.post("/admin/mailboxes", map[string]any{"address": "team@northquay.co", "type": "shared"}).want(200).decode(&boxA)

	hookA := ownerA.createHook(map[string]any{"url": rcv.URL() + "?a", "events": []string{events.MessageReceived, events.MailboxCreated}})
	hookB := ownerB.createHook(map[string]any{"url": rcv.URL() + "?b", "events": []string{events.MessageReceived, events.MailboxCreated}})

	// A's events reach only A's endpoint.
	e.deliver("From: x@sender.example\r\nSubject: A only\r\n\r\nhi\r\n", "team@northquay.co")
	ownerA.waitDelivery(hookA.ID, func(d webhook.Delivery) bool { return d.EventType == events.MessageReceived && d.Status == "succeeded" })
	ownerB.post("/admin/mailboxes", map[string]any{"address": "ops@rival.example", "type": "shared"}).want(200)
	ownerB.waitDelivery(hookB.ID, func(d webhook.Delivery) bool { return d.EventType == events.MailboxCreated && d.Status == "succeeded" })
	for _, d := range ownerB.hookDeliveries(hookB.ID) {
		if d.EventType == events.MessageReceived {
			t.Fatalf("B heard about A's mail: %+v", d)
		}
	}
	for _, d := range ownerA.hookDeliveries(hookA.ID) {
		if d.EventType == events.MailboxCreated {
			t.Fatalf("A heard about B's mailbox: %+v", d)
		}
	}
	for _, r := range rcv.requests() {
		if strings.Contains(string(r.Body), "rival") && r.Header.Get(webhook.HeaderEvent) != "" {
			var ws string
			_ = e.store.Pool().QueryRow(context.Background(), `SELECT t.id::text FROM tenants t JOIN webhook_endpoints w ON w.tenant_id = t.id WHERE w.id = $1`, hookB.ID).Scan(&ws)
			if r.Event.WorkspaceID != ws {
				t.Fatalf("B's event went to A's endpoint: %s", r.Body)
			}
		}
	}

	// B cannot see or touch A's endpoint or its deliveries.
	delivery := ownerA.hookDeliveries(hookA.ID)[0]
	a := hookA.ID.String()
	ownerB.get("/admin/webhooks/"+a).wantError(404, "not_found")
	ownerB.do("PATCH", "/admin/webhooks/"+a, map[string]any{"url": "https://evil.example/x"}).wantError(404, "not_found")
	ownerB.post("/admin/webhooks/"+a+"/rotate-secret", nil).wantError(404, "not_found")
	ownerB.post("/admin/webhooks/"+a+"/test", nil).wantError(404, "not_found")
	ownerB.get("/admin/webhooks/"+a+"/deliveries").wantError(404, "not_found")
	ownerB.post("/admin/webhooks/"+a+"/deliveries/"+delivery.ID.String()+"/redeliver", nil).wantError(404, "not_found")
	ownerB.post("/admin/webhooks/"+hookB.ID.String()+"/deliveries/"+delivery.ID.String()+"/redeliver", nil).wantError(404, "not_found")
	ownerB.do("DELETE", "/admin/webhooks/"+a, nil).wantError(404, "not_found")
	// Nor point an endpoint at A's mailbox.
	ownerB.post("/admin/webhooks", map[string]any{"url": rcv.URL(), "events": []string{events.MessageReceived}, "mailbox_ids": []uuid.UUID{boxA.ID}}).wantError(404, "not_found")
	if body := string(ownerB.get("/admin/webhooks").want(200).Body); strings.Contains(body, a) {
		t.Fatalf("B's list shows A's endpoint: %s", body)
	}
	var ep webhook.Endpoint
	ownerA.get("/admin/webhooks/" + a).want(200).decode(&ep)
	if !ep.Enabled || ep.URL != rcv.URL()+"?a" {
		t.Fatalf("A's endpoint changed: %+v", ep)
	}
}
