package provider

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
)

// captured is what a fake relay received, in a form common to all relays.
type captured struct {
	From        string
	Recipients  []string
	Subject     string
	Text        string
	HTML        string
	Attachments []string
	InReplyTo   string
	IdemKey     string
}

// fakeRelay is a stand-in for one relay service.
type fakeRelay interface {
	sender(t *testing.T, goodCredentials bool) Sender
	// failNext makes the next send fail the way the relay reports a
	// temporary or permanent problem.
	failNext(permanent bool)
	sent() []captured
}

const testRaw = "From: Alice Example <alice@northquay.test>\r\n" +
	"To: bob@example.org\r\n" +
	"Cc: carol@example.org\r\n" +
	"Subject: =?UTF-8?B?5a2j5bqm5oql5ZGKIFEz?=\r\n" +
	"Date: Thu, 10 Dec 2026 09:30:00 +0000\r\n" +
	"Message-ID: <out-1@northquay.test>\r\n" +
	"In-Reply-To: <parent@example.org>\r\n" +
	"References: <parent@example.org>\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=M\r\n\r\n" +
	"--M\r\nContent-Type: multipart/alternative; boundary=A\r\n\r\n" +
	"--A\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nNumbers attached.\r\n" +
	"--A\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Numbers <b>attached</b>.</p>\r\n--A--\r\n" +
	"--M\r\nContent-Type: application/pdf; name=report.pdf\r\nContent-Disposition: attachment; filename=report.pdf\r\n" +
	"Content-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQK\r\n--M--\r\n"

func testMessage() Message {
	return Message{
		MailFrom:       "alice@northquay.test",
		Recipients:     []string{"bob@example.org", "carol@example.org", "dave@example.org"}, // dave is Bcc
		Raw:            []byte(testRaw),
		IdempotencyKey: "job-0001",
	}
}

func fromRaw(raw []byte) captured {
	m := mailmime.ParseBytes(raw)
	c := captured{Subject: m.Subject, Text: m.Text, HTML: m.HTML}
	if len(m.InReplyTo) > 0 {
		c.InReplyTo = "<" + m.InReplyTo[0] + ">"
	}
	for _, a := range m.Attachments {
		c.Attachments = append(c.Attachments, a.Filename)
	}
	return c
}

// TestContract runs the same expectations against every relay.
func TestContract(t *testing.T) {
	relays := map[string]func(t *testing.T) fakeRelay{
		KindSMTP: newFakeSMTP, KindSES: newFakeSES, KindResend: newFakeResend, KindPostmark: newFakePostmark,
	}
	for kind, start := range relays {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()

			t.Run("check accepts good credentials", func(t *testing.T) {
				if err := start(t).sender(t, true).Check(ctx); err != nil {
					t.Fatal(err)
				}
			})
			t.Run("check refuses bad credentials with the relay's message", func(t *testing.T) {
				err := start(t).sender(t, false).Check(ctx)
				if err == nil || !IsPermanent(err) || !strings.Contains(strings.ToLower(RelayMessage(err)), "denied") {
					t.Fatalf("got %v", err)
				}
			})
			t.Run("send delivers to every recipient with content intact", func(t *testing.T) {
				f := start(t)
				id, err := f.sender(t, true).Send(ctx, testMessage())
				if err != nil {
					t.Fatal(err)
				}
				if id == "" {
					t.Error("no relay message id")
				}
				got := f.sent()
				if len(got) != 1 {
					t.Fatalf("relay received %d messages", len(got))
				}
				c := got[0]
				slices.Sort(c.Recipients)
				if c.From != "alice@northquay.test" || !slices.Equal(c.Recipients, []string{"bob@example.org", "carol@example.org", "dave@example.org"}) {
					t.Errorf("envelope: %q → %v", c.From, c.Recipients)
				}
				if c.Subject != "季度报告 Q3" || !strings.Contains(c.Text, "Numbers attached.") || !strings.Contains(c.HTML, "<b>attached</b>") {
					t.Errorf("content: %+v", c)
				}
				if !slices.Equal(c.Attachments, []string{"report.pdf"}) {
					t.Errorf("attachments %v", c.Attachments)
				}
				if c.InReplyTo != "<parent@example.org>" {
					t.Errorf("In-Reply-To %q", c.InReplyTo)
				}
			})
			t.Run("temporary failure is retryable", func(t *testing.T) {
				f := start(t)
				f.failNext(false)
				_, err := f.sender(t, true).Send(ctx, testMessage())
				var re *Error
				if err == nil || IsPermanent(err) || !errors.As(err, &re) {
					t.Fatalf("got %v", err)
				}
			})
			t.Run("permanent failure is not retried", func(t *testing.T) {
				f := start(t)
				f.failNext(true)
				_, err := f.sender(t, true).Send(ctx, testMessage())
				if err == nil || !IsPermanent(err) || RelayMessage(err) == "" {
					t.Fatalf("got %v", err)
				}
			})
			t.Run("unreachable relay is a temporary failure", func(t *testing.T) {
				s := unreachable(t, kind)
				if _, err := s.Send(ctx, testMessage()); err == nil || IsPermanent(err) {
					t.Fatalf("got %v", err)
				}
			})
		})
	}
}

