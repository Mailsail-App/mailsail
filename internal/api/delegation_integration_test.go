//go:build integration

package api

import (
	"bytes"
	"testing"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/mail/directory"
)

func TestMailboxDelegation(t *testing.T) {
	w := newGroupWorld(t)
	owner, ana := w.owner, w.ana
	owner.post("/admin/relays", w.e.smtpRelay("Relay")).want(200)
	box := "/mail/mailboxes/" + w.ownerBox.String() + "/delegates"

	// Only the owner of a personal mailbox manages its delegates.
	ana.get(box).wantError(404, "not_found")
	ana.post(box, map[string]any{"email": "ana@northquay.co", "permission": "write"}).wantError(404, "not_found")
	var shared directory.MailboxView
	owner.post("/admin/mailboxes", map[string]any{"address": "team@northquay.co", "type": "shared"}).want(200).decode(&shared)
	owner.get("/mail/mailboxes/" + shared.ID.String() + "/delegates").wantError(404, "not_found")

	owner.post(box, map[string]any{"email": "ana@northquay.co", "permission": "owner"}).wantError(400, "invalid_permission")
	owner.post(box, map[string]any{"email": "nobody@northquay.co", "permission": "read"}).wantError(400, "unknown_person")
	owner.post(box, map[string]any{"email": "owner@northquay.co", "permission": "read"}).wantError(400, "delegate_self")

	// Read only: Ana sees the mailbox but cannot send from it.
	var d directory.Delegate
	owner.post(box, map[string]any{"email": "Ana@NorthQuay.co", "permission": "read"}).want(200).decode(&d)
	if d.UserID != w.anaID || d.Permission != "read" {
		t.Fatalf("delegate: %+v", d)
	}
	var boxes []struct {
		ID uuid.UUID `json:"id"`
	}
	ana.get("/mail/mailboxes").want(200).decode(&boxes)
	if len(boxes) != 2 {
		t.Fatalf("ana's mailboxes: %+v", boxes)
	}
	send := map[string]any{"from": "harriet@northquay.co", "to": []string{"client@outside.example"}, "subject": "on behalf", "text": "x"}
	ana.post("/mail/send", send).wantError(403, "sender_not_allowed")

	// Full access: she sends on the owner's behalf, with a Sender field.
	owner.post(box, map[string]any{"user_id": w.anaID, "permission": "write"}).want(200)
	var res struct {
		JobID uuid.UUID `json:"job_id"`
	}
	ana.post("/mail/send", send).want(200).decode(&res)
	w.e.waitSent(res.JobID)
	msgs := w.e.relay.messages()
	raw := msgs[len(msgs)-1].Raw
	if !bytes.Contains(raw, []byte("Sender: <ana@northquay.co>")) || !bytes.Contains(raw, []byte("From: <harriet@northquay.co>")) {
		t.Fatalf("sent by the delegate:\n%s", raw[:min(len(raw), 400)])
	}
	// The owner's own mail has no Sender field.
	owner.post("/mail/send", send).want(200).decode(&res)
	w.e.waitSent(res.JobID)
	msgs = w.e.relay.messages()
	if bytes.Contains(msgs[len(msgs)-1].Raw, []byte("Sender:")) {
		t.Fatal("the owner's own mail names a sender")
	}

	var list []directory.Delegate
	owner.get(box).want(200).decode(&list)
	if len(list) != 1 || list[0].Permission != "write" {
		t.Fatalf("delegates: %+v", list)
	}
	// The delegate may give it up; then it is gone.
	ana.do("DELETE", box+"/"+w.anaID.String(), nil).want(204)
	ana.do("DELETE", box+"/"+w.anaID.String(), nil).wantError(404, "not_found")
	ana.post("/mail/send", send).wantError(403, "sender_not_allowed")
	var entries []struct {
		Action string `json:"action"`
	}
	owner.get("/admin/audit-logs?limit=200").want(200).decode(&entries)
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.Action] = true
	}
	if !seen["mailbox.delegate"] || !seen["mailbox.undelegate"] {
		t.Fatalf("audit: %v", seen)
	}
}
