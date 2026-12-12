//go:build integration

package inbound

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-smtp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/domain/domaintest"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/mail/msgauth"
	"github.com/mailsail-app/mailsail/internal/obs"
	"github.com/mailsail-app/mailsail/internal/queue"
	"github.com/mailsail-app/mailsail/internal/storage"
	"github.com/mailsail-app/mailsail/internal/testutil"
)

// The crash test re-runs this binary as a child process that dies mid-job.
const (
	childEnv      = "MAILSAIL_INBOUND_CRASH_CHILD"
	childDBEnv    = "MAILSAIL_INBOUND_CRASH_DB"
	childBlobsEnv = "MAILSAIL_INBOUND_CRASH_BLOBS"
)

func TestMain(m *testing.M) {
	if os.Getenv(childEnv) != "" {
		os.Exit(m.Run())
	}
	os.Exit(testutil.RunWithPostgres(m))
}

// flakyStore is object storage that can be made to fail.
type flakyStore struct {
	storage.Store
	fail atomic.Bool
}

func (f *flakyStore) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if f.fail.Load() {
		return errors.New("storage unavailable")
	}
	return f.Store.Put(ctx, key, r, size)
}

type env struct {
	t        *testing.T
	ctx      context.Context
	pool     *pgxpool.Pool
	store    *db.Store
	blobs    *flakyStore
	blobDir  string
	dns      *domaintest.Resolver
	svc      *Service
	client   *queue.Client
	dbURL    string
	tenantA  uuid.UUID
	tenantB  uuid.UUID
	alice    uuid.UUID // alice@mailsail.test, tenant A
	sales    uuid.UUID // shared mailbox; also catch-all of mailsail.test
	bob      uuid.UUID // bob@other.test, tenant B
	smtpAddr string
}

type envOpts struct {
	noStart bool
	dbURL   string
	blobDir string
	rescue  time.Duration
}

func newEnv(t *testing.T, o envOpts) *env {
	t.Helper()
	ctx := context.Background()
	if _, err := obs.SetupTracing(ctx, "test", func(string) string { return "" }); err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, ctx: ctx, dbURL: o.dbURL, blobDir: o.blobDir}
	seed := e.dbURL == ""
	if seed {
		e.dbURL = testutil.NewDatabase(t)
	}
	pool, err := db.Open(ctx, e.dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	e.pool = pool
	if seed {
		if err := db.Migrate(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	e.store = db.NewStore(pool)
	if e.blobDir == "" {
		e.blobDir = t.TempDir()
	}
	local, err := storage.NewLocal(e.blobDir)
	if err != nil {
		t.Fatal(err)
	}
	e.blobs = &flakyStore{Store: local}
	e.dns = domaintest.New()
	logger := obs.NewLogger(io.Discard, slog.LevelError, "json")
	reg := prometheus.NewRegistry()
	e.svc = New(e.store, e.blobs, msgauth.New(e.dns), NewMetrics(reg), logger)
	cfg := queue.Config{Register: []func(*river.Workers){e.svc.Register}}
	if o.rescue > 0 {
		cfg.JobTimeout, cfg.RescueStuckJobsAfter = o.rescue/2, o.rescue
	}
	e.client, err = queue.New(pool, logger, reg, cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.svc.SetQueue(e.client)
	if seed {
		e.seed()
	}
	if !o.noStart {
		e.start()
	}
	return e
}

func (e *env) start() {
	if err := e.client.Start(e.ctx); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = e.client.Stop(ctx)
	})
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, sql, args...); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
}