// unreachable returns a sender pointed at a closed port.
func unreachable(t *testing.T, kind string) Sender {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().(*net.TCPAddr)
	l.Close()
	base := "http://" + addr.String()
	switch kind {
	case KindSMTP:
		return NewSMTP(SMTPConfig{Host: "127.0.0.1", Port: addr.Port, TLS: TLSNone})
	case KindSES:
		return NewSES(SESConfig{Region: "us-east-1", AccessKeyID: "AKID", SecretAccessKey: "s"}, base, nil)
	case KindResend:
		return NewResend(ResendConfig{APIKey: "re_x"}, base, nil)
	default:
		return NewPostmark(PostmarkConfig{ServerToken: "x"}, base, nil)
	}
}

// --- SMTP -----------------------------------------------------------------

type fakeSMTP struct {
	mu      sync.Mutex
	msgs    []captured
	fail    int // SMTP code for the next DATA, 0 for none
	port    int
	tlsConf *tls.Config
	roots   *x509.CertPool
}

func newFakeSMTP(t *testing.T) fakeRelay {
	cert, roots := selfSigned(t, "127.0.0.1")
	f := &fakeSMTP{tlsConf: &tls.Config{Certificates: []tls.Certificate{cert}}, roots: roots}
	srv := smtp.NewServer(f)
	srv.Domain = "relay.test"
	srv.TLSConfig = f.tlsConf
	srv.AllowInsecureAuth = false
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.port = l.Addr().(*net.TCPAddr).Port
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { srv.Close() })
	return f
}

func (f *fakeSMTP) sender(t *testing.T, good bool) Sender {
	pw := "relay-password"
	if !good {
		pw = "wrong"
	}
	s := NewSMTP(SMTPConfig{Host: "127.0.0.1", Port: f.port, TLS: TLSStartTLS, Username: "mailsail", Password: pw}).(*smtpSender)
	s.tlsConfig = &tls.Config{ServerName: "127.0.0.1", RootCAs: f.roots, MinVersion: tls.VersionTLS12}
	return s
}

func (f *fakeSMTP) failNext(permanent bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = 451
	if permanent {
		f.fail = 554
	}
}

func (f *fakeSMTP) sent() []captured {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.msgs)
}

func (f *fakeSMTP) NewSession(c *smtp.Conn) (smtp.Session, error) { return &fakeSMTPSession{f: f}, nil }

type fakeSMTPSession struct {
	f      *fakeSMTP
	authed bool
	from   string
	rcpts  []string
}

func (s *fakeSMTPSession) AuthMechanisms() []string { return []string{sasl.Plain} }

func (s *fakeSMTPSession) Auth(mech string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(identity, username, password string) error {
		if username != "mailsail" || password != "relay-password" {
			return &smtp.SMTPError{Code: 535, EnhancedCode: smtp.EnhancedCode{5, 7, 8}, Message: "Authentication credentials invalid: access denied"}
		}
		s.authed = true
		return nil
	}), nil
}

func (s *fakeSMTPSession) Mail(from string, _ *smtp.MailOptions) error {
	if !s.authed {
		return &smtp.SMTPError{Code: 530, Message: "Authentication required"}
	}
	s.from = from
	return nil
}

func (s *fakeSMTPSession) Rcpt(to string, _ *smtp.RcptOptions) error {
	s.rcpts = append(s.rcpts, to)
	return nil
}

func (s *fakeSMTPSession) Data(r io.Reader) error {
	raw, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	if code := s.f.fail; code != 0 {
		s.f.fail = 0
		return &smtp.SMTPError{Code: code, Message: "relay says no (" + strconv.Itoa(code) + ")"}
	}
	c := fromRaw(raw)
	c.From, c.Recipients = s.from, s.rcpts
	s.f.msgs = append(s.f.msgs, c)
	return nil
}

func (s *fakeSMTPSession) Reset()        { s.from, s.rcpts = "", nil }
func (s *fakeSMTPSession) Logout() error { return nil }

func selfSigned(t *testing.T, host string) (tls.Certificate, *x509.CertPool) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP(host)}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

// --- HTTP relays ----------------------------------------------------------

