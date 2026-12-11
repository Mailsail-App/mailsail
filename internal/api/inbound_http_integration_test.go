//go:build integration

package api

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const testInboundSecret = "test-inbound-secret-0123456789abcdef"

func (e *env) postInbound(secret, from, to, body string) (int, string) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.srv.URL+"/hooks/inbound", strings.NewReader(body))
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	req.Header.Set("X-Mailsail-Mail-From", from)
	req.Header.Set("X-Mailsail-Rcpt-To", to)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// Mail handed over by HTTP (a Cloudflare Email Worker) is filed like mail
// received over SMTP; the answers tell the sender whether to bounce or
// retry.
func TestInboundHTTP(t *testing.T) {
	w := newJMAPWorld(t)
	e := w.e
	msg := "From: Bob <bob@example.org>\r\nTo: " + w.address + "\r\nSubject: Over HTTP\r\nMessage-ID: <h1@example.org>\r\n\r\nHello\r\n"

	if code, _ := e.postInbound("", "bob@example.org", w.address, msg); code != http.StatusUnauthorized {
		t.Fatalf("no secret: %d", code)
	}
	if code, _ := e.postInbound("wrong-secret-wrong-secret-wrong-secret", "bob@example.org", w.address, msg); code != http.StatusUnauthorized {
		t.Fatalf("wrong secret: %d", code)
	}
	if code, body := e.postInbound(testInboundSecret, "bob@example.org", "nobody@northquay.co", msg); code != http.StatusUnprocessableEntity || !strings.Contains(body, "no_such_user") {
		t.Fatalf("unknown recipient: %d %s", code, body)
	}
	if code, _ := e.postInbound(testInboundSecret, "bob@example.org", "", msg); code != http.StatusBadRequest {
		t.Fatalf("no recipient: %d", code)
	}
	if code, _ := e.postInbound(testInboundSecret, "bob@example.org", w.address, ""); code != http.StatusBadRequest {
		t.Fatalf("empty: %d", code)
	}
	big := msg + strings.Repeat("x", 1<<20)
	if code, _ := e.postInbound(testInboundSecret, "bob@example.org", w.address, big); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("too large: %d", code)
	}

	code, body := e.postInbound(testInboundSecret, "bob@example.org", w.address+", nobody@northquay.co", msg)
	if code != http.StatusOK {
		t.Fatalf("deliver: %d %s", code, body)
	}
	ctx := context.Background()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var subject, from string
		err := e.store.Pool().QueryRow(ctx, `SELECT subject, from_addr FROM messages WHERE subject = 'Over HTTP'`).Scan(&subject, &from)
		if err == nil {
			if from != "bob@example.org" {
				t.Fatalf("from %q", from)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("message not filed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	var source string
	if err := e.store.Pool().QueryRow(ctx, `SELECT source FROM inbound_deliveries ORDER BY created_at DESC LIMIT 1`).Scan(&source); err == nil && source != "http" {
		t.Errorf("source %q", source)
	}
	e.checkCounts()
}
