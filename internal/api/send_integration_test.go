//go:build integration

package api

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/mail/outbound"
)

// M3 over HTTP: send, see what happened, the suppression list and the
// daily limit.
func TestSendAPI(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	e.verifyDomain(owner, "northquay.co")
	var box struct{ ID uuid.UUID }
	owner.post("/admin/mailboxes", map[string]any{"address": "harriet@northquay.co", "type": "shared"}).want(200).decode(&box)
	var ownerID uuid.UUID
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT id FROM users WHERE email = 'owner@northquay.co'`).Scan(&ownerID)
	owner.do("PUT", "/admin/mailboxes/"+box.ID.String()+"/members/"+ownerID.String(), map[string]string{"permission": "owner"}).want(204)

	msg := map[string]any{"from": "harriet@northquay.co", "to": []string{"a@example.org", "gone@example.org"}, "subject": "Hi", "text": "Hello"}
	owner.post("/mail/send", msg).wantError(409, "no_sending_relay")
	owner.post("/admin/relays", e.smtpRelay("Relay")).want(200)

	owner.post("/admin/suppressions", map[string]string{"address": "gone@example.org"}).want(200)
	owner.post("/admin/suppressions", map[string]string{"address": "GONE@example.org"}).wantError(409, "already_suppressed")
	owner.post("/admin/suppressions", map[string]string{"address": "nonsense"}).wantError(400, "invalid_address")

	var res outbound.SendResult
	owner.post("/mail/send", msg).want(200).decode(&res)
	if len(res.Recipients) != 1 || len(res.Removed) != 1 || res.Removed[0].Address != "gone@example.org" {
		t.Fatalf("%+v", res)
	}
	e.waitSent(res.JobID)
	if e.relay.count() != 1 {
		t.Errorf("relay got %d messages", e.relay.count())
	}
	var d []outbound.Delivery
	owner.get("/mail/messages/" + res.MessageID.String() + "/delivery").want(200).decode(&d)
	if len(d) != 1 || d[0].Status != "sent" {
		t.Errorf("%+v", d)
	}
	// Someone without access to the mailbox can neither send from it nor
	// see what was sent.
	staff, _ := e.member(owner, "staff@northquay.co", "member")
	staff.post("/mail/send", msg).wantError(403, "sender_not_allowed")
	staff.get("/mail/messages/" + res.MessageID.String() + "/delivery").wantError(404, "not_found")

	owner.do("DELETE", "/admin/suppressions/gone@example.org", nil).want(204)
	owner.do("DELETE", "/admin/suppressions/gone@example.org", nil).wantError(404, "not_found")

	// The daily limit.
	var st outbound.SendingSettings
	owner.get("/admin/sending").want(200).decode(&st)
	if st.Effective != nil || st.UsedToday != 1 || !st.Editable {
		t.Errorf("%+v", st)
	}
	owner.do("PUT", "/admin/sending", map[string]any{"daily_limit": 2}).want(200).decode(&st)
	owner.post("/mail/send", msg).wantError(429, "daily_send_limit_reached")
	owner.do("PUT", "/admin/sending", map[string]any{"daily_limit": -1}).wantError(400, "invalid_limit")

	// Bodies up to the attachment limit are accepted on /mail/send only.
	big := strings.Repeat("a", 2<<20)
	owner.post("/admin/suppressions", map[string]string{"address": big}).wantError(413, "body_too_large")
	owner.do("PUT", "/admin/sending", map[string]any{"daily_limit": nil}).want(200)
	owner.post("/mail/send", map[string]any{"from": "harriet@northquay.co", "to": []string{"a@example.org"}, "text": big}).want(200)
}
