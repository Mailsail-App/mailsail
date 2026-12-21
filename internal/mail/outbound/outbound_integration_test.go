//go:build integration

package outbound

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-smtp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	promtest "github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/domain/domaintest"
	"github.com/mailsail-app/mailsail/internal/mail/inbound"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/mail/msgauth"
	"github.com/mailsail-app/mailsail/internal/mail/relay"
	"github.com/mailsail-app/mailsail/internal/obs"
	"github.com/mailsail-app/mailsail/internal/queue"
	"github.com/mailsail-app/mailsail/internal/secretbox"
	"github.com/mailsail-app/mailsail/internal/storage"
	"github.com/mailsail-app/mailsail/internal/testutil"
)

func TestMain(m *testing.M) { testutil.RunWithPostgres(m) }

// relayMsg is one message the fake relay accepted.
type relayMsg struct {
	from  string
	rcpts []string
	raw   []byte
}

// fakeRelay is an SMTP relay that records what it gets and can be told to
// refuse.
type fakeRelay struct {
	mu   sync.Mutex
	msgs []relayMsg
	// reply is the SMTP code DATA answers with; 0 accepts.
	reply atomic.Int32
	port  int
}

func (f *fakeRelay) NewSession(*smtp.Conn) (smtp.Session, error) { return &relaySession{f: f}, nil }

type relaySession struct {
	f     *fakeRelay
	from  string
	rcpts []string
}

func (s *relaySession) Mail(from string, _ *smtp.MailOptions) error { s.from = from; return nil }
func (s *relaySession) Rcpt(to string, _ *smtp.RcptOptions) error {
	s.rcpts = append(s.rcpts, to)
	return nil
}
func (s *relaySession) Data(r io.Reader) error {
	raw, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if code := int(s.f.reply.Load()); code != 0 {
		return &smtp.SMTPError{Code: code, Message: fmt.Sprintf("relay refuses (%d)", code)}
	}
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	s.f.msgs = append(s.f.msgs, relayMsg{from: s.from, rcpts: s.rcpts, raw: raw})
	return nil
}
func (s *relaySession) Reset()        { s.from, s.rcpts = "", nil }
func (s *relaySession) Logout() error { return nil }

func (f *fakeRelay) received() []relayMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.msgs)
}

type env struct {
	t       *testing.T
	ctx     context.Context
	pool    *pgxpool.Pool
	store   *db.Store
	dns     *domaintest.Resolver
	box     *secretbox.Box
	relays  *relay.Service
	svc     *Service
	client  *queue.Client
	relay   *fakeRelay
	reg     *prometheus.Registry
	tenant  uuid.UUID
	alice   *auth.Identity // owner of alice@northquay.test
	reader  *auth.Identity // read-only member of alice's mailbox
	mailbox uuid.UUID
	prov    relay.View
}

func newEnv(t *testing.T, start bool) *env {
	t.Helper()
	ctx := context.Background()
	e := &env{t: t, ctx: ctx, dns: domaintest.New(), reg: prometheus.NewRegistry()}
	pool, err := db.Open(ctx, testutil.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	e.pool, e.store = pool, db.NewStore(pool)
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	if e.box, err = secretbox.New(key); err != nil {
		t.Fatal(err)
	}
	logger := obs.NewLogger(io.Discard, slog.LevelError, "json")
	pub, _ := url.Parse("https://mail.northquay.test")
	e.relays = relay.New(e.store, e.box, nil, inbound.NewMetrics(e.reg), pub, logger)
	e.svc = New(e.store, blobs, e.box, e.relays, NewMetrics(e.reg), logger, Options{})
	e.relays.SetEventSink(e.svc)
	if e.client, err = queue.New(pool, logger, e.reg, queue.Config{Register: []func(*river.Workers){e.svc.Register}}); err != nil {
		t.Fatal(err)
	}
	e.svc.SetQueue(e.client)
	e.startRelay()
	e.seed()
	if start {
		if err := e.client.Start(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = e.client.Stop(sctx)
		})
	}
	return e
}

func (e *env) startRelay() {
	e.relay = &fakeRelay{}
	srv := smtp.NewServer(e.relay)
	srv.Domain = "relay.test"
	srv.AllowInsecureAuth = true
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		e.t.Fatal(err)
	}
	e.relay.port = l.Addr().(*net.TCPAddr).Port
	go func() { _ = srv.Serve(l) }()
	e.t.Cleanup(func() { srv.Close() })
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, sql, args...); err != nil {
		e.t.Fatal(err)
	}
}

