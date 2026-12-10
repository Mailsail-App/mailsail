package provider

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/emersion/go-smtp"
)

// AWS's published Signature Version 4 test vector "get-vanilla".
func TestSigV4MatchesAWSTestSuite(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://example.amazonaws.com/", nil)
	when := time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC)
	signV4(req, nil, "AKIDEXAMPLE", "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "us-east-1", "service", when)
	want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"
	if got := req.Header.Get("Authorization"); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestCanonicalQuery(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://h/?b=2&a=x y&a=1", nil)
	if got := canonicalQuery(req.URL); got != "a=1&a=x%20y&b=2" {
		t.Errorf("%q", got)
	}
}

func TestSMTPImplicitTLSAndNoAuth(t *testing.T) {
	cert, roots := selfSigned(t, "127.0.0.1")
	f := &fakeSMTP{}
	srv := smtp.NewServer(&noAuthBackend{f})
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { srv.Close() })
	s := NewSMTP(SMTPConfig{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, TLS: TLSImplicit, HELO: "mx.northquay.test"}).(*smtpSender)
	s.tlsConfig = &tls.Config{ServerName: "127.0.0.1", RootCAs: roots, MinVersion: tls.VersionTLS12}
	if err := s.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	id, err := s.Send(context.Background(), testMessage())
	if err != nil || id != "out-1@northquay.test" {
		t.Fatalf("%q %v", id, err)
	}
	if !s.SignsWithOwnKey() {
		t.Error("SMTP relays pass messages through; Mailsail must sign")
	}
}

type noAuthBackend struct{ f *fakeSMTP }

func (b *noAuthBackend) NewSession(c *smtp.Conn) (smtp.Session, error) {
	return &fakeSMTPSession{f: b.f, authed: true}, nil
}

func TestSMTPStartTLSRequired(t *testing.T) {
	f := &fakeSMTP{}
	srv := smtp.NewServer(&noAuthBackend{f}) // no TLSConfig: no STARTTLS offered
	srv.AllowInsecureAuth = true
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { srv.Close() })
	s := NewSMTP(SMTPConfig{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, TLS: TLSStartTLS})
	if err := s.Check(context.Background()); err == nil || !IsPermanent(err) {
		t.Fatalf("plaintext relay accepted: %v", err)
	}
	plain := NewSMTP(SMTPConfig{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, TLS: TLSNone})
	if err := plain.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestRelayDomains(t *testing.T) {
	ctx := context.Background()
	rs := newFakeResend(t).sender(t, true).(DomainChecker)
	d, err := rs.Domain(ctx, "NorthQuay.test")
	if err != nil || d == nil || !d.Verified || len(d.Records) != 2 || d.Records[0].Host != "resend._domainkey.northquay.test" || d.Records[1].Priority != 10 {
		t.Fatalf("resend: %+v %v", d, err)
	}
	if d, err := rs.Domain(ctx, "other.test"); d != nil || err != nil {
		t.Errorf("unknown domain: %+v %v", d, err)
	}

	pf := newFakePostmark(t).(*fakePostmark)
	pm := NewPostmark(PostmarkConfig{ServerToken: "server-token", AccountToken: "account-token"}, pf.srv.URL, nil)
	if err := pm.Check(ctx); err != nil {
		t.Fatal(err)
	}
	d, err = pm.(DomainChecker).Domain(ctx, "northquay.test")
	if err != nil || d == nil || !d.Verified || len(d.Records) != 2 || d.Records[1].Verified {
		t.Fatalf("postmark: %+v %v", d, err)
	}
	// Without an account token there is nothing to ask.
	if d, err := NewPostmark(PostmarkConfig{ServerToken: "server-token"}, pf.srv.URL, nil).(DomainChecker).Domain(ctx, "northquay.test"); d != nil || err != nil {
		t.Errorf("%+v %v", d, err)
	}
	bad := NewPostmark(PostmarkConfig{ServerToken: "server-token", AccountToken: "wrong"}, pf.srv.URL, nil)
	if err := bad.Check(ctx); err == nil || !IsPermanent(err) {
		t.Errorf("bad account token accepted: %v", err)
	}
}

func TestSESAccountChecks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"SendingEnabled": false})
	}))
	defer srv.Close()
	err := NewSES(SESConfig{Region: "eu-west-1"}, srv.URL, nil).Check(context.Background())
	if err == nil || !IsPermanent(err) {
		t.Fatalf("paused account passed: %v", err)
	}
}

func TestPostmarkErrorInOKResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ErrorCode": 406, "Message": "You tried to send to recipients that have all been marked as inactive."})
	}))
	defer srv.Close()
	_, err := NewPostmark(PostmarkConfig{ServerToken: "t"}, srv.URL, nil).Send(context.Background(), testMessage())
	if !IsPermanent(err) || RelayMessage(err) == "" {
		t.Fatalf("%v", err)
	}
}

func TestFieldsOfBorrowsATo(t *testing.T) {
	m := Message{Recipients: []string{"x@example.org", "y@example.org"},
		Raw: []byte("From: a@northquay.test\r\nCc: y@example.org\r\nSubject: s\r\n\r\nb\r\n")}
	f := fieldsOf(m)
	if len(f.to) != 1 || f.to[0] != "x@example.org" || len(f.bcc) != 0 || len(f.cc) != 1 {
		t.Errorf("%+v", f)
	}
}

func TestErrorText(t *testing.T) {
	if s := permanent(550, "no").Error(); s != "permanent relay error 550: no" {
		t.Error(s)
	}
	if s := temporary(0, "later").Error(); s != "temporary relay error: later" {
		t.Error(s)
	}
	if !IsPermanent(httpFailure(400, "")) || IsPermanent(httpFailure(500, "")) || IsPermanent(httpFailure(429, "")) {
		t.Error("httpFailure classification")
	}
	if RelayMessage(context.Canceled) != "context canceled" {
		t.Error("RelayMessage of plain error")
	}
}
