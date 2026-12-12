package bulk

import (
	"slices"
	"testing"

	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
)

func TestClassify(t *testing.T) {
	for _, tc := range []struct {
		name, headers string
		bulk          bool
	}{
		{"person", "From: a@example.org\r\n", false},
		{"unsubscribe", "List-Unsubscribe: <https://x.example/u>\r\n", true},
		{"precedence bulk", "Precedence: bulk\r\n", true},
		{"esp header", "X-SG-EID: 1\r\n", true},
		{"esp mailer", "X-Mailer: MailChimp Mailer\r\n", true},
		{"announcement list", "List-Id: <news.x.example>\r\nList-Post: NO\r\n", true},
		{"discussion list", "List-Id: <dev.x.example>\r\nList-Post: <mailto:dev@x.example>\r\nList-Unsubscribe: <mailto:u@x.example>\r\nPrecedence: list\r\n", false},
		{"discussion list via an ESP", "List-Id: <dev.x.example>\r\nList-Post: <mailto:dev@x.example>\r\nX-Mailgun-Tag: x\r\n", true},
	} {
		m := mailmime.ParseBytes([]byte("From: a@example.org\r\nSubject: s\r\n" + tc.headers + "\r\nbody\r\n"))
		if got := Classify(m); got.Bulk != tc.bulk {
			t.Errorf("%s: bulk = %v (%v)", tc.name, got.Bulk, got.Reasons)
		}
	}
}

func TestParseUnsubscribe(t *testing.T) {
	u := ParseUnsubscribe("<mailto:leave@x.example?subject=stop>, <http://x.example/plain>, <https://x.example/u?id=1>", "List-Unsubscribe=One-Click")
	if u.URL != "https://x.example/u?id=1" || u.Mail != "mailto:leave@x.example?subject=stop" || !u.OneClick {
		t.Errorf("%+v", u)
	}
	if u := ParseUnsubscribe("<https://x.example/u>", ""); u.OneClick {
		t.Errorf("one-click without List-Unsubscribe-Post: %+v", u)
	}
	if u := ParseUnsubscribe("https://x.example/u, <javascript:alert(1)>, <https://user:pw@x.example/>", "List-Unsubscribe=One-Click"); u.Any() {
		t.Errorf("%+v", u)
	}
	addr, subject, body := MailtoParts("mailto:Unsub@X.example?subject=Remove%20me%0D%0ABcc:%20x@y&body=please")
	if addr != "unsub@x.example" || subject != "Remove me  Bcc: x@y" || body != "please" {
		t.Errorf("%q %q %q", addr, subject, body)
	}
	for _, bad := range []string{"mailto:a@x.example,b@x.example", "mailto:", "https://x.example"} {
		if a, _, _ := MailtoParts(bad); a != "" {
			t.Errorf("%s: %q", bad, a)
		}
	}
	if !slices.Contains(Classify(mailmime.ParseBytes([]byte("List-Unsubscribe: <https://x.example/u>\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n\r\nx"))).Reasons, "list-unsubscribe-post") {
		t.Error("one-click not a reason")
	}
}
