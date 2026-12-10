//go:build integration

package relay

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/domain/domaintest"
	"github.com/mailsail-app/mailsail/internal/mail/inbound"
	"github.com/mailsail-app/mailsail/internal/mail/msgauth"
	"github.com/mailsail-app/mailsail/internal/obs"
	"github.com/mailsail-app/mailsail/internal/queue"
	"github.com/mailsail-app/mailsail/internal/secretbox"
	"github.com/mailsail-app/mailsail/internal/storage"
	"github.com/mailsail-app/mailsail/internal/testutil"
)

func TestMain(m *testing.M) { os.Exit(testutil.RunWithPostgres(m)) }

const topic = "arn:aws:sns:us-east-1:123456789012:mailsail-inbound"

type env struct {
	t        *testing.T
	ctx      context.Context
	pool     *pgxpool.Pool
	svc      *Service
	dns      *domaintest.Resolver
	admin    *auth.Identity
	alice    uuid.UUID
	resend   View
	ses      View
	sesKey   *rsa.PrivateKey
	certURL  string
	confirms atomic.Int32
	fetches  atomic.Int32
	emails   map[string]string // Resend email id → raw message
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	if _, err := obs.SetupTracing(ctx, "test", func(string) string { return "" }); err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, ctx: ctx, emails: map[string]string{}}
	pool, err := db.Open(ctx, testutil.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	e.pool = pool
	store := db.NewStore(pool)
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	logger := obs.NewLogger(io.Discard, slog.LevelError, "json")
	reg := prometheus.NewRegistry()
	metrics := inbound.NewMetrics(reg)
	e.dns = domaintest.New()
	in := inbound.New(store, blobs, msgauth.New(e.dns), metrics, logger)
	client, err := queue.New(pool, logger, reg, queue.Config{Register: []func(*river.Workers){in.Register}})
	if err != nil {
		t.Fatal(err)
	}
	in.SetQueue(client)
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.Stop(c)
	})
	box, err := secretbox.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	public, _ := url.Parse("https://mail.example.org")
	e.svc = New(store, box, in, metrics, public, logger)

	// A fake AWS (certificate + subscription URL) and a fake Resend API.
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	e.sesKey = key
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "sns.amazonaws.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/cert.pem":
			_, _ = w.Write(certPEM)
		case r.URL.Path == "/confirm":
			e.confirms.Add(1)
		case strings.HasPrefix(r.URL.Path, "/emails/receiving/"):
			e.fetches.Add(1)
			if r.Header.Get("Authorization") != "Bearer re_test_key_1234" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			id := strings.TrimPrefix(r.URL.Path, "/emails/receiving/")
			if _, ok := e.emails[id]; !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": id, "raw": map[string]string{"download_url": srv.URL + "/raw/" + id},
				"authentication": map[string]string{"spf": "fail", "dkim": "fail", "dmarc": "fail"},
			})
		case r.URL.Path == "/domains":
			// Saving a Resend relay first checks the key against the API.
			if r.Header.Get("Authorization") != "Bearer re_test_key_1234" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"name":"validation_error","message":"API key is invalid"}`)
				return
			}
			_, _ = io.WriteString(w, `{"data":[]}`)
		case strings.HasPrefix(r.URL.Path, "/raw/"):
			_, _ = io.WriteString(w, e.emails[strings.TrimPrefix(r.URL.Path, "/raw/")])
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	e.svc.client = srv.Client()
	e.svc.resendAPI = srv.URL
	host := strings.TrimPrefix(srv.URL, "https://")
	e.svc.certHost = regexp.MustCompile("^" + regexp.QuoteMeta(host) + "$")
	e.certURL = srv.URL + "/cert.pem"

	e.seed()
	return e
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, sql, args...); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
}

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.ctx, sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) seed() {
	id := func() uuid.UUID { return uuid.Must(uuid.NewV7()) }
	tA, tB, user := id(), id(), id()
	e.exec(`INSERT INTO tenants (id, name) VALUES ($1, 'A'), ($2, 'B')`, tA, tB)
	e.exec(`INSERT INTO users (id, tenant_id, email, role, password_hash) VALUES ($1, $2, 'admin@mailsail.test', 'owner', 'x')`, user, tA)
	dA, dB := id(), id()
	e.exec(`INSERT INTO domains (id, tenant_id, name, status, verified_at, dkim_selector, dkim_private_key_enc, dkim_public_key)
	        VALUES ($1, $3, 'mailsail.test', 'active', now(), 's', '\x00', 'k'), ($2, $4, 'other.test', 'active', now(), 's', '\x00', 'k')`, dA, dB, tA, tB)
	e.alice = id()
	e.exec(`INSERT INTO mailboxes (id, tenant_id, domain_id, address, type) VALUES ($1, $2, $3, 'alice@mailsail.test', 'personal'),
	        ($4, $5, $6, 'bob@other.test', 'personal')`, e.alice, tA, dA, id(), tB, dB)
	e.admin = &auth.Identity{TenantID: tA, UserID: user, Role: "owner"}

	var err error
	e.resend, err = e.svc.Create(e.ctx, e.admin, CreateInput{Kind: KindResend, Name: "Resend", Receive: true, APIKey: "re_test_key_1234", WebhookSecret: testSecret}, auth.Meta{})
	if err != nil {
		e.t.Fatal(err)
	}
	e.ses, err = e.svc.Create(e.ctx, e.admin, CreateInput{Kind: KindSES, Name: "SES", Receive: true, TopicARN: topic}, auth.Meta{})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) post(v View, h http.Header, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/hooks/provider/"+v.Kind+"/"+v.ID.String(), bytes.NewReader(body))
	for k, vs := range h {
		req.Header[k] = vs
	}
	rec := httptest.NewRecorder()
	e.svc.HandleWebhook(rec, req, v.Kind, v.ID.String(), "203.0.113.1")
	return rec
}

func (e *env) waitMessages(n int) {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for e.count(`SELECT count(*) FROM messages WHERE mailbox_id = $1`, e.alice) != n {
		if time.Now().After(deadline) {
			e.t.Fatalf("mailbox does not have %d messages", n)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (e *env) noData() {
	e.t.Helper()
	for _, table := range []string{"inbound_deliveries", "blobs", "messages"} {
		if n := e.count("SELECT count(*) FROM " + table); n != 0 {
			e.t.Errorf("%s has %d rows", table, n)
		}
	}
}

func resendEventBody(id string, to ...string) []byte {
	b, _ := json.Marshal(map[string]any{"type": "email.received", "created_at": "2026-12-10T00:00:00Z", "data": map[string]any{
		"email_id": id, "from": "Bank <billing@bank.example>", "to": to, "subject": "s",
	}})
	return b
}

const rawMessage = "From: Bank <billing@bank.example>\r\nTo: alice@mailsail.test\r\nSubject: Relayed\r\nDate: Thu, 10 Dec 2026 09:30:00 +0000\r\nMessage-ID: <relayed@bank.example>\r\n\r\nHello via relay\r\n"

// M2 acceptance: a wrong webhook signature returns 401 and creates no data.
func TestWebhookRejectsBadSignatures(t *testing.T) {
	e := newEnv(t)
	e.emails["em_1"] = rawMessage
	body := resendEventBody("em_1", "alice@mailsail.test")

	h := svixHeaders("whsec_"+base64.StdEncoding.EncodeToString([]byte("not-the-right-secret")), "msg_1", time.Now(), body)
	if rec := e.post(e.resend, h, body); rec.Code != http.StatusUnauthorized {
		t.Errorf("Resend, wrong secret: %d", rec.Code)
	}
	good := svixHeaders(testSecret, "msg_1", time.Now(), body)
	if rec := e.post(e.resend, good, append(body, ' ')); rec.Code != http.StatusUnauthorized {
		t.Errorf("Resend, tampered body: %d", rec.Code)
	}
	if rec := e.post(e.resend, http.Header{}, body); rec.Code != http.StatusUnauthorized {
		t.Errorf("Resend, unsigned: %d", rec.Code)
	}

	n := e.snsNotification(sesMessage("alice@mailsail.test"))
	n.Message = strings.Replace(n.Message, `"spamVerdict":{"status":"PASS"}`, `"spamVerdict":{"status":"FAIL"}`, 1)
	if !strings.Contains(n.Message, `"spamVerdict":{"status":"FAIL"}`) {
		t.Fatal("tampering did not change the message")
	}
	if rec := e.post(e.ses, nil, mustJSON(n)); rec.Code != http.StatusUnauthorized {
		t.Errorf("SES, tampered: %d", rec.Code)
	}
	other := e.snsNotification(sesMessage("alice@mailsail.test"))
	other.TopicArn = "arn:aws:sns:us-east-1:999999999999:someone-else"
	e.sign(&other)
	if rec := e.post(e.ses, nil, mustJSON(other)); rec.Code != http.StatusUnauthorized {
		t.Errorf("SES, other topic: %d", rec.Code)
	}
	foreign := e.snsNotification(sesMessage("alice@mailsail.test"))
	foreign.SigningCertURL = "https://evil.example/cert.pem"
	if rec := e.post(e.ses, nil, mustJSON(foreign)); rec.Code != http.StatusUnauthorized {
		t.Errorf("SES, certificate from elsewhere: %d", rec.Code)
	}
	if rec := e.post(e.ses, nil, []byte(`{"not":"sns"}`)); rec.Code != http.StatusUnauthorized {
		t.Errorf("SES, garbage: %d", rec.Code)
	}

	if e.fetches.Load() != 0 {
		t.Error("Resend API called for an unauthenticated webhook")
	}
	e.noData()

	// Unknown or mismatched providers are not found.
	if rec := e.post(View{Kind: KindResend, ID: uuid.New()}, good, body); rec.Code != http.StatusNotFound {
		t.Errorf("unknown provider: %d", rec.Code)
	}
	if rec := e.post(View{Kind: KindSES, ID: e.resend.ID}, good, body); rec.Code != http.StatusNotFound {
		t.Errorf("wrong kind: %d", rec.Code)
	}
	e.noData()
}

func TestResendDelivery(t *testing.T) {
	e := newEnv(t)
	e.dns.SetTXT("_dmarc.bank.example", "v=DMARC1; p=reject")
	e.emails["em_1"] = rawMessage
	body := resendEventBody("em_1", "Alice <alice@mailsail.test>", "bob@other.test", "nobody@else.example")
	rec := e.post(e.resend, svixHeaders(testSecret, "msg_1", time.Now(), body), body)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	e.waitMessages(1)
	var spf, dmarc, policy, folder string
	if err := e.pool.QueryRow(e.ctx, `SELECT m.spf, m.dmarc, m.dmarc_policy, f.role FROM messages m JOIN folders f ON f.id = m.folder_id`).Scan(&spf, &dmarc, &policy, &folder); err != nil {
		t.Fatal(err)
	}
	// Resend reports no policy; Mailsail looks it up and applies it.
	if spf != "fail" || dmarc != "fail" || policy != "reject" || folder != "junk" {
		t.Errorf("verdicts spf=%s dmarc=%s policy=%s folder=%s", spf, dmarc, policy, folder)
	}
	// bob@other.test belongs to another workspace: this relay cannot deliver there.
	if n := e.count(`SELECT count(*) FROM messages`); n != 1 {
		t.Errorf("%d messages, want 1", n)
	}

	// Resend retries the same event: still one message.
	rec = e.post(e.resend, svixHeaders(testSecret, "msg_1", time.Now(), body), body)
	if rec.Code != http.StatusOK {
		t.Fatalf("retry: %d", rec.Code)
	}
	time.Sleep(300 * time.Millisecond)
	if n := e.count(`SELECT count(*) FROM inbound_deliveries`); n != 1 {
		t.Errorf("%d deliveries after a repeated webhook, want 1", n)
	}
	e.waitMessages(1)

	// Other event types are acknowledged and ignored.
	sent := []byte(`{"type":"email.sent","data":{"email_id":"x"}}`)
	if rec := e.post(e.resend, svixHeaders(testSecret, "msg_2", time.Now(), sent), sent); rec.Code != http.StatusOK {
		t.Errorf("email.sent: %d", rec.Code)
	}
	// Unknown email at Resend: the relay should retry later.
	missing := resendEventBody("em_missing", "alice@mailsail.test")
	if rec := e.post(e.resend, svixHeaders(testSecret, "msg_3", time.Now(), missing), missing); rec.Code < 500 {
		t.Errorf("download failure answered %d, want 5xx", rec.Code)
	}
}

func sesMessage(rcpt string) string {
	b, _ := json.Marshal(map[string]any{
		"notificationType": "Received",
		"mail":             map[string]any{"source": "billing@bank.example", "messageId": "ses-1", "destination": []string{rcpt}},
		"receipt": map[string]any{
			"recipients":   []string{rcpt},
			"spfVerdict":   map[string]string{"status": "PASS"},
			"dkimVerdict":  map[string]string{"status": "PASS"},
			"dmarcVerdict": map[string]string{"status": "PASS"},
			"spamVerdict":  map[string]string{"status": "PASS"},
			"virusVerdict": map[string]string{"status": "PASS"},
			"action":       map[string]string{"type": "SNS", "encoding": "BASE64"},
		},
		"content": base64.StdEncoding.EncodeToString([]byte(rawMessage)),
	})
	return string(b)
}

func (e *env) sign(m *snsMessage) {
	m.SignatureVersion = "2"
	m.SigningCertURL = e.certURL
	text, err := m.stringToSign()
	if err != nil {
		e.t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(text))
	sig, err := rsa.SignPKCS1v15(rand.Reader, e.sesKey, crypto.SHA256, sum[:])
	if err != nil {
		e.t.Fatal(err)
	}
	m.Signature = base64.StdEncoding.EncodeToString(sig)
}

func (e *env) snsNotification(message string) snsMessage {
	m := snsMessage{Type: "Notification", MessageID: uuid.NewString(), TopicArn: topic, Message: message,
		Timestamp: time.Now().UTC().Format(time.RFC3339)}
	e.sign(&m)
	return m
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestSESDelivery(t *testing.T) {
	e := newEnv(t)
	// SNS first asks to confirm the subscription.
	c := snsMessage{Type: "SubscriptionConfirmation", MessageID: "c1", TopicArn: topic, Message: "confirm",
		Timestamp: time.Now().UTC().Format(time.RFC3339), Token: "tok", SubscribeURL: strings.TrimSuffix(e.certURL, "/cert.pem") + "/confirm"}
	e.sign(&c)
	if rec := e.post(e.ses, nil, mustJSON(c)); rec.Code != http.StatusOK || e.confirms.Load() != 1 {
		t.Fatalf("subscription: %d, confirms %d", rec.Code, e.confirms.Load())
	}

	n := e.snsNotification(sesMessage("alice@mailsail.test"))
	if rec := e.post(e.ses, nil, mustJSON(n)); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	e.waitMessages(1)
	var subject, spf, dmarc, folder, source string
	if err := e.pool.QueryRow(e.ctx, `SELECT m.subject, m.spf, m.dmarc, f.role, d.source FROM messages m
	  JOIN folders f ON f.id = m.folder_id JOIN inbound_deliveries d ON d.id = m.delivery_id`).Scan(&subject, &spf, &dmarc, &folder, &source); err != nil {
		t.Fatal(err)
	}
	if subject != "Relayed" || spf != "pass" || dmarc != "pass" || folder != "inbox" || source != "ses" {
		t.Errorf("got %s %s %s %s %s", subject, spf, dmarc, folder, source)
	}
	// SNS redelivers the same message id: stored once.
	if rec := e.post(e.ses, nil, mustJSON(n)); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	time.Sleep(300 * time.Millisecond)
	if n := e.count(`SELECT count(*) FROM inbound_deliveries`); n != 1 {
		t.Errorf("%d deliveries", n)
	}
	// Spam verdict from SES sends the message to junk.
	spam := strings.Replace(sesMessage("alice@mailsail.test"), `"spamVerdict":{"status":"PASS"}`, `"spamVerdict":{"status":"FAIL"}`, 1)
	if rec := e.post(e.ses, nil, mustJSON(e.snsNotification(spam))); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	e.waitMessages(2)
	if n := e.count(`SELECT count(*) FROM messages m JOIN folders f ON f.id = m.folder_id WHERE f.role = 'junk'`); n != 1 {
		t.Errorf("spam verdict not junked")
	}
	// No content (message over 150 KB): acknowledged, nothing stored.
	empty := strings.Replace(sesMessage("alice@mailsail.test"), `"content":`, `"ignored":`, 1)
	if rec := e.post(e.ses, nil, mustJSON(e.snsNotification(empty))); rec.Code != http.StatusOK {
		t.Errorf("no content: %d", rec.Code)
	}
}

func TestProviderAdmin(t *testing.T) {
	e := newEnv(t)
	list, err := e.svc.List(e.ctx, e.admin)
	if err != nil || len(list) != 2 {
		t.Fatalf("%v %+v", err, list)
	}
	for _, v := range list {
		if v.WebhookURL != "https://mail.example.org/hooks/provider/"+v.Kind+"/"+v.ID.String() {
			t.Errorf("webhook URL %s", v.WebhookURL)
		}
		raw, _ := json.Marshal(v)
		if strings.Contains(string(raw), "re_test_key_1234") || strings.Contains(string(raw), testSecret) {
			t.Errorf("secret leaked: %s", raw)
		}
	}
	if e.resend.APIKeyHint != "…1234" || e.ses.TopicARN != topic {
		t.Errorf("view %+v %+v", e.resend, e.ses)
	}
	var enc []byte
	if err := e.pool.QueryRow(e.ctx, `SELECT config_enc FROM sender_providers WHERE id = $1`, e.resend.ID).Scan(&enc); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(enc, []byte("re_test_key")) {
		t.Error("config stored in plain text")
	}

	bad := []CreateInput{
		{Kind: "mailgun", Name: "x", Receive: true},
		{Kind: KindPostmark, Name: "x", Receive: true, ServerToken: "t"},
		{Kind: KindSES, Name: "x", TopicARN: topic},
		{Kind: KindSES, Name: "", Receive: true, TopicARN: topic},
		{Kind: KindSES, Name: "x", Receive: true, TopicARN: "not-an-arn"},
		{Kind: KindResend, Name: "x", Receive: true, APIKey: "sk_live", WebhookSecret: testSecret},
		{Kind: KindResend, Name: "x", Receive: true, APIKey: "re_x", WebhookSecret: "secret"},
		{Kind: KindResend, Name: "x", Receive: true, APIKey: "re_wrong_key_999", WebhookSecret: testSecret},
	}
	for _, in := range bad {
		if _, err := e.svc.Create(e.ctx, e.admin, in, auth.Meta{}); err == nil {
			t.Errorf("accepted %+v", in)
		}
	}

	if err := e.svc.Delete(e.ctx, e.admin, e.resend.ID, auth.Meta{}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Delete(e.ctx, e.admin, e.resend.ID, auth.Meta{}); err == nil {
		t.Error("deleted twice")
	}
	body := resendEventBody("em_1", "alice@mailsail.test")
	if rec := e.post(e.resend, svixHeaders(testSecret, "m", time.Now(), body), body); rec.Code != http.StatusNotFound {
		t.Errorf("deleted relay's webhook: %d", rec.Code)
	}
	if n := e.count(`SELECT count(*) FROM audit_logs WHERE action IN ('relay.create', 'relay.delete')`); n != 3 {
		t.Errorf("%d audit entries", n)
	}
}