func (e *env) seed() {
	id := func() uuid.UUID { return uuid.Must(uuid.NewV7()) }
	e.tenantA, e.tenantB = id(), id()
	e.exec(`INSERT INTO tenants (id, name) VALUES ($1, 'A'), ($2, 'B')`, e.tenantA, e.tenantB)
	domainA, domainB, pending := id(), id(), id()
	e.exec(`INSERT INTO domains (id, tenant_id, name, status, verified_at, dkim_selector, dkim_private_key_enc, dkim_public_key)
	        VALUES ($1, $4, 'mailsail.test', 'active', now(), 's', '\x00', 'k'),
	               ($2, $5, 'other.test', 'active', now(), 's', '\x00', 'k'),
	               ($3, $4, 'pending.test', 'pending', NULL, 's', '\x00', 'k')`, domainA, domainB, pending, e.tenantA, e.tenantB)
	e.alice, e.sales, e.bob = id(), id(), id()
	pendingBox := id()
	e.exec(`INSERT INTO mailboxes (id, tenant_id, domain_id, address, type) VALUES
	        ($1, $4, $5, 'alice@mailsail.test', 'personal'),
	        ($2, $4, $5, 'sales@mailsail.test', 'shared'),
	        ($3, $6, $7, 'bob@other.test', 'personal'),
	        ($8, $4, $9, 'carol@pending.test', 'personal')`,
		e.alice, e.sales, e.bob, e.tenantA, domainA, e.tenantB, domainB, pendingBox, pending)
	e.exec(`INSERT INTO aliases (id, tenant_id, mailbox_id, domain_id, address, is_catch_all) VALUES
	        ($1, $3, $4, $5, 'hello@mailsail.test', false),
	        ($2, $3, $6, $5, '*@mailsail.test', true)`, id(), id(), e.tenantA, e.alice, domainA, e.sales)
}

// serveSMTP starts the SMTP server on a free local port.
func (e *env) serveSMTP(cfg SMTPConfig) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		e.t.Fatal(err)
	}
	if cfg.Hostname == "" {
		cfg.Hostname = "mx.mailsail.test"
	}
	srv := e.svc.NewSMTPServer(cfg)
	go func() { _ = srv.Serve(ln) }()
	e.t.Cleanup(func() { _ = srv.Close() })
	e.smtpAddr = ln.Addr().String()
}

// send delivers raw over SMTP and returns the server's final reply error.
func (e *env) send(from string, to []string, raw string) error {
	e.t.Helper()
	c, err := smtp.Dial(e.smtpAddr)
	if err != nil {
		e.t.Fatal(err)
	}
	defer c.Close()
	if err := c.Hello("client.example"); err != nil {
		return err
	}
	if err := c.Mail(from, nil); err != nil {
		return err
	}
	for _, r := range to {
		if err := c.Rcpt(r, nil); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := io.WriteString(w, raw); err != nil {
		return err
	}
	return w.Close()
}

func smtpCode(err error) int {
	var se *smtp.SMTPError
	if errors.As(err, &se) {
		return se.Code
	}
	if err == nil {
		return 250
	}
	return -1
}

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.ctx, sql, args...).Scan(&n); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// waitMessages waits until mailbox holds n messages.
func (e *env) waitMessages(mailbox uuid.UUID, n int) {
	e.t.Helper()
	e.waitMessagesWithin(mailbox, n, 20*time.Second)
}

