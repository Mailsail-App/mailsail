//go:build integration

package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/vault"
)

func TestRetentionAndLegalHold(t *testing.T) {
	w := newJMAPWorld(t)
	e, owner := w.e, w.owner
	ctx := context.Background()
	var team struct{ ID uuid.UUID }
	owner.post("/admin/mailboxes", map[string]any{"address": "team@northquay.co", "display_name": "Team", "type": "shared"}).want(200).decode(&team)
	for i := range 3 {
		e.deliver(fmt.Sprintf("From: client%d@example.com\r\nTo: harriet@northquay.co\r\nSubject: Contract %d\r\n\r\nFrom the start, terms.\r\n", i, i), "harriet@northquay.co")
	}
	for i := range 2 {
		e.deliver(fmt.Sprintf("From: vendor@example.com\r\nTo: team@northquay.co\r\nSubject: Invoice %d\r\n\r\nx\r\n", i), "team@northquay.co")
	}
	count := func(mailbox string) int {
		t.Helper()
		var n int
		if err := e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM messages WHERE mailbox_id = $1`, mailbox).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	apply := func() int64 {
		t.Helper()
		n, err := e.vault.Apply(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	// Two of Harriet's messages and all the team's are 60 days old.
	if _, err := e.store.Pool().Exec(ctx, `UPDATE messages SET received_at = now() - interval '60 days'
		WHERE mailbox_id = $2 OR id IN (SELECT id FROM messages WHERE mailbox_id = $1 AND subject <> 'Contract 2')`, w.account, team.ID); err != nil {
		t.Fatal(err)
	}

	// Rules: 30 days by default, a year for the team.
	owner.do("PUT", "/admin/retention", map[string]any{"days": 0}).wantError(400, "invalid_days")
	owner.do("PUT", "/admin/retention", map[string]any{"days": 30, "mailbox_id": uuid.New()}).wantError(400, "unknown_mailbox")
	var def, teamRule vault.Rule
	owner.do("PUT", "/admin/retention", map[string]any{"days": 30}).want(200).decode(&def)
	owner.do("PUT", "/admin/retention", map[string]any{"days": 365, "mailbox_id": team.ID}).want(200).decode(&teamRule)
	var rules []vault.Rule
	owner.get("/admin/retention").want(200).decode(&rules)
	if len(rules) != 2 || rules[0].MailboxID != nil || rules[1].MailboxAddress != "team@northquay.co" {
		t.Fatalf("rules = %+v", rules)
	}

	// Harriet's mailbox goes on hold before retention runs: nothing of
	// hers is deleted; the team's mail is within its year.
	var hold vault.Hold
	owner.post("/admin/legal-holds", map[string]any{"name": ""}).wantError(400, "invalid_name")
	owner.post("/admin/legal-holds", map[string]any{"name": "Case 42", "mailbox_id": w.account}).want(200).decode(&hold)
	if hold.MailboxAddress != "harriet@northquay.co" || hold.ReleasedAt != nil {
		t.Fatalf("hold = %+v", hold)
	}
	if n := apply(); n != 0 || count(w.account) != 3 || count(team.ID.String()) != 2 {
		t.Fatalf("applied %d; harriet %d, team %d", n, count(w.account), count(team.ID.String()))
	}

	// What Harriet deletes is kept for the hold.
	inbox := owner.roles(w.account)["inbox"]
	ids := owner.call("Email/query", map[string]any{"accountId": w.account, "filter": map[string]any{"inMailbox": inbox}})["ids"].([]any)
	owner.call("Email/set", map[string]any{"accountId": w.account, "destroy": []any{ids[0]}})
	if count(w.account) != 2 {
		t.Fatal("not deleted from the mailbox")
	}
	var holds []vault.Hold
	owner.get("/admin/legal-holds").want(200).decode(&holds)
	if len(holds) != 1 || holds[0].Preserved != 1 {
		t.Fatalf("holds = %+v", holds)
	}

	// Even deleting the mailbox keeps its mail.
	owner.do("DELETE", "/admin/mailboxes/"+w.account, nil).want(204)
	owner.get("/admin/legal-holds").want(200).decode(&holds)
	if holds[0].Preserved != 3 {
		t.Fatalf("after deleting the mailbox: %+v", holds)
	}
	export := owner.get("/admin/legal-holds/" + hold.ID.String() + "/export").want(200)
	mbox := string(export.Body)
	if export.Header.Get("Content-Type") != "application/mbox" || strings.Count(mbox, "\nFrom ")+boolInt(strings.HasPrefix(mbox, "From ")) != 3 {
		t.Fatalf("export: %q", mbox)
	}
	for _, s := range []string{"Subject: Contract 0", "Subject: Contract 1", "Subject: Contract 2", "\n>From the start"} {
		if !strings.Contains(mbox, s) {
			t.Errorf("export lacks %q", s)
		}
	}

	// A workspace-wide hold stops retention everywhere.
	var all vault.Hold
	owner.post("/admin/legal-holds", map[string]any{"name": "Audit"}).want(200).decode(&all)
	owner.do("PUT", "/admin/retention", map[string]any{"days": 30, "mailbox_id": team.ID}).want(200)
	if n := apply(); n != 0 || count(team.ID.String()) != 2 {
		t.Fatalf("applied %d under a workspace hold", n)
	}

	// Releasing destroys what only that hold kept.
	owner.post("/admin/legal-holds/"+hold.ID.String()+"/release", nil).want(200).decode(&hold)
	if hold.ReleasedAt == nil {
		t.Fatal("not released")
	}
	// The workspace hold still covers Harriet's old mail.
	var held int
	_ = e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM held_messages`).Scan(&held)
	if held != 3 {
		t.Fatalf("held after the first release = %d", held)
	}
	owner.post("/admin/legal-holds/"+hold.ID.String()+"/release", nil).wantError(409, "hold_released")
	owner.get("/admin/legal-holds/"+hold.ID.String()+"/export").wantError(409, "hold_released")
	owner.post("/admin/legal-holds/"+all.ID.String()+"/release", nil).want(200)
	_ = e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM held_messages`).Scan(&held)
	if held != 0 {
		t.Fatalf("held after releasing everything = %d", held)
	}

	// Now retention runs.
	if n := apply(); n != 2 || count(team.ID.String()) != 0 {
		t.Fatalf("applied %d; team %d", n, count(team.ID.String()))
	}
	owner.do("DELETE", "/admin/retention/"+def.ID.String(), nil).want(204)
	owner.do("DELETE", "/admin/retention/"+def.ID.String(), nil).wantError(404, "not_found")

	// Only admins.
	member, _ := e.member(owner, "ana@northquay.co", "member")
	member.get("/admin/legal-holds").wantError(403, "forbidden")
	member.get("/admin/retention").wantError(403, "forbidden")

	logs := string(owner.get("/admin/audit-logs").want(200).Body)
	for _, action := range []string{"retention.set", "retention.remove", "retention.applied", "legal_hold.create", "legal_hold.release", "legal_hold.export"} {
		if !strings.Contains(logs, action) {
			t.Errorf("audit log lacks %s", action)
		}
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
