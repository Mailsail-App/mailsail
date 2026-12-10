//go:build integration

package api

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/mailsail-app/mailsail/internal/mail/directory"
	"github.com/mailsail-app/mailsail/internal/mail/reader"
	"github.com/mailsail-app/mailsail/internal/mail/relay"
)

func mailMsg(subject, id, extra, body string) string {
	return "From: Sender <sender@example.org>\r\nTo: harriet@northquay.co\r\nSubject: " + subject +
		"\r\nDate: Thu, 10 Dec 2026 09:30:00 +0000\r\nMessage-ID: <" + id + ">\r\n" + extra + "\r\n" + body + "\r\n"
}

func TestMailReadAPI(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	var sess sessionView
	owner.get("/session").want(200).decode(&sess)
	e.verifyDomain(owner, "northquay.co")
	var box directory.MailboxView
	owner.post("/admin/mailboxes", map[string]any{"address": "harriet@northquay.co", "type": "personal", "user_id": sess.User.ID}).want(200).decode(&box)
	staff, _ := e.member(owner, "staff@northquay.co", "member")

	e.dns.SetTXT("_dmarc.bank.example", "v=DMARC1; p=reject")
	e.dns.SetTXT("bank.example", "v=spf1 -all")
	e.deliver(mailMsg("First", "1@x", "", "one"), "harriet@northquay.co")
	e.deliver(mailMsg("Second", "2@x", "In-Reply-To: <1@x>\r\n", "two"), "harriet@northquay.co")
	e.deliver(mailMsg("预算报告", "3@x", "Content-Type: multipart/mixed; boundary=B\r\n",
		"--B\r\nContent-Type: multipart/alternative; boundary=A\r\n\r\n--A\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n请确认第三季度预算\r\n"+
			"--A\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p onclick=\"evil()\">请确认<b>第三季度</b>预算</p>\r\n--A--\r\n"+
			"--B\r\nContent-Type: application/pdf; name=\"q3.pdf\"\r\nContent-Disposition: attachment; filename=\"q3.pdf\"\r\n\r\n%PDF-1.4\r\n--B--"), "harriet@northquay.co")
	e.deliver(strings.Replace(mailMsg("Urgent: verify", "4@x", "", "click"), "sender@example.org", "security@bank.example", 1), "harriet@northquay.co")

	var boxes []reader.MailboxView
	owner.get("/mail/mailboxes").want(200).decode(&boxes)
	if len(boxes) != 1 || boxes[0].Address != "harriet@northquay.co" || boxes[0].Permission != "owner" || len(boxes[0].Folders) != 6 {
		t.Fatalf("mailboxes %+v", boxes)
	}
	counts := map[string]int64{}
	for _, f := range boxes[0].Folders {
		counts[*f.Role] = f.Total
	}
	if counts["inbox"] != 3 || counts["junk"] != 1 {
		t.Errorf("folder counts %v", counts)
	}

	base := "/mail/mailboxes/" + box.ID.String() + "/messages"
	var page reader.Page
	owner.get(base + "?limit=2").want(200).decode(&page)
	if len(page.Messages) != 2 || page.Next == "" || page.Messages[0].Subject != "预算报告" {
		t.Fatalf("page 1: %+v", page)
	}
	var page2 reader.Page
	owner.get(base + "?limit=2&cursor=" + page.Next).want(200).decode(&page2)
	if len(page2.Messages) != 1 || page2.Next != "" || page2.Messages[0].Subject != "First" {
		t.Fatalf("page 2: %+v", page2)
	}
	if page.Messages[1].ThreadID != page2.Messages[0].ThreadID {
		t.Error("reply not threaded with its parent")
	}
	var junk reader.Page
	owner.get(base + "?folder=junk").want(200).decode(&junk)
	if len(junk.Messages) != 1 || junk.Messages[0].Auth.DMARC != "fail" {
		t.Errorf("junk %+v", junk)
	}
	var found reader.Page
	owner.get(base + "?q=%E9%A2%84%E7%AE%97").want(200).decode(&found) // 预算
	if len(found.Messages) != 1 || found.Messages[0].Subject != "预算报告" {
		t.Errorf("search: %+v", found)
	}
	owner.get(base+"?cursor=garbage").wantError(400, "invalid_cursor")
	owner.get(base+"?folder=nonexistent").wantError(404, "not_found")

	var m reader.Message
	res := owner.get("/mail/messages/" + page.Messages[0].ID.String()).want(200)
	res.decode(&m)
	if !strings.Contains(m.Text, "请确认第三季度预算") || !m.HasHTML || len(m.Attachments) != 1 || m.Attachments[0].Filename != "q3.pdf" {
		t.Errorf("message %+v", m)
	}
	if bytes.Contains(res.Body, []byte("onclick")) || bytes.Contains(res.Body, []byte("<p")) {
		t.Error("HTML body served before the sanitising viewer exists")
	}

	// Mail is private to mailbox members, admins included.
	var staffBoxes []reader.MailboxView
	staff.get("/mail/mailboxes").want(200).decode(&staffBoxes)
	if len(staffBoxes) != 0 {
		t.Errorf("staff sees %+v", staffBoxes)
	}
	staff.get(base).wantError(404, "not_found")
	staff.get("/mail/messages/"+m.ID.String()).wantError(404, "not_found")
	admin, _ := e.member(owner, "admin2@northquay.co", "admin")
	admin.get(base).wantError(404, "not_found")
	e.client().get("/mail/mailboxes").wantError(401, "unauthorized")
}

func TestRelayAdminAPI(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	var v relay.View
	owner.post("/admin/relays", map[string]string{"kind": "resend", "name": "Resend", "api_key": "re_live_abcdefgh", "webhook_secret": "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"}).want(200).decode(&v)
	if v.WebhookURL != testOrigin+"/hooks/provider/resend/"+v.ID.String() || v.APIKeyHint != "…efgh" {
		t.Errorf("view %+v", v)
	}
	res := owner.get("/admin/relays").want(200)
	if bytes.Contains(res.Body, []byte("re_live_abcdefgh")) || bytes.Contains(res.Body, []byte("whsec_")) {
		t.Errorf("secrets in list: %s", res.Body)
	}
	owner.post("/admin/relays", map[string]string{"kind": "ses", "name": "x", "topic_arn": "nope"}).wantError(400, "invalid_topic_arn")

	// The webhook is reachable without a session or same-origin headers,
	// and refuses unsigned requests.
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/hooks/provider/resend/"+v.ID.String(), strings.NewReader(`{"type":"email.received","data":{"email_id":"x"}}`))
	req.Header.Set("Origin", "https://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("unsigned webhook: %d", resp.StatusCode)
	}

	owner.do("DELETE", "/admin/relays/"+v.ID.String(), nil).want(204)
	owner.do("DELETE", "/admin/relays/"+v.ID.String(), nil).wantError(404, "not_found")
}
