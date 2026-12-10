package outbound

import (
	"net/mail"
	"strings"
	"testing"
	"time"

	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
)

func TestBackoff(t *testing.T) {
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute, time.Hour, time.Hour}
	for i, w := range want {
		if got := backoff(i + 1); got != w {
			t.Errorf("backoff(%d) = %v, want %v", i+1, got, w)
		}
	}
	// Retrying for 72 hours at most hourly is well over 70 attempts, far
	// below the job's 25-crash limit because snoozes do not count.
	total, n := time.Duration(0), 0
	for total < RetryWindow {
		n++
		total += backoff(n)
	}
	if n < 70 || n > 80 {
		t.Errorf("%d attempts in 72 hours", n)
	}
}

func TestBuildVariants(t *testing.T) {
	base := draft{From: &mail.Address{Name: "Zoë", Address: "z@northquay.test"}, To: []*mail.Address{{Address: "a@example.org"}},
		Subject: "Grüße", Text: "line one\nline two", MessageID: "m@northquay.test", Date: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}
	for name, d := range map[string]draft{
		"text":       base,
		"alt":        func() draft { d := base; d.HTML = "<p>hi</p>"; return d }(),
		"attachment": func() draft { d := base; d.Attachments = []AttachmentInput{{Filename: "a.txt", ContentType: "bad type", Content: []byte("x")}}; return d }(),
	} {
		raw, err := d.build()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		p := mailmime.ParseBytes(raw)
		if p.Subject != "Grüße" || p.From.Name != "Zoë" || strings.TrimSpace(p.Text) != "line one\nline two" || len(p.Problems) != 0 {
			t.Errorf("%s: %+v", name, p)
		}
		if name == "attachment" && (len(p.Attachments) != 1 || p.Attachments[0].ContentType != "application/octet-stream") {
			t.Errorf("attachment: %+v", p.Attachments)
		}
	}
}

func TestParseAddresses(t *testing.T) {
	got, err := parseAddresses(map[string][]string{"to": {"A <a@Example.ORG>"}, "cc": {"a@example.org", "b@example.org"}, "bcc": {"B@example.org"}})
	// Addresses differing only in case are one recipient, kept where they
	// first appear.
	if err != nil || len(got) != 2 || got[0].addr.Address != "a@example.org" || got[1].addr.Address != "b@example.org" || got[1].field != "cc" {
		t.Fatalf("%+v %v", got, err)
	}
	for _, bad := range []string{"", "a@", "@b.c", "a@localhost", "a b@c.d"} {
		if _, err := parseAddresses(map[string][]string{"to": {bad}}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
