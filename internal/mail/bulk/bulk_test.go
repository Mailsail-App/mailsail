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

		// One sending signal alone: receipts, alerts, person-to-person mail.
		{"amazon ses (any mail it sends)", "Feedback-ID: 1.us-east-1.abc=:AmazonSES\r\n", false},
		{"google alert", "Feedback-ID: P0:22:accountsecurity:google\r\n", false},
		{"sendgrid password reset", "X-SG-EID: 1\r\n", false},
		{"mailgun receipt", "X-CSA-Complaints: csa-complaints@eco.de\r\nX-Mailgun-Tag: receipt\r\n", false},
		{"cron mail", "Precedence: bulk\r\n", false},
		{"sendgrid mailer", "X-Mailer: SendGrid\r\n", false},

		// A way to unsubscribe alone: notifications.
		{"notification", "List-Unsubscribe: <https://x.example/u>\r\n", false},
		{"github notification", "List-ID: o/r <r.o.github.com>\r\nList-Unsubscribe: <mailto:u@reply.github.com>, <https://github.com/notifications/unsubscribe/x>\r\nList-Archive: https://github.com/o/r\r\n", false},

		// Marketing signals.
		{"one-click unsubscribe", "List-Unsubscribe: <https://x.example/u>\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n", true},
		{"marketing header", "X-Mailchimp-Campaign: 1\r\n", true},
		{"marketing mailer", "X-Mailer: MailChimp Mailer\r\n", true},
		{"announcement list", "List-Id: <news.x.example>\r\nList-Post: NO\r\n", true},

		// A sending signal with a way to unsubscribe.
		{"newsletter via ses", "Feedback-ID: 1:AmazonSES\r\nList-Unsubscribe: <mailto:u@x.example>\r\n", true},
		{"newsletter via sendgrid", "X-SG-EID: 1\r\nList-Unsubscribe: <https://x.example/u>\r\n", true},
		{"old-style list", "Precedence: bulk\r\nList-Unsubscribe: <mailto:u@x.example>\r\n", true},

		// Discussion lists and automatic replies.
		{"discussion list", "List-Id: <dev.x.example>\r\nList-Post: <mailto:dev@x.example>\r\nList-Unsubscribe: <mailto:u@x.example>\r\nPrecedence: list\r\n", false},
		{"discussion list via an ESP", "List-Id: <dev.x.example>\r\nList-Post: <mailto:dev@x.example>\r\nX-Mailgun-Tag: x\r\nList-Unsubscribe: <mailto:u@x.example>\r\n", false},
		{"discussion list post by a marketer", "List-Id: <dev.x.example>\r\nList-Post: <mailto:dev@x.example>\r\nX-Mailer: MailChimp\r\n", true},
		{"out of office", "Auto-Submitted: auto-replied\r\nPrecedence: bulk\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\nList-Unsubscribe: <https://x.example/u>\r\n", false},
		{"x-autoreply", "X-Autoreply: yes\r\nX-Mailer: MailChimp\r\n", false},
		{"auto-generated is not a reply", "Auto-Submitted: auto-generated\r\nX-Mailer: MailChimp\r\n", true},
	} {
		m := mailmime.ParseBytes([]byte("From: a@example.org\r\nSubject: s\r\n" + tc.headers + "\r\nbody\r\n"))
		if got := Classify(m); got.Bulk != tc.bulk {
			t.Errorf("%s: bulk = %v (%v)", tc.name, got.Bulk, got.Reasons)
		}
	}
	// The reasons name every signal, whether or not it decided.
	m := mailmime.ParseBytes([]byte("From: a@x.example\r\nFeedback-ID: 1\r\nList-Unsubscribe: <https://x.example/u>\r\nAuto-Submitted: auto-replied\r\n\r\nb"))
	got := Classify(m)
	if !slices.Equal(got.Reasons, []string{"list-unsubscribe", "feedback-id"}) || !got.AutoReply || got.Bulk {
		t.Errorf("%+v", got)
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