func (e *env) waitMessagesWithin(mailbox uuid.UUID, n int, d time.Duration) {
	e.t.Helper()
	deadline := time.Now().Add(d)
	for {
		got := e.count(`SELECT count(*) FROM messages WHERE mailbox_id = $1`, mailbox)
		if got == n {
			return
		}
		if got > n || time.Now().After(deadline) {
			e.t.Fatalf("mailbox has %d messages, want %d", got, n)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type stored struct {
	ID, Thread                  uuid.UUID
	Subject, Folder, SPF, DMARC string
	Policy, From                string
	Keywords                    []string
	Score                       float32
}

func (e *env) messages(mailbox uuid.UUID) []stored {
	e.t.Helper()
	rows, err := e.pool.Query(e.ctx, `SELECT m.id, m.thread_id, m.subject, f.role, m.spf, m.dmarc, m.dmarc_policy, m.from_addr, m.keywords, m.spam_score
	  FROM messages m JOIN folders f ON f.id = m.folder_id WHERE m.mailbox_id = $1 ORDER BY m.received_at, m.id`, mailbox)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []stored
	for rows.Next() {
		var s stored
		if err := rows.Scan(&s.ID, &s.Thread, &s.Subject, &s.Folder, &s.SPF, &s.DMARC, &s.Policy, &s.From, &s.Keywords, &s.Score); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func msg(from, subject, msgID, extra, body string) string {
	h := fmt.Sprintf("From: %s\r\nTo: alice@mailsail.test\r\nSubject: %s\r\nDate: Thu, 10 Dec 2026 09:30:00 +0000\r\n", from, subject)
	if msgID != "" {
		h += "Message-ID: <" + msgID + ">\r\n"
	}
	return h + extra + "\r\n" + body + "\r\n"
}

// M2 acceptance: existing address 250, unknown address 550, over 25 MB 552.
func TestSMTPResponseCodes(t *testing.T) {
	e := newEnv(t, envOpts{})
	e.serveSMTP(SMTPConfig{})
	ok := msg("x@sender.example", "hi", "codes@sender.example", "", "Hello")

	cases := []struct {
		rcpt string
		want int
	}{
		{"alice@mailsail.test", 250},
		{"Alice@MailSail.Test", 250},             // case-insensitive
		{"alice+newsletters@mailsail.test", 250}, // subaddress
		{"hello@mailsail.test", 250},             // alias
		{"anything@mailsail.test", 250},          // catch-all
		{"bob@other.test", 250},
		{"nobody@other.test", 550},  // no catch-all there
		{"carol@pending.test", 550}, // domain not verified
		{"someone@unknown.example", 550},
		{"not-an-address", 501}, // syntax error, rejected by the protocol layer
	}
	for _, c := range cases {
		if got := smtpCode(e.send("x@sender.example", []string{c.rcpt}, ok)); got != c.want {
			t.Errorf("RCPT %s: %d, want %d", c.rcpt, got, c.want)
		}
	}

	big := msg("x@sender.example", "big", "big@sender.example", "", strings.Repeat(strings.Repeat("a", 998)+"\r\n", (DefaultMaxMessageBytes/1000)+10))
	if got := smtpCode(e.send("x@sender.example", []string{"alice@mailsail.test"}, big)); got != 552 {
		t.Errorf("26 MB message: %d, want 552", got)
	}
	// SIZE declared up front is refused at MAIL FROM.
	c, err := smtp.Dial(e.smtpAddr)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Hello("client.example"); err != nil {
		t.Fatal(err)
	}
	if got := smtpCode(c.Mail("x@sender.example", &smtp.MailOptions{Size: DefaultMaxMessageBytes + 1})); got != 552 {
		t.Errorf("MAIL FROM SIZE=26MB: %d, want 552", got)
	}
	c.Close()

	// 3 to alice (direct, case, subaddress) + 1 via alias.
	e.waitMessages(e.alice, 4)
	e.waitMessages(e.sales, 1)
	e.waitMessages(e.bob, 1)
	if n := e.count(`SELECT count(*) FROM messages WHERE subject = 'big'`); n != 0 {
		t.Errorf("oversized message stored")
	}
	// Standard folders were created on first delivery.
	if n := e.count(`SELECT count(*) FROM folders WHERE mailbox_id = $1`, e.alice); n != 8 {
		t.Errorf("alice has %d folders, want 8", n)
	}
}

func TestSMTPProtocolErrors(t *testing.T) {
	e := newEnv(t, envOpts{})
	e.serveSMTP(SMTPConfig{ConnectionsPerMinute: 3})
	c, err := smtp.Dial(e.smtpAddr)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Hello("client.example"); err != nil {
		t.Fatal(err)
	}
	if got := smtpCode(c.Rcpt("alice@mailsail.test", nil)); got/100 != 5 {
		t.Errorf("RCPT before MAIL: %d", got)
	}
	c.Close()
	// Rate limit: the 4th connection within a minute is deferred.
	for i := range 3 {
		c, err := smtp.Dial(e.smtpAddr)
		if err != nil {
			t.Fatal(err)
		}
		err = c.Hello("client.example")
		c.Close()
		if i == 2 && smtpCode(err) != 451 {
			t.Errorf("connection over the limit: %v", err)
		}
	}
}

// M2 acceptance: when object storage fails, SMTP answers 4xx and the
// database keeps nothing.
func TestStorageFailureDefers(t *testing.T) {
	e := newEnv(t, envOpts{})
	e.serveSMTP(SMTPConfig{})
	e.blobs.fail.Store(true)
	err := e.send("x@sender.example", []string{"alice@mailsail.test", "bob@other.test"}, msg("x@sender.example", "s", "s@x", "", "b"))
	if code := smtpCode(err); code < 400 || code > 499 {
		t.Fatalf("storage failure answered %d (%v), want 4xx", code, err)
	}
	for _, table := range []string{"inbound_deliveries", "blobs", "messages"} {
		if n := e.count("SELECT count(*) FROM " + table); n != 0 {
			t.Errorf("%s has %d rows after a failed delivery", table, n)
		}
	}
	if n := e.count(`SELECT count(*) FROM river_job WHERE kind = 'inbound.process'`); n != 0 {
		t.Errorf("%d jobs queued after a failed delivery", n)
	}

	// The retry succeeds once storage is back.
	e.blobs.fail.Store(false)
	if err := e.send("x@sender.example", []string{"alice@mailsail.test"}, msg("x@sender.example", "s", "s@x", "", "b")); err != nil {
		t.Fatal(err)
	}
	e.waitMessages(e.alice, 1)
}

// M2 acceptance: from SMTP 250 to the message being readable, p95 ≤ 5 s.
func TestDeliveryLatency(t *testing.T) {
	e := newEnv(t, envOpts{})
	e.serveSMTP(SMTPConfig{ConnectionsPerMinute: 1000})
	const n = 40
	var latencies []time.Duration
	for i := range n {
		if err := e.send("x@sender.example", []string{"alice@mailsail.test"}, msg("x@sender.example", fmt.Sprintf("latency %d", i), fmt.Sprintf("lat%d@x", i), "", "body")); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		for {
			var visible bool
			// Read the way the API does: in the tenant's scope.
			err := e.store.TenantTx(e.ctx, e.tenantA, func(tx pgx.Tx) error {
				return tx.QueryRow(e.ctx, `SELECT EXISTS (SELECT 1 FROM messages WHERE mailbox_id = $1 AND subject = $2)`, e.alice, fmt.Sprintf("latency %d", i)).Scan(&visible)
			})
			if err != nil {
				t.Fatal(err)
			}
			if visible {
				break
			}
			if time.Since(start) > 30*time.Second {
				t.Fatalf("message %d not visible after 30 s", i)
			}
			time.Sleep(5 * time.Millisecond)
		}
		latencies = append(latencies, time.Since(start))
	}
	sort.Slice(latencies, func(a, b int) bool { return latencies[a] < latencies[b] })
	p95 := latencies[n*95/100-1]
	t.Logf("250 → visible: p50 %v, p95 %v, max %v", latencies[n/2], p95, latencies[n-1])
	if p95 > 5*time.Second {
		t.Fatalf("p95 %v exceeds 5 s", p95)
	}
}

// The p95 must hold even when DNS is unreachable: authentication checks
// give up within their budget instead of delaying delivery.
func TestDeliveryLatencyWithHangingDNS(t *testing.T) {
	e := newEnv(t, envOpts{})
	e.serveSMTP(SMTPConfig{ConnectionsPerMinute: 1000})
	e.dns.Hang = true
	const n = 10
	var latencies []time.Duration
	for i := range n {
		if err := e.send("x@sender.example", []string{"alice@mailsail.test"}, msg("x@sender.example", "slow dns", fmt.Sprintf("dns%d@x", i), "", "b")); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		e.waitMessages(e.alice, i+1)
		latencies = append(latencies, time.Since(start))
	}
	sort.Slice(latencies, func(a, b int) bool { return latencies[a] < latencies[b] })
	p95 := latencies[n*95/100-1]
	t.Logf("with hanging DNS, 250 → visible: p50 %v, p95 %v", latencies[n/2], p95)
	if p95 > 5*time.Second {
		t.Fatalf("p95 %v exceeds 5 s", p95)
	}
	if got := e.messages(e.alice)[0]; got.SPF != "temperror" || got.Folder != "inbox" {
		t.Errorf("%+v", got)
	}
}

// M2 acceptance: SPF/DKIM/DMARC results are stored; a DMARC failure under
// p=reject goes to junk.
func TestAuthResultsAndJunk(t *testing.T) {
	e := newEnv(t, envOpts{})
	e.serveSMTP(SMTPConfig{})
	e.dns.SetTXT("bank.example", "v=spf1 ip4:192.0.2.10 -all")
	e.dns.SetTXT("_dmarc.bank.example", "v=DMARC1; p=reject")
	e.dns.SetTXT("friend.example", "v=spf1 ip4:127.0.0.1 -all")
	e.dns.SetTXT("_dmarc.friend.example", "v=DMARC1; p=reject")

	if err := e.send("billing@bank.example", []string{"alice@mailsail.test"}, msg("Bank <billing@bank.example>", "Verify your account", "spoof@x", "", "click")); err != nil {
		t.Fatal(err)
	}
	if err := e.send("me@friend.example", []string{"alice@mailsail.test"}, msg("Friend <me@friend.example>", "Lunch?", "lunch@friend.example", "", "noon")); err != nil {
		t.Fatal(err)
	}
	e.waitMessages(e.alice, 2)
	got := e.messages(e.alice)
	spoof, friend := got[0], got[1]
	if spoof.Folder != "junk" || spoof.SPF != "fail" || spoof.DMARC != "fail" || spoof.Policy != "reject" || !slices.Contains(spoof.Keywords, "$junk") {
		t.Errorf("spoofed message: %+v", spoof)
	}
	if friend.Folder != "inbox" || friend.SPF != "pass" || friend.DMARC != "pass" || friend.Score != 0 {
		t.Errorf("authentic message: %+v", friend)
	}
	var details string
	if err := e.pool.QueryRow(e.ctx, `SELECT auth_details::text FROM messages WHERE id = $1`, spoof.ID).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(details, `"dmarc_policy": "reject"`) || !strings.Contains(details, "DMARC policy reject") {
		t.Errorf("auth_details: %s", details)
	}
	// SMTP deliveries get trace headers.
	var key string
	if err := e.pool.QueryRow(e.ctx, `SELECT b.storage_key FROM messages m JOIN blobs b ON b.id = m.raw_blob_id WHERE m.id = $1`, friend.ID).Scan(&key); err != nil {
		t.Fatal(err)
	}
	rc, err := e.blobs.Get(e.ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.HasPrefix(raw, []byte("Return-Path: <me@friend.example>\r\nReceived: from client.example ([127.0.0.1])")) {
		t.Errorf("trace headers: %.200q", raw)
	}
}

// M2 acceptance: replies share a thread; same subject without references
// does not.
func TestThreading(t *testing.T) {
	e := newEnv(t, envOpts{})
	e.serveSMTP(SMTPConfig{ConnectionsPerMinute: 1000})
	send := func(subject, id, extra string) {
		t.Helper()
		if err := e.send("x@sender.example", []string{"alice@mailsail.test"}, msg("x@sender.example", subject, id, extra, "b")); err != nil {
			t.Fatal(err)
		}
		e.waitMessages(e.alice, len(e.messages(e.alice))+1)
	}
	send("Budget", "a1@x", "")
	send("Re: Budget", "a2@x", "In-Reply-To: <a1@x>\r\nReferences: <a1@x>\r\n")
	send("Changed subject", "a3@x", "References: <a1@x> <a2@x>\r\n") // still the same conversation
	send("Budget", "b1@x", "")                                       // same subject, no references
	send("Re: Budget", "c1@x", "")                                   // a "reply" without references
	// Out of order: the reply arrives before its parent, then the parent joins it.
	send("Re: Plan", "d2@x", "In-Reply-To: <d1@x>\r\n")
	send("Plan", "d1@x", "")
	// A message that bridges two existing threads merges them.
	send("Other", "e1@x", "")
	send("Both", "e2@x", "References: <a1@x> <e1@x>\r\n")

	got := e.messages(e.alice)
	thread := map[string]uuid.UUID{}
	for _, m := range got {
		thread[m.Subject+"|"+m.ID.String()] = m.Thread
	}
	byID := func(id string) uuid.UUID {
		var th uuid.UUID
		if err := e.pool.QueryRow(e.ctx, `SELECT thread_id FROM messages WHERE message_id_hdr = $1`, id).Scan(&th); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return th
	}
	a := byID("a1@x")
	for _, id := range []string{"a2@x", "a3@x", "e1@x", "e2@x"} {
		if byID(id) != a {
			t.Errorf("%s not in thread of a1", id)
		}
	}
	if byID("b1@x") == a || byID("c1@x") == a || byID("b1@x") == byID("c1@x") {
		t.Error("messages without references were merged by subject")
	}
	if byID("d1@x") != byID("d2@x") {
		t.Error("out-of-order reply not joined")
	}
	// Merged-away threads are deleted.
	if n := e.count(`SELECT count(*) FROM threads WHERE mailbox_id = $1`, e.alice); n != 4 {
		t.Errorf("%d threads, want 4 (a+e, b, c, d)", n)
	}
}

// A message to two workspaces is stored separately for each, and each
// sees only its own copy.
func TestMultiTenantDelivery(t *testing.T) {
	e := newEnv(t, envOpts{})
	e.serveSMTP(SMTPConfig{})
	if err := e.send("x@sender.example", []string{"alice@mailsail.test", "bob@other.test", "sales@mailsail.test"}, msg("x@sender.example", "To all", "all@x", "", "b")); err != nil {
		t.Fatal(err)
	}
	e.waitMessages(e.alice, 1)
	e.waitMessages(e.bob, 1)
	e.waitMessages(e.sales, 1)
	if n := e.count(`SELECT count(*) FROM inbound_deliveries`); n != 2 {
		t.Errorf("%d deliveries, want one per workspace", n)
	}
	for tenant, want := range map[uuid.UUID]int{e.tenantA: 2, e.tenantB: 1} {
		var n int
		err := e.store.TenantTx(e.ctx, tenant, func(tx pgx.Tx) error {
			return tx.QueryRow(e.ctx, `SELECT count(*) FROM messages`).Scan(&n)
		})
		if err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Errorf("tenant sees %d messages, want %d", n, want)
		}
	}
}

// Processing the same delivery twice files it once.
func TestReprocessIsIdempotent(t *testing.T) {
	e := newEnv(t, envOpts{})
	r, err := e.svc.Resolve(e.ctx, "alice@mailsail.test")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Accept(e.ctx, Envelope{Source: SourceSMTP, Recipients: []Recipient{r, r}}, []byte(msg("x@y", "once", "once@x", "", "b"))); err != nil {
		t.Fatal(err)
	}
	e.waitMessages(e.alice, 1)
	var delivery uuid.UUID
	if err := e.pool.QueryRow(e.ctx, `SELECT id FROM inbound_deliveries`).Scan(&delivery); err != nil {
		t.Fatal(err)
	}
	// Clear processed_at so the job does the full work again.
	e.exec(`UPDATE inbound_deliveries SET processed_at = NULL`)
	if _, err := e.client.Insert(e.ctx, ProcessArgs{TenantID: e.tenantA, DeliveryID: delivery}, nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for e.count(`SELECT count(*) FROM inbound_deliveries WHERE processed_at IS NULL`) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("reprocessing did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := e.count(`SELECT count(*) FROM messages`); n != 1 {
		t.Errorf("%d messages after reprocessing, want 1", n)
	}
	if n := e.count(`SELECT ref_count FROM blobs`); n != 2 {
		t.Errorf("raw blob ref_count %d, want 2 (delivery + message)", n)
	}
}

// M2 acceptance: killing the process mid-job loses nothing and duplicates
// nothing once it restarts.
func TestCrashRecovery(t *testing.T) {
	for _, stage := range []string{"before-commit", "after-commit"} {
		t.Run(stage, func(t *testing.T) {
			e := newEnv(t, envOpts{noStart: true, rescue: 2 * time.Second})
			r, err := e.svc.Resolve(e.ctx, "alice@mailsail.test")
			if err != nil {
				t.Fatal(err)
			}
			raw := msg("x@y", "crash", "crash@x", "Content-Type: multipart/mixed; boundary=B\r\n",
				"--B\r\nContent-Type: text/plain\r\n\r\nbody\r\n--B\r\nContent-Type: application/pdf; name=a.pdf\r\n\r\n%PDF\r\n--B--")
			if err := e.svc.Accept(e.ctx, Envelope{Source: SourceSMTP, Recipients: []Recipient{r}}, []byte(raw)); err != nil {
				t.Fatal(err)
			}

			cmd := exec.Command(os.Args[0], "-test.run=^TestCrashChild$", "-test.v")
			cmd.Env = append(os.Environ(), childEnv+"="+stage, childDBEnv+"="+e.dbURL, childBlobsEnv+"="+e.blobDir)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 3 {
				t.Fatalf("child did not crash as planned: %v\n%s", err, out)
			}
			want := 0
			if stage == "after-commit" {
				want = 1
			}
			if n := e.count(`SELECT count(*) FROM messages`); n != want {
				t.Fatalf("after crash: %d messages, want %d", n, want)
			}

			// Restart: the stuck job is rescued and retried. River's rescuer
			// runs every 30 s, after the dead process's leadership lapses.
			e.start()
			e.waitMessagesWithin(e.alice, 1, 90*time.Second)
			deadline := time.Now().Add(15 * time.Second)
			for e.count(`SELECT count(*) FROM river_job WHERE kind = 'inbound.process' AND state <> 'completed'`) > 0 {
				if time.Now().After(deadline) {
					t.Fatal("job not completed after restart")
				}
				time.Sleep(50 * time.Millisecond)
			}
			if n := e.count(`SELECT count(*) FROM messages`); n != 1 {
				t.Errorf("%d messages after restart, want exactly 1", n)
			}
			if n := e.count(`SELECT count(*) FROM attachments`); n != 1 {
				t.Errorf("%d attachments, want 1", n)
			}
		})
	}
}

// TestCrashChild runs only as TestCrashRecovery's child process.
func TestCrashChild(t *testing.T) {
	stage := os.Getenv(childEnv)
	if stage == "" {
		t.Skip("only runs as a child of TestCrashRecovery")
	}
	crashHook = func(s string) {
		if s == stage {
			os.Exit(3) // no deferred cleanup, like a kill
		}
	}
	newEnv(t, envOpts{dbURL: os.Getenv(childDBEnv), blobDir: os.Getenv(childBlobsEnv)})
	time.Sleep(30 * time.Second)
	t.Fatal("job never reached the crash point")
}

// Full-text search works for Latin and CJK text.
func TestSearchIndex(t *testing.T) {
	e := newEnv(t, envOpts{})
	r, err := e.svc.Resolve(e.ctx, "alice@mailsail.test")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{
		msg("Finance <cfo@x>", "季度报告", "s1@x", "Content-Type: text/plain; charset=utf-8\r\n", "请在周五前确认预算 invoice-2026"),
		msg("x@y", "Weekly sync", "s2@x", "", "Agenda: roadmap and hiring"),
	} {
		if err := e.svc.Accept(e.ctx, Envelope{Source: SourceSMTP, Recipients: []Recipient{r}}, []byte(m)); err != nil {
			t.Fatal(err)
		}
	}
	e.waitMessages(e.alice, 2)
	search := func(q string) []string {
		var subjects []string
		err := e.store.Tenant(e.ctx, e.tenantA, func(qq *dbgen.Queries) error {
			rows, err := qq.SearchMessages(e.ctx, dbgen.SearchMessagesParams{MailboxID: e.alice, Query: mailmime.SearchQuery(q), Lim: 10})
			for _, r := range rows {
				subjects = append(subjects, r.Subject)
			}
			return err
		})
		if err != nil {
			t.Fatalf("search %q: %v", q, err)
		}
		return subjects
	}
	cases := map[string][]string{
		"预算":        {"季度报告"},
		"季度":        {"季度报告"},
		"确认预算":      {"季度报告"},
		"报":         {"季度报告"},
		"roadmap":   {"Weekly sync"},
		"road":      {"Weekly sync"}, // prefix
		"ROADMAP":   {"Weekly sync"},
		"cfo":       {"季度报告"},
		"finance":   {"季度报告"},
		"invoice":   {"季度报告"},
		"预算 hiring": nil,
		"周末":        nil,
	}
	for q, want := range cases {
		if got := search(q); !slices.Equal(got, want) {
			t.Errorf("search %q = %q, want %q", q, got, want)
		}
	}
}