type fakeHTTP struct {
	mu   sync.Mutex
	msgs []captured
	fail int // HTTP status for the next send, 0 for none
	srv  *httptest.Server
}

func (f *fakeHTTP) failNext(permanent bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = http.StatusServiceUnavailable
	if permanent {
		f.fail = http.StatusUnprocessableEntity
	}
}

func (f *fakeHTTP) sent() []captured {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.msgs)
}

// takeFailure returns the injected failure status, once.
func (f *fakeHTTP) takeFailure() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	code := f.fail
	f.fail = 0
	return code
}

func (f *fakeHTTP) record(c captured) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, c)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func emailOf(s string) string {
	if i := strings.LastIndex(s, "<"); i >= 0 {
		return strings.TrimSuffix(s[i+1:], ">")
	}
	return s
}

// SES

type fakeSES struct{ fakeHTTP }

const sesSecret = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"

func newFakeSES(t *testing.T) fakeRelay {
	f := &fakeSES{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !validSigV4(r, body) {
			w.Header().Set("X-Amzn-Errortype", "UnrecognizedClientException")
			writeJSON(w, http.StatusForbidden, map[string]string{"message": "The security token included in the request is invalid: access denied"})
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v2/email/account":
			writeJSON(w, 200, map[string]any{"SendingEnabled": true, "ProductionAccessEnabled": true})
		case r.Method == http.MethodPost && r.URL.Path == "/v2/email/outbound-emails":
			switch f.takeFailure() {
			case http.StatusServiceUnavailable:
				w.Header().Set("X-Amzn-Errortype", "TooManyRequestsException")
				writeJSON(w, http.StatusTooManyRequests, map[string]string{"message": "Maximum sending rate exceeded."})
				return
			case http.StatusUnprocessableEntity:
				w.Header().Set("X-Amzn-Errortype", "MessageRejected")
				writeJSON(w, http.StatusBadRequest, map[string]string{"message": "Email address is not verified."})
				return
			}
			var req struct {
				FromEmailAddress string
				Destination      struct{ ToAddresses []string }
				Content          struct{ Raw struct{ Data string } }
			}
			if err := json.Unmarshal(body, &req); err != nil {
				writeJSON(w, 400, map[string]string{"message": err.Error()})
				return
			}
			raw, _ := base64.StdEncoding.DecodeString(req.Content.Raw.Data)
			c := fromRaw(raw)
			c.From, c.Recipients = req.FromEmailAddress, req.Destination.ToAddresses
			f.record(c)
			writeJSON(w, 200, map[string]string{"MessageId": "0100018c-ses-message-id"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// validSigV4 recomputes the request's signature with the known secret.
func validSigV4(r *http.Request, body []byte) bool {
	when, err := time.Parse("20060102T150405Z", r.Header.Get("X-Amz-Date"))
	if err != nil {
		return false
	}
	check, _ := http.NewRequest(r.Method, "http://"+r.Host+r.URL.RequestURI(), nil)
	check.Host = r.Host
	if ct := r.Header.Get("Content-Type"); ct != "" {
		check.Header.Set("Content-Type", ct)
	}
	signV4(check, body, "AKIDEXAMPLE", sesSecret, "eu-west-1", "ses", when)
	return check.Header.Get("Authorization") == r.Header.Get("Authorization")
}

func (f *fakeSES) sender(t *testing.T, good bool) Sender {
	secret := sesSecret
	if !good {
		secret = "not-the-secret"
	}
	return NewSES(SESConfig{Region: "eu-west-1", AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: secret}, f.srv.URL, nil)
}

// Resend

type fakeResend struct{ fakeHTTP }

func newFakeResend(t *testing.T) fakeRelay {
	f := &fakeResend{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer re_good_key" {
			writeJSON(w, 401, map[string]any{"statusCode": 401, "name": "validation_error", "message": "API key is invalid: access denied"})
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/domains":
			writeJSON(w, 200, map[string]any{"data": []map[string]string{{"id": "d1", "name": "northquay.test", "status": "verified"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/domains/d1":
			writeJSON(w, 200, map[string]any{"status": "verified", "records": []map[string]any{
				{"type": "TXT", "name": "resend._domainkey", "value": "p=MIGf", "status": "verified"},
				{"type": "MX", "name": "send", "value": "feedback-smtp.eu-west-1.amazonses.com", "priority": 10, "status": "verified"},
			}})
		case r.Method == http.MethodPost && r.URL.Path == "/emails":
			switch f.takeFailure() {
			case http.StatusServiceUnavailable:
				writeJSON(w, 429, map[string]any{"statusCode": 429, "name": "rate_limit_exceeded", "message": "Too many requests."})
				return
			case http.StatusUnprocessableEntity:
				writeJSON(w, 403, map[string]any{"statusCode": 403, "name": "validation_error", "message": "The northquay.test domain is not verified."})
				return
			}
			var req struct {
				From        string            `json:"from"`
				To          []string          `json:"to"`
				Cc          []string          `json:"cc"`
				Bcc         []string          `json:"bcc"`
				Subject     string            `json:"subject"`
				Text        string            `json:"text"`
				HTML        string            `json:"html"`
				Headers     map[string]string `json:"headers"`
				Attachments []struct {
					Filename string `json:"filename"`
					Content  string `json:"content"`
				} `json:"attachments"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeJSON(w, 422, map[string]any{"name": "validation_error", "message": err.Error()})
				return
			}
			c := captured{From: emailOf(req.From), Subject: req.Subject, Text: req.Text, HTML: req.HTML,
				InReplyTo: req.Headers["In-Reply-To"], IdemKey: r.Header.Get("Idempotency-Key")}
			c.Recipients = append(append(append(c.Recipients, req.To...), req.Cc...), req.Bcc...)
			for _, a := range req.Attachments {
				if _, err := base64.StdEncoding.DecodeString(a.Content); err == nil {
					c.Attachments = append(c.Attachments, a.Filename)
				}
			}
			f.record(c)
			writeJSON(w, 200, map[string]string{"id": "49a3999c-0ce1-4ea6-ab68-afcd6dc2e794"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeResend) sender(t *testing.T, good bool) Sender {
	key := "re_good_key"
	if !good {
		key = "re_bad_key"
	}
	return NewResend(ResendConfig{APIKey: key}, f.srv.URL, nil)
}

// Postmark

type fakePostmark struct{ fakeHTTP }

func newFakePostmark(t *testing.T) fakeRelay {
	f := &fakePostmark{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/domains") {
			if r.Header.Get("X-Postmark-Account-Token") != "account-token" {
				writeJSON(w, 401, map[string]any{"ErrorCode": 10, "Message": "Request does not contain a valid account token: access denied"})
				return
			}
			if r.URL.Path == "/domains" {
				writeJSON(w, 200, map[string]any{"Domains": []map[string]any{{"ID": 7, "Name": "northquay.test"}}})
				return
			}
			writeJSON(w, 200, map[string]any{"DKIMVerified": true, "DKIMHost": "20261210pm._domainkey.northquay.test", "DKIMTextValue": "k=rsa;p=MIGf",
				"ReturnPathDomain": "pm-bounces.northquay.test", "ReturnPathDomainCNAMEValue": "pm.mtasv.net", "ReturnPathDomainVerified": false})
			return
		}
		if r.Header.Get("X-Postmark-Server-Token") != "server-token" {
			writeJSON(w, 401, map[string]any{"ErrorCode": 10, "Message": "Request does not contain a valid Server token: access denied"})
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/server":
			writeJSON(w, 200, map[string]any{"ID": 1, "Name": "Mailsail"})
		case r.Method == http.MethodPost && r.URL.Path == "/email":
			switch f.takeFailure() {
			case http.StatusServiceUnavailable:
				writeJSON(w, 503, map[string]any{"ErrorCode": 0, "Message": "Service unavailable"})
				return
			case http.StatusUnprocessableEntity:
				writeJSON(w, 422, map[string]any{"ErrorCode": 400, "Message": "The 'From' address you supplied is not a Sender Signature on your account."})
				return
			}
			var req struct {
				From, To, Cc, Bcc, Subject, TextBody, HtmlBody string
				Headers                                        []struct{ Name, Value string }
				Attachments                                    []struct{ Name, Content string }
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeJSON(w, 422, map[string]any{"ErrorCode": 402, "Message": err.Error()})
				return
			}
			c := captured{From: emailOf(req.From), Subject: req.Subject, Text: req.TextBody, HTML: req.HtmlBody}
			c.Recipients = append(append(append(c.Recipients, splitList(req.To)...), splitList(req.Cc)...), splitList(req.Bcc)...)
			for _, h := range req.Headers {
				if h.Name == "In-Reply-To" {
					c.InReplyTo = h.Value
				}
			}
			for _, a := range req.Attachments {
				c.Attachments = append(c.Attachments, a.Name)
			}
			f.record(c)
			writeJSON(w, 200, map[string]any{"ErrorCode": 0, "Message": "OK", "MessageID": "b7bc2f4a-e38e-4336-af7d-e6c392c2f817"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakePostmark) sender(t *testing.T, good bool) Sender {
	tok := "server-token"
	if !good {
		tok = "bad-token"
	}
	return NewPostmark(PostmarkConfig{ServerToken: tok}, f.srv.URL, nil)
}
