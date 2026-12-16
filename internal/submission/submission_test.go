package submission

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-smtp"
)

func code(err error) int {
	var se *smtp.SMTPError
	if errors.As(err, &se) {
		return se.Code
	}
	return 0
}

func TestPrepare(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	raw, from, err := prepare([]byte("From: Harriet <harriet@northquay.co>\r\nSubject: Hi\r\n\r\nBody\r\n"), "mx.test", now)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if from != "harriet@northquay.co" || !strings.HasPrefix(s, "Date: Wed, 16 Dec 2026 09:00:00 +0000\r\nMessage-ID: <") ||
		!strings.Contains(s, "@mx.test>\r\nFrom: Harriet") {
		t.Fatalf("from %q:\n%s", from, s)
	}

	// Headers already there are kept as they are.
	in := "Date: Tue, 15 Dec 2026 08:00:00 +0000\r\nMessage-ID: <a@b>\r\nFrom: harriet@northquay.co\r\n\r\nx"
	raw, _, err = prepare([]byte(in), "", now)
	if err != nil || string(raw) != in {
		t.Fatalf("%v:\n%s", err, raw)
	}
	_, _, err = prepare([]byte("From: a@b.test\r\n\r\nx"), "", now)
	if err != nil {
		t.Fatal(err)
	}

	for _, bad := range []string{
		"Subject: no From\r\n\r\nx",
		"From: a@b.test, c@d.test\r\n\r\nx",
		"From: not an address\r\n\r\nx",
	} {
		if _, _, err := prepare([]byte(bad), "", now); code(err) != 554 {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestLoginServer(t *testing.T) {
	var gotUser, gotPass string
	check := func(u, p string) error {
		gotUser, gotPass = u, p
		if p != "right" {
			return errAuthFailed
		}
		return nil
	}

	// Without an initial response: both prompts.
	l := &loginServer{check: check}
	if c, done, err := l.Next(nil); string(c) != "Username:" || done || err != nil {
		t.Fatalf("%q %v %v", c, done, err)
	}
	if c, done, err := l.Next([]byte("harriet@northquay.co")); string(c) != "Password:" || done || err != nil {
		t.Fatalf("%q %v %v", c, done, err)
	}
	if _, done, err := l.Next([]byte("right")); !done || err != nil || gotUser != "harriet@northquay.co" || gotPass != "right" {
		t.Fatalf("%v %v %q %q", done, err, gotUser, gotPass)
	}
	if _, _, err := l.Next([]byte("more")); err == nil {
		t.Fatal("accepted a response after the end")
	}

	// With the user name as the initial response, and a wrong password.
	l = &loginServer{check: check}
	if c, _, _ := l.Next([]byte("dana@example.org")); string(c) != "Password:" {
		t.Fatalf("%q", c)
	}
	if _, done, err := l.Next([]byte("wrong")); !done || code(err) != 535 {
		t.Fatalf("%v %v", done, err)
	}
}

func TestCreatedAndRefusal(t *testing.T) {
	id, err := created(json.RawMessage(`{"created":{"m":{"id":"E1"}}}`), "m")
	if err != nil || id != "E1" {
		t.Fatalf("%q %v", id, err)
	}
	if _, err := created(json.RawMessage(`{}`), "m"); err == nil || code(err) != 0 {
		t.Fatalf("missing: %v", err)
	}
	if _, err := created(json.RawMessage(`nope`), "m"); err == nil {
		t.Fatal("bad JSON accepted")
	}
	for typ, want := range map[string]int{
		"tooManyRecipients": 452, "tooLarge": 552, "invalidRecipients": 553, "noRecipients": 553,
		"forbiddenFrom": 550, "forbiddenMailFrom": 550, "overQuota": 552, "somethingElse": 550,
	} {
		_, err := created(json.RawMessage(`{"notCreated":{"s":{"type":"`+typ+`"}}}`), "s")
		if code(err) != want {
			t.Errorf("%s: %v", typ, err)
		}
		if !strings.Contains(err.Error(), typ) {
			t.Errorf("%s: description %q", typ, err)
		}
	}
	if err := refusal("tooLarge", "Over 25 MB"); !strings.Contains(err.Error(), "Over 25 MB") {
		t.Errorf("description: %v", err)
	}
}