// seed creates a workspace with an active domain (with a real DKIM key
// published in the fake DNS), alice's mailbox and an alias, a read-only
// member, a domain still waiting for DNS, and an SMTP relay.
func (e *env) seed() {
	id := func() uuid.UUID { return uuid.Must(uuid.NewV7()) }
	e.tenant = id()
	e.exec(`INSERT INTO tenants (id, name) VALUES ($1, 'North Quay')`, e.tenant)
	alice, reader := id(), id()
	e.exec(`INSERT INTO users (id, tenant_id, email, role, password_hash) VALUES
	        ($1, $3, 'alice@northquay.test', 'owner', 'x'), ($2, $3, 'reader@northquay.test', 'member', 'x')`, alice, reader, e.tenant)
	e.alice = &auth.Identity{UserID: alice, TenantID: e.tenant, Email: "alice@northquay.test", Role: "owner"}
	e.reader = &auth.Identity{UserID: reader, TenantID: e.tenant, Email: "reader@northquay.test", Role: "member"}

	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		e.t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	pubDER, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	dom, pending := id(), id()
	sealed, err := e.box.Seal(der, "dkim:"+dom.String())
	if err != nil {
		e.t.Fatal(err)
	}
	pub := base64.StdEncoding.EncodeToString(pubDER)
	e.exec(`INSERT INTO domains (id, tenant_id, name, status, verified_at, dkim_selector, dkim_private_key_enc, dkim_public_key) VALUES
	        ($1, $3, 'northquay.test', 'active', now(), 'ms1', $4, $5),
	        ($2, $3, 'pending.test', 'pending', NULL, 'ms1', $4, $5)`, dom, pending, e.tenant, sealed, pub)
	e.dns.SetTXT("ms1._domainkey.northquay.test", "v=DKIM1; k=rsa; p="+pub)

	e.mailbox = id()
	pendingBox := id()
	e.exec(`INSERT INTO mailboxes (id, tenant_id, domain_id, address, type) VALUES
	        ($1, $3, $4, 'alice@northquay.test', 'personal'), ($2, $3, $5, 'alice@pending.test', 'personal')`,
		e.mailbox, pendingBox, e.tenant, dom, pending)
	e.exec(`INSERT INTO mailbox_members (mailbox_id, user_id, tenant_id, permission) VALUES
	        ($1, $3, $5, 'owner'), ($1, $4, $5, 'read'), ($2, $3, $5, 'owner')`, e.mailbox, pendingBox, alice, reader, e.tenant)
	e.exec(`INSERT INTO aliases (id, tenant_id, mailbox_id, domain_id, address, is_catch_all) VALUES ($1, $2, $3, $4, 'hello@northquay.test', false)`,
		id(), e.tenant, e.mailbox, dom)

	e.prov, err = e.relays.Create(e.ctx, e.alice, relay.CreateInput{
		Kind: relay.KindSMTP, Name: "Test relay", Send: true, Host: "127.0.0.1", Port: e.relay.port, TLS: "none",
	}, auth.Meta{})
	if err != nil {
		e.t.Fatal(err)
	}
	if !e.prov.IsDefault {
		e.t.Fatal("first sending relay is not the default")
	}
}

