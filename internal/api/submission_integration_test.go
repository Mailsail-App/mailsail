//go:build integration

package api

import (
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"github.com/mailsail-app/mailsail/internal/submission"
)

// startSubmission starts the submission server for an IMAP world.
func startSubmission(t *testing.T, w *imapWorld) string {
	t.Helper()
	srv := submission.New(submission.Options{JMAP: w.e.jmap, Auth: w.e.auth, InsecureAuth: true, Hostname: "mx.test"})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

func smtpDial(t *testing.T, addr string) *smtp.Client {
	t.Helper()
	c, err := smtp.Dial(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func smtpCode(err error) int {
	var se *smtp.SMTPError
	if errors.As(err, &se) {
		return se.Code
	}
	return 0
}

// waitRelayed waits until the relay holds n messages.
func waitRelayed(t *testing.T, w *imapWorld, n int) []relayed {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if got := w.e.relay.messages(); len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("relay has %d messages, want %d", len(w.e.relay.messages()), n)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestSubmission(t *testing.T) {
	w := newIMAPWorld(t)
	addr := startSubmission(t, w)
	roles := w.owner.roles(w.account)

	// Nothing before signing in; the account password is refused.
	c := smtpDial(t, addr)
	if err := c.Mail(w.address, nil); smtpCode(err) != 530 {
		t.Fatalf("MAIL before AUTH: %v", err)
	}
	if err := c.Auth(sasl.NewPlainClient("", "owner@northquay.co", testPassword)); smtpCode(err) != 535 {
		t.Fatalf("account password: %v", err)
	}

	// AUTH PLAIN with the app password; Bcc goes only in the envelope.
	if err := c.Auth(sasl.NewPlainClient("", "owner@northquay.co", w.secret)); err != nil {
		t.Fatal(err)
	}
	msg := "From: Harriet Chen <harriet@northquay.co>\r\n" +
		"To: dana@example.org\r\n" +
		"Cc: eli@example.org\r\n" +
		"Bcc: secret@example.org\r\n" +
		"Subject: Over SMTP\r\n" +
		"\r\n" +
		"Hello from a mail app.\r\n"
	if err := c.SendMail(w.address, []string{"dana@example.org", "eli@example.org", "secret@example.org"}, strings.NewReader(msg)); err != nil {
		t.Fatal(err)
	}
	got := waitRelayed(t, w, 1)
	out := got[0]
	if out.From != w.address || strings.Join(out.To, ",") != "dana@example.org,eli@example.org,secret@example.org" {
		t.Fatalf("envelope: %s -> %v", out.From, out.To)
	}
	raw := string(out.Raw)
	if strings.Contains(raw, "secret@example.org") {
		t.Fatalf("Bcc was sent:\n%s", raw)
	}
	for _, h := range []string{"\r\nDate: ", "\r\nMessage-ID: <", "Subject: Over SMTP"} {
		if !strings.Contains("\r\n"+raw, h) {
			t.Fatalf("no %q in:\n%s", h, raw)
		}
	}
	sent := w.emailIn(roles["sent"])
	if kw, ok := sent["Over SMTP"]; !ok || kw["$seen"] != true {
		t.Fatalf("Sent folder: %v", sent)
	}

	// From an address the user may not send as: refused, nothing filed.
	c2 := smtpDial(t, addr)
	if err := c2.Auth(sasl.NewLoginClient("owner@northquay.co", w.secret)); err != nil {
		t.Fatalf("AUTH LOGIN: %v", err)
	}
	forged := "From: ceo@example.org\r\nTo: dana@example.org\r\nSubject: Forged\r\n\r\nHi\r\n"
	if err := c2.SendMail(w.address, []string{"dana@example.org"}, strings.NewReader(forged)); smtpCode(err) != 550 {
		t.Fatalf("forged From: %v", err)
	}
	if _, ok := w.emailIn(roles["sent"])["Forged"]; ok {
		t.Fatal("a refused message was filed in Sent")
	}
	if n := len(w.e.relay.messages()); n != 1 {
		t.Fatalf("relay has %d messages", n)
	}

	// The mail app then saves its own copy to Sent over IMAP: no duplicate.
	ic := w.login(t, nil)
	sel, err := ic.Select("Sent", nil).Wait()
	if err != nil {
		t.Fatal(err)
	}
	copyRaw := out.Raw
	ap := ic.Append("Sent", int64(len(copyRaw)), &imap.AppendOptions{Flags: []imap.Flag{imap.FlagSeen}})
	if _, err := ap.Write(copyRaw); err != nil {
		t.Fatal(err)
	}
	if err := ap.Close(); err != nil {
		t.Fatal(err)
	}
	res, err := ap.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if res.UID == 0 || res.UID >= sel.UIDNext {
		t.Fatalf("APPEND to Sent gave UID %d (UIDNEXT was %d)", res.UID, sel.UIDNext)
	}
	ids := w.owner.call("Email/query", map[string]any{"accountId": w.account, "filter": map[string]any{"inMailbox": roles["sent"]}})["ids"].([]any)
	if len(ids) != 1 {
		t.Fatalf("Sent holds %d messages", len(ids))
	}
	// A different message appended to Sent is still stored.
	other := []byte("From: harriet@northquay.co\r\nTo: dana@example.org\r\nMessage-ID: <other@mx.test>\r\nSubject: Saved elsewhere\r\n\r\nHi\r\n")
	ap = ic.Append("Sent", int64(len(other)), nil)
	_, _ = ap.Write(other)
	_ = ap.Close()
	if _, err := ap.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.emailIn(roles["sent"])["Saved elsewhere"]; !ok {
		t.Fatal("a new message appended to Sent was dropped")
	}
}