func (e *env) job(id uuid.UUID) dbgen.OutboundJob {
	e.t.Helper()
	var j dbgen.OutboundJob
	err := e.store.Tenant(e.ctx, e.tenant, func(q *dbgen.Queries) error {
		var err error
		j, err = q.GetOutboundJob(e.ctx, id)
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return j
}

func (e *env) waitJob(id uuid.UUID, cond func(dbgen.OutboundJob) bool) dbgen.OutboundJob {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		j := e.job(id)
		if cond(j) {
			return j
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("job %s stuck: %+v", id, j)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (e *env) folderMessages(role string) []dbgen.ListMessagesRow {
	e.t.Helper()
	var out []dbgen.ListMessagesRow
	err := e.store.Tenant(e.ctx, e.tenant, func(q *dbgen.Queries) error {
		f, err := q.FolderByRole(e.ctx, dbgen.FolderByRoleParams{MailboxID: e.mailbox, Role: &role})
		if err != nil {
			return err
		}
		out, err = q.ListMessages(e.ctx, dbgen.ListMessagesParams{FolderID: f.ID, Lim: 100})
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func simple(to ...string) SendInput {
	return SendInput{From: "alice@northquay.test", To: to, Subject: "Hello", Text: "Hi there."}
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != code {
		t.Fatalf("got %v, want %s", err, code)
	}
}

func TestSendThroughRelay(t *testing.T) {
	e := newEnv(t, true)
	res, err := e.svc.Send(e.ctx, e.alice, SendInput{
		From: "alice@northquay.test", FromName: "Alice Example",
		To: []string{"Bob <bob@example.org>"}, Cc: []string{"carol@example.org"}, Bcc: []string{"dave@example.org", "BOB@example.org"},
		Subject: "季度报告 Q3", Text: "Numbers attached.\nSee you.", HTML: "<p>Numbers <b>attached</b>.</p>",
		Attachments: []AttachmentInput{{Filename: "q3.pdf", ContentType: "application/pdf", Content: []byte("%PDF-1.4 test")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "queued" || len(res.Recipients) != 3 || len(res.Removed) != 0 {
		t.Fatalf("%+v", res)
	}
	j := e.waitJob(res.JobID, func(j dbgen.OutboundJob) bool { return j.Status == "sent" })
	got := e.relay.received()
	if len(got) != 1 {
		t.Fatalf("relay got %d messages", len(got))
	}
	m := got[0]
	slices.Sort(m.rcpts)
	if m.from != "alice@northquay.test" || !slices.Equal(m.rcpts, []string{"bob@example.org", "carol@example.org", "dave@example.org"}) {
		t.Errorf("envelope %q → %v", m.from, m.rcpts)
	}
	if strings.Contains(string(m.raw), "dave@") {
		t.Error("Bcc recipient visible in the message")
	}
	p := mailmime.ParseBytes(m.raw)
	if p.Subject != "季度报告 Q3" || p.From.Name != "Alice Example" || !strings.Contains(p.Text, "Numbers attached.\nSee you.") ||
		!strings.Contains(p.HTML, "<b>attached</b>") || len(p.Attachments) != 1 || p.Attachments[0].Filename != "q3.pdf" {
		t.Errorf("message: %+v", p)
	}
	if j.ProviderMsgID == nil || *j.ProviderMsgID != p.MessageID || !strings.HasSuffix(p.MessageID, "@northquay.test") {
		t.Errorf("provider id %v, Message-ID %q", j.ProviderMsgID, p.MessageID)
	}
	// The relay passes the message through, so Mailsail signed it with the
	// domain's key: DKIM verifies against the published record and DMARC
	// passes on alignment.
	e.dns.SetTXT("_dmarc.northquay.test", "v=DMARC1; p=reject")
	auth := msgauth.New(e.dns).Check(e.ctx, msgauth.Input{Raw: m.raw, FromDomain: "northquay.test", MailFrom: m.from})
	if auth.DKIM != msgauth.Pass || !slices.Contains(auth.DKIMDomains, "northquay.test") || auth.DMARC != msgauth.Pass {
		t.Errorf("auth on the sent message: %+v", auth)
	}

	sent := e.folderMessages("sent")
	if len(sent) != 1 || sent[0].ID != res.MessageID || !slices.Contains(sent[0].Keywords, "$seen") || !sent[0].HasAttachment {
		t.Fatalf("Sent folder: %+v", sent)
	}
	d, err := e.svc.DeliveryStatus(e.ctx, e.alice, res.MessageID)
	if err != nil || len(d) != 1 || d[0].Status != "sent" || len(d[0].Recipients) != 3 {
		t.Fatalf("delivery status %+v %v", d, err)
	}
	if _, err := e.svc.DeliveryStatus(e.ctx, e.reader, res.MessageID); err != nil {
		t.Errorf("read-only member cannot see delivery status: %v", err)
	}
}

func TestSenderChecks(t *testing.T) {
	e := newEnv(t, false)
	ctx := e.ctx
	_, err := e.svc.Send(ctx, e.alice, SendInput{From: "someone@northquay.test", To: []string{"x@example.org"}})
	wantCode(t, err, "sender_not_allowed")
	_, err = e.svc.Send(ctx, e.alice, SendInput{From: "alice@elsewhere.example", To: []string{"x@example.org"}})
	wantCode(t, err, "sender_not_allowed")
	_, err = e.svc.Send(ctx, e.reader, simple("x@example.org"))
	wantCode(t, err, "sender_not_allowed") // read-only members cannot send
	_, err = e.svc.Send(ctx, e.alice, SendInput{From: "alice@pending.test", To: []string{"x@example.org"}})
	wantCode(t, err, "domain_not_ready")
	_, err = e.svc.Send(ctx, e.alice, simple())
	wantCode(t, err, "no_recipients")
	_, err = e.svc.Send(ctx, e.alice, simple("not an address"))
	wantCode(t, err, "invalid_recipient")
	many := make([]string, 51)
	for i := range many {
		many[i] = fmt.Sprintf("r%d@example.org", i)
	}
	_, err = e.svc.Send(ctx, e.alice, simple(many...))
	wantCode(t, err, "too_many_recipients")
	if _, err := e.svc.Send(ctx, e.alice, simple(many[:50]...)); err != nil {
		t.Errorf("50 recipients refused: %v", err)
	}
	big := SendInput{From: "alice@northquay.test", To: []string{"x@example.org"}, Attachments: []AttachmentInput{{Filename: "big.bin", Content: make([]byte, 20<<20)}}}
	_, err = e.svc.Send(ctx, e.alice, big)
	wantCode(t, err, "message_too_large")
	other := uuid.Must(uuid.NewV7())
	_, err = e.svc.Send(ctx, e.alice, SendInput{From: "alice@northquay.test", To: []string{"x@example.org"}, InReplyTo: &other})
	wantCode(t, err, "invalid_in_reply_to")

	// An alias of the mailbox is a valid sender.
	res, err := e.svc.Send(ctx, e.alice, SendInput{From: "hello@northquay.test", To: []string{"x@example.org"}, Subject: "From the alias"})
	if err != nil {
		t.Fatalf("alias: %v", err)
	}
	if j := e.job(res.JobID); j.MailFrom != "hello@northquay.test" {
		t.Errorf("mail from %q", j.MailFrom)
	}

	// Without a sending relay nothing can be queued.
	if err := e.relays.Delete(ctx, e.alice, e.prov.ID, auth.Meta{}); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Send(ctx, e.alice, simple("x@example.org"))
	wantCode(t, err, "no_sending_relay")
}

func TestReplyJoinsThread(t *testing.T) {
	e := newEnv(t, true)
	first, err := e.svc.Send(e.ctx, e.alice, simple("bob@example.org"))
	if err != nil {
		t.Fatal(err)
	}
	reply := simple("bob@example.org")
	reply.Subject, reply.InReplyTo = "Re: Hello", &first.MessageID
	second, err := e.svc.Send(e.ctx, e.alice, reply)
	if err != nil {
		t.Fatal(err)
	}
	e.waitJob(first.JobID, func(j dbgen.OutboundJob) bool { return j.Status == "sent" })
	e.waitJob(second.JobID, func(j dbgen.OutboundJob) bool { return j.Status == "sent" })
	sent := e.folderMessages("sent")
	if len(sent) != 2 || sent[0].ThreadID != sent[1].ThreadID {
		t.Fatalf("reply not in the same thread: %+v", sent)
	}
	// Once the reply is out, the message it answers carries $answered.
	for _, m := range sent {
		if answered := slices.Contains(m.Keywords, "$answered"); answered != (m.ID == first.MessageID) {
			t.Errorf("message %q: $answered is %v", m.Subject, answered)
		}
	}
	var p, parent *mailmime.Message
	for _, m := range e.relay.received() { // the two may arrive in either order
		if pm := mailmime.ParseBytes(m.raw); pm.Subject == "Re: Hello" {
			p = pm
		} else {
			parent = pm
		}
	}
	if len(p.InReplyTo) != 1 || p.InReplyTo[0] != parent.MessageID || !slices.Contains(p.References, parent.MessageID) {
		t.Errorf("threading headers: %v %v", p.InReplyTo, p.References)
	}
}

// M3 acceptance: temporary relay errors are retried with exponential
// backoff; after 72 hours the message fails and the sender gets a bounce
// notice.
func TestTemporaryFailuresBackOffThenFail(t *testing.T) {
	e := newEnv(t, true)
	e.relay.reply.Store(451)
	res, err := e.svc.Send(e.ctx, e.alice, simple("bob@example.org"))
	if err != nil {
		t.Fatal(err)
	}
	j := e.waitJob(res.JobID, func(j dbgen.OutboundJob) bool {
		return j.Attempts == 1 && j.Status == "queued" && j.NextAttemptAt != nil
	})
	if wait := time.Until(*j.NextAttemptAt); wait < 50*time.Second || wait > 70*time.Second {
		t.Errorf("first retry in %v, want about a minute", wait)
	}
	if !strings.Contains(j.LastError, "451") {
		t.Errorf("last error %q", j.LastError)
	}
	// Later attempts wait longer: run two more by hand.
	for want := 2; want <= 3; want++ {
		err := e.svc.attempt(e.ctx, e.tenant, res.JobID)
		var snooze *river.JobSnoozeError
		if !errors.As(err, &snooze) || snooze.Duration != backoff(want) {
			t.Fatalf("attempt %d: %v, want snooze %v", want, err, backoff(want))
		}
	}

	// 72 hours later the next temporary failure gives up.
	e.svc.now = func() time.Time { return time.Now().Add(RetryWindow + time.Minute) }
	if err := e.svc.attempt(e.ctx, e.tenant, res.JobID); err != nil {
		t.Fatal(err)
	}
	j = e.job(res.JobID)
	if j.Status != "failed" || !strings.Contains(j.LastError, "72 hours") {
		t.Fatalf("%+v", j)
	}
	inbox := e.folderMessages("inbox")
	if len(inbox) != 1 || !strings.HasPrefix(inbox[0].Subject, "Undelivered: Hello") || inbox[0].FromAddr != "mailer-daemon@northquay.test" {
		t.Fatalf("bounce notice: %+v", inbox)
	}
	d, _ := e.svc.DeliveryStatus(e.ctx, e.alice, res.MessageID)
	if d[0].Recipients[0].Status != "failed" {
		t.Errorf("%+v", d)
	}
	// A failed job is never sent, however often it runs.
	e.relay.reply.Store(0)
	if err := e.svc.attempt(e.ctx, e.tenant, res.JobID); err != nil || len(e.relay.received()) != 0 {
		t.Fatalf("failed job sent: %v", err)
	}
}

func TestPermanentFailureBouncesAtOnce(t *testing.T) {
	e := newEnv(t, true)
	e.relay.reply.Store(554)
	res, err := e.svc.Send(e.ctx, e.alice, simple("bob@example.org"))
	if err != nil {
		t.Fatal(err)
	}
	j := e.waitJob(res.JobID, func(j dbgen.OutboundJob) bool { return j.Status == "failed" })
	if j.Attempts != 1 || !strings.Contains(j.LastError, "554") {
		t.Errorf("%+v", j)
	}
	if inbox := e.folderMessages("inbox"); len(inbox) != 1 {
		t.Errorf("bounce notices: %d", len(inbox))
	}
}

// M3 acceptance: running the same job more than once, even at the same
// time, sends one message.
func TestRepeatedAttemptsSendOnce(t *testing.T) {
	e := newEnv(t, false) // no workers: the test runs the attempts itself
	res, err := e.svc.Send(e.ctx, e.alice, simple("bob@example.org"))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = e.svc.attempt(e.ctx, e.tenant, res.JobID)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		var snooze *river.JobSnoozeError
		if err != nil && !errors.As(err, &snooze) {
			t.Errorf("attempt: %v", err)
		}
	}
	for range 3 {
		_ = e.svc.attempt(e.ctx, e.tenant, res.JobID)
	}
	if n := len(e.relay.received()); n != 1 {
		t.Fatalf("relay got %d copies", n)
	}
	if j := e.job(res.JobID); j.Status != "sent" || j.Attempts != 1 {
		t.Errorf("%+v", j)
	}
	// The queued River job, when it finally runs, finds nothing to do.
	if err := e.client.Start(e.ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.client.Stop(context.Background()) })
	time.Sleep(500 * time.Millisecond)
	if n := len(e.relay.received()); n != 1 {
		t.Fatalf("relay got %d copies after the queue ran", n)
	}
}

// A worker that died after the relay accepted the message, before it was
// recorded, leaves a lease; once that runs out the job can be sent again
// (with the same idempotency key, which Resend uses to drop the repeat).
func TestExpiredLeaseIsRetaken(t *testing.T) {
	e := newEnv(t, false)
	res, err := e.svc.Send(e.ctx, e.alice, simple("bob@example.org"))
	if err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE outbound_jobs SET status = 'sending', attempts = 1, lease_until = now() + interval '5 minutes' WHERE id = $1`, res.JobID)
	err = e.svc.attempt(e.ctx, e.tenant, res.JobID)
	var snooze *river.JobSnoozeError
	if !errors.As(err, &snooze) || len(e.relay.received()) != 0 {
		t.Fatalf("live lease overtaken: %v", err)
	}
	e.exec(`UPDATE outbound_jobs SET lease_until = now() - interval '1 second' WHERE id = $1`, res.JobID)
	if err := e.svc.attempt(e.ctx, e.tenant, res.JobID); err != nil {
		t.Fatal(err)
	}
	if j := e.job(res.JobID); j.Status != "sent" || j.Attempts != 2 {
		t.Errorf("%+v", j)
	}
}

// M3 acceptance: after a hard bounce or a complaint the address is
// suppressed, and later messages leave it out and say so.
func TestBouncesAndComplaintsSuppress(t *testing.T) {
	e := newEnv(t, true)
	res, err := e.svc.Send(e.ctx, e.alice, simple("gone@example.org", "angry@example.org", "fine@example.org"))
	if err != nil {
		t.Fatal(err)
	}
	j := e.waitJob(res.JobID, func(j dbgen.OutboundJob) bool { return j.Status == "sent" })
	var p dbgen.SenderProvider
	_ = e.store.Tenant(e.ctx, e.tenant, func(q *dbgen.Queries) error {
		var err error
		p, err = q.GetProvider(e.ctx, e.prov.ID)
		return err
	})
	evs := []relay.DeliveryEvent{
		{ProviderMessageID: *j.ProviderMsgID, Recipient: "Gone@example.org", Type: relay.EventBouncedHard, Detail: "550 5.1.1 no such user", ExternalID: "b1"},
		{ProviderMessageID: *j.ProviderMsgID, Recipient: "angry@example.org", Type: relay.EventComplaint, Detail: "abuse", ExternalID: "c1"},
		{ProviderMessageID: *j.ProviderMsgID, Recipient: "fine@example.org", Type: relay.EventBouncedSoft, Detail: "mailbox full", ExternalID: "s1"},
		{ProviderMessageID: "unknown-message", Recipient: "x@example.org", Type: relay.EventBouncedHard, ExternalID: "u1"},
	}
	for range 2 { // a repeated webhook changes nothing
		if err := e.svc.RecordEvents(e.ctx, p, evs); err != nil {
			t.Fatal(err)
		}
	}
	sup, err := e.svc.ListSuppressions(e.ctx, e.alice, "")
	if err != nil || len(sup) != 2 {
		t.Fatalf("suppressions %+v %v", sup, err)
	}
	d, _ := e.svc.DeliveryStatus(e.ctx, e.alice, res.MessageID)
	status := map[string]string{}
	for _, r := range d[0].Recipients {
		status[r.Address] = r.Status
	}
	if status["gone@example.org"] != "bounced_hard" || status["angry@example.org"] != "complaint" || status["fine@example.org"] != "bounced_soft" {
		t.Errorf("%v", status)
	}

	again, err := e.svc.Send(e.ctx, e.alice, simple("GONE@example.org", "fine@example.org"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(again.Recipients, []string{"fine@example.org"}) || len(again.Removed) != 1 ||
		again.Removed[0].Address != "gone@example.org" || again.Removed[0].Reason != "hard_bounce" {
		t.Fatalf("%+v", again)
	}
	e.waitJob(again.JobID, func(j dbgen.OutboundJob) bool { return j.Status == "sent" })
	last := e.relay.received()[1]
	if !slices.Equal(last.rcpts, []string{"fine@example.org"}) || strings.Contains(strings.ToLower(string(last.raw)), "gone@") {
		t.Errorf("suppressed address still in the message: %v", last.rcpts)
	}
	_, err = e.svc.Send(e.ctx, e.alice, simple("gone@example.org", "angry@example.org"))
	wantCode(t, err, "all_recipients_suppressed")

	// An admin can take an address off the list, and add one by hand.
	if err := e.svc.RemoveSuppression(e.ctx, e.alice, "gone@example.org", auth.Meta{}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Send(e.ctx, e.alice, simple("gone@example.org")); err != nil {
		t.Errorf("after removal: %v", err)
	}
	if _, err := e.svc.AddSuppression(e.ctx, e.alice, SuppressionInput{Address: "Manual <manual@example.org>"}, auth.Meta{}); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.AddSuppression(e.ctx, e.alice, SuppressionInput{Address: "manual@example.org"}, auth.Meta{})
	wantCode(t, err, "already_suppressed")
	if sup, _ := e.svc.ListSuppressions(e.ctx, e.alice, "manual"); len(sup) != 1 || sup[0].Reason != "manual" {
		t.Errorf("%+v", sup)
	}
}

// M3 acceptance: over the daily limit, sending is refused with a clear
// error code.
func TestDailyLimit(t *testing.T) {
	e := newEnv(t, false)
	limit := 3
	if _, err := e.svc.UpdateSettings(e.ctx, e.alice, SettingsInput{DailyLimit: &limit}, auth.Meta{}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Send(e.ctx, e.alice, simple("a@example.org", "b@example.org")); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.Send(e.ctx, e.alice, simple("c@example.org", "d@example.org"))
	wantCode(t, err, "daily_send_limit_reached")
	var ae *apperr.Error
	if errors.As(err, &ae); ae.Status != 429 {
		t.Errorf("status %d", ae.Status)
	}
	if _, err := e.svc.Send(e.ctx, e.alice, simple("c@example.org")); err != nil {
		t.Errorf("the last recipient of the day: %v", err)
	}
	st, err := e.svc.Settings(e.ctx, e.alice)
	if err != nil || st.UsedToday != 3 || *st.Effective != 3 || !st.Editable {
		t.Fatalf("%+v %v", st, err)
	}
	// Yesterday's sending does not count.
	e.exec(`UPDATE outbound_jobs SET created_at = now() - interval '1 day'`)
	if _, err := e.svc.Send(e.ctx, e.alice, simple("e@example.org")); err != nil {
		t.Errorf("new day: %v", err)
	}
	// Back to the installation default: none.
	if st, err := e.svc.UpdateSettings(e.ctx, e.alice, SettingsInput{}, auth.Meta{}); err != nil || st.Effective != nil {
		t.Errorf("%+v %v", st, err)
	}
	zero := 0
	_, err = e.svc.UpdateSettings(e.ctx, e.alice, SettingsInput{DailyLimit: &zero}, auth.Meta{})
	wantCode(t, err, "invalid_limit")

	// On the hosted service the plan sets the limit.
	e.svc.multiTenant = true
	_, err = e.svc.UpdateSettings(e.ctx, e.alice, SettingsInput{DailyLimit: &limit}, auth.Meta{})
	wantCode(t, err, "limit_set_by_plan")
	e.svc.multiTenant, e.svc.defaultDailyLimit = false, 1
	_, err = e.svc.Send(e.ctx, e.alice, simple("f@example.org"))
	wantCode(t, err, "daily_send_limit_reached")
}

// A relay can only report events about its own workspace's messages.
func TestEventsStayInTheirWorkspace(t *testing.T) {
	e := newEnv(t, true)
	res, err := e.svc.Send(e.ctx, e.alice, simple("bob@example.org"))
	if err != nil {
		t.Fatal(err)
	}
	j := e.waitJob(res.JobID, func(j dbgen.OutboundJob) bool { return j.Status == "sent" })
	other := uuid.Must(uuid.NewV7())
	e.exec(`INSERT INTO tenants (id, name) VALUES ($1, 'Other')`, other)
	foreign := dbgen.SenderProvider{ID: e.prov.ID, TenantID: other, Kind: "smtp"}
	err = e.svc.RecordEvents(e.ctx, foreign, []relay.DeliveryEvent{{ProviderMessageID: *j.ProviderMsgID, Recipient: "bob@example.org", Type: relay.EventBouncedHard}})
	if err != nil {
		t.Fatal(err)
	}
	if sup, _ := e.svc.ListSuppressions(e.ctx, e.alice, ""); len(sup) != 0 {
		t.Errorf("foreign event suppressed %+v", sup)
	}
}

// M7 acceptance: in a workspace's first days each user may send to a
// limited number of recipients a day.
func TestNewWorkspacePerUserLimit(t *testing.T) {
	e := newEnv(t, false)
	e.svc.abuse = Abuse{NewDailyPerUser: 3, NewFor: 7 * 24 * time.Hour}
	if _, err := e.svc.Send(e.ctx, e.alice, simple("a@example.org", "b@example.org")); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.Send(e.ctx, e.alice, simple("c@example.org", "d@example.org"))
	wantCode(t, err, "new_workspace_limit")
	var ae *apperr.Error
	if errors.As(err, &ae); ae.Status != 429 || !strings.Contains(ae.Message, "first 7 days") {
		t.Errorf("%d %q", ae.Status, ae.Message)
	}
	st, err := e.svc.Settings(e.ctx, e.alice)
	if err != nil || st.NewUserLimit == nil || *st.NewUserLimit != 3 || st.NewUntil == nil {
		t.Fatalf("%+v %v", st, err)
	}
	// Auto-replies and invitations, sent by Mailsail itself, do not count
	// against any one user; after the first week the cap is gone.
	e.exec(`UPDATE tenants SET created_at = now() - interval '8 days'`)
	if _, err := e.svc.Send(e.ctx, e.alice, simple("c@example.org", "d@example.org")); err != nil {
		t.Errorf("after the first week: %v", err)
	}
	if st, _ := e.svc.Settings(e.ctx, e.alice); st.NewUserLimit != nil {
		t.Errorf("%+v", st)
	}
}

// M7 acceptance: a bounce rate over 5% or a complaint rate over 0.1%
// pauses the workspace's sending and raises an alert.
func TestAutoPause(t *testing.T) {
	e := newEnv(t, true)
	e.svc.abuse = Abuse{AutoPause: true, BounceRate: 0.05, ComplaintRate: 0.001, MinSent: 20}
	var rcpts []string
	for i := range 40 {
		rcpts = append(rcpts, fmt.Sprintf("r%02d@example.org", i))
	}
	res, err := e.svc.Send(e.ctx, e.alice, simple(rcpts...))
	if err != nil {
		t.Fatal(err)
	}
	j := e.waitJob(res.JobID, func(j dbgen.OutboundJob) bool { return j.Status == "sent" })
	var p dbgen.SenderProvider
	_ = e.store.Tenant(e.ctx, e.tenant, func(q *dbgen.Queries) error {
		var err error
		p, err = q.GetProvider(e.ctx, e.prov.ID)
		return err
	})
	report := func(typ string, rcpts ...string) {
		t.Helper()
		var evs []relay.DeliveryEvent
		for _, r := range rcpts {
			evs = append(evs, relay.DeliveryEvent{ProviderMessageID: *j.ProviderMsgID, Recipient: r, Type: typ, ExternalID: typ + r})
		}
		if err := e.svc.RecordEvents(e.ctx, p, evs); err != nil {
			t.Fatal(err)
		}
	}
	paused := func() string {
		st, err := e.svc.Settings(e.ctx, e.alice)
		if err != nil {
			t.Fatal(err)
		}
		if st.PausedAt == nil {
			return ""
		}
		return st.PausedReason
	}

	// 2 of 40 (5%) is not over the line; soft bounces never count.
	report(relay.EventBouncedHard, "r00@example.org", "r01@example.org")
	report(relay.EventBouncedSoft, "r02@example.org", "r03@example.org", "r04@example.org")
	if r := paused(); r != "" {
		t.Fatalf("paused at 5%%: %s", r)
	}
	report(relay.EventBouncedHard, "r05@example.org")
	if r := paused(); r != "bounce_rate" {
		t.Fatalf("paused %q", r)
	}
	if v := promtest.ToFloat64(e.svc.m.Paused.WithLabelValues("bounce_rate")); v != 1 {
		t.Errorf("alert metric %v", v)
	}
	_, err = e.svc.Send(e.ctx, e.alice, simple("new@example.org"))
	wantCode(t, err, "sending_paused")
	var n int
	_ = e.pool.QueryRow(e.ctx, `SELECT count(*) FROM audit_logs WHERE action = 'sending.paused' AND detail->>'reason' = 'bounce_rate'`).Scan(&n)
	if n != 1 {
		t.Errorf("audit entries %d", n)
	}

	// Resuming measures from then on, so the old bounces do not pause it
	// again; too few recipients since then decide nothing.
	if _, err := e.svc.UpdateSettings(e.ctx, e.alice, SettingsInput{Resume: true}, auth.Meta{}); err != nil {
		t.Fatal(err)
	}
	report(relay.EventBouncedHard, "r06@example.org")
	if r := paused(); r != "" {
		t.Fatalf("paused again at once: %s", r)
	}
	if _, err := e.svc.Send(e.ctx, e.alice, simple("new@example.org")); err != nil {
		t.Fatal(err)
	}

	// One complaint in 40 recipients is far over 0.1%.
	e.exec(`UPDATE tenants SET sending_resumed_at = NULL`)
	e.exec(`DELETE FROM delivery_events`)
	report(relay.EventComplaint, "r10@example.org")
	if r := paused(); r != "complaint_rate" {
		t.Fatalf("paused %q", r)
	}
}
