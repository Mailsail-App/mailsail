//go:build integration

package api

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/mail/directory"
	"github.com/mailsail-app/mailsail/internal/mail/inbound"
	"github.com/mailsail-app/mailsail/internal/mail/msgauth"
)

// deliverWith delivers raw with the given authentication verdicts and
// waits until it is processed, whether or not anything was filed.
func (e *env) deliverWith(raw, mailFrom string, auth msgauth.Result, to ...string) {
	e.t.Helper()
	ctx := context.Background()
	var rcpts []inbound.Recipient
	for _, a := range to {
		r, err := e.inbound.Resolve(ctx, a)
		if err != nil {
			e.t.Fatalf("resolve %s: %v", a, err)
		}
		rcpts = append(rcpts, r)
	}
	var before int
	_ = e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM inbound_deliveries WHERE processed_at IS NOT NULL`).Scan(&before)
	auth.Source = "test"
	if err := e.inbound.Accept(ctx, inbound.Envelope{Source: inbound.SourceSMTP, MailFrom: mailFrom, Recipients: rcpts,
		Relay: &inbound.RelayVerdicts{Auth: auth}}, []byte(raw)); err != nil {
		e.t.Fatal(err)
	}
	waitFor(e.t, func() bool {
		var n int
		_ = e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM inbound_deliveries WHERE processed_at IS NOT NULL`).Scan(&n)
		return n > before
	})
}

var passed = msgauth.Result{SPF: msgauth.Pass, DKIM: msgauth.Pass, DMARC: msgauth.Pass}

// groupWorld is a workspace with two people, each with a personal mailbox.
type groupWorld struct {
	e                *env
	owner, ana       *client
	ownerID, anaID   uuid.UUID
	ownerBox, anaBox uuid.UUID
	domain           string
}

func newGroupWorld(t *testing.T) *groupWorld {
	e := newEnv(t)
	owner := e.setup()
	w := &groupWorld{e: e, owner: owner, domain: "northquay.co"}
	e.verifyDomain(owner, w.domain)
	var sess sessionView
	owner.get("/session").want(200).decode(&sess)
	w.ownerID = sess.User.ID
	w.ana, _ = e.member(owner, "ana@northquay.co", "member")
	w.ana.get("/session").want(200).decode(&sess)
	w.anaID = sess.User.ID
	var box directory.MailboxView
	owner.post("/admin/mailboxes", map[string]any{"address": "harriet@northquay.co", "type": "personal", "user_id": w.ownerID}).want(200).decode(&box)
	w.ownerBox = box.ID
	owner.post("/admin/mailboxes", map[string]any{"address": "ana@northquay.co", "type": "personal", "user_id": w.anaID}).want(200).decode(&box)
	w.anaBox = box.ID
	return w
}

func (w *groupWorld) count(mailbox uuid.UUID, subject string) int {
	var n int
	_ = w.e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM messages WHERE mailbox_id = $1 AND subject = $2`, mailbox, subject).Scan(&n)
	return n
}

func TestGroupsAdmin(t *testing.T) {
	w := newGroupWorld(t)
	owner, ana := w.owner, w.ana

	// Validation and address conflicts.
	owner.post("/admin/groups", map[string]any{"name": ""}).wantError(400, "invalid_name")
	owner.post("/admin/groups", map[string]any{"name": "x", "who_can_post": "nobody"}).wantError(400, "invalid_who_can_post")
	owner.post("/admin/groups", map[string]any{"name": "x", "address": "ana@northquay.co"}).wantError(409, "address_taken")
	owner.post("/admin/groups", map[string]any{"name": "x", "address": "sales@elsewhere.example"}).wantError(400, "unknown_domain")
	ana.post("/admin/groups", map[string]any{"name": "Sales"}).wantError(403, "forbidden")

	var g directory.GroupView
	owner.post("/admin/groups", map[string]any{"name": "Sales", "address": "Sales@NorthQuay.co", "description": "The sales team"}).want(200).decode(&g)
	if g.Address == nil || *g.Address != "sales@northquay.co" || g.WhoCanPost != "workspace" || len(g.Members) != 0 {
		t.Fatalf("created: %+v", g)
	}
	// The address is now taken for mailboxes and aliases too.
	owner.post("/admin/mailboxes", map[string]any{"address": "sales@northquay.co", "type": "shared"}).wantError(409, "address_taken")

	// Members: admins add; a manager may add too; plain members may not.
	gid := g.ID.String()
	ana.do("PUT", "/groups/"+gid+"/members/"+w.ownerID.String(), map[string]string{}).wantError(403, "forbidden")
	owner.do("PUT", "/groups/"+gid+"/members/"+w.anaID.String(), map[string]string{"role": "manager"}).want(204)
	owner.do("PUT", "/groups/"+gid+"/members/"+w.anaID.String(), map[string]string{"role": "boss"}).wantError(400, "invalid_role")
	owner.do("PUT", "/groups/"+gid+"/members/"+uuid.NewString(), map[string]string{}).wantError(404, "not_found")
	ana.do("PUT", "/groups/"+gid+"/members/"+w.ownerID.String(), map[string]string{}).want(204)
	var list []directory.GroupView
	ana.get("/groups").want(200).decode(&list)
	if len(list) != 1 || len(list[0].Members) != 2 || !list[0].MayManage {
		t.Fatalf("groups seen by the manager: %+v", list)
	}

	// Change settings; drop the address.
	owner.do("PUT", "/admin/groups/"+gid, map[string]any{"name": "Sales team", "address": "sales@northquay.co", "who_can_post": "anyone", "members_send": true}).want(200).decode(&g)
	if g.Name != "Sales team" || g.WhoCanPost != "anyone" || !g.MembersSend {
		t.Fatalf("updated: %+v", g)
	}
	owner.do("PUT", "/admin/groups/"+gid, map[string]any{"name": "Sales team", "address": "", "members_send": true}).want(200).decode(&g)
	if g.Address != nil || g.MembersSend {
		t.Fatalf("without an address: %+v", g)
	}
	owner.post("/admin/mailboxes", map[string]any{"address": "sales@northquay.co", "type": "shared"}).want(200)

	// Someone may leave a group themselves.
	owner.do("DELETE", "/groups/"+gid+"/members/"+w.ownerID.String(), nil).want(204)
	owner.do("DELETE", "/groups/"+gid+"/members/"+w.ownerID.String(), nil).wantError(404, "not_found")

	var people []directory.Person
	ana.get("/people").want(200).decode(&people)
	if len(people) != 2 {
		t.Fatalf("people: %+v", people)
	}

	owner.do("DELETE", "/admin/groups/"+gid, nil).want(204)
	owner.get("/groups/"+gid).wantError(404, "not_found")
	var entries []struct {
		Action string `json:"action"`
	}
	owner.get("/admin/audit-logs").want(200).decode(&entries)
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.Action] = true
	}
	for _, a := range []string{"group.create", "group.update", "group.member_set", "group.member_remove", "group.delete"} {
		if !seen[a] {
			t.Errorf("audit log lacks %s", a)
		}
	}
}

func TestGroupDelivery(t *testing.T) {
	w := newGroupWorld(t)
	owner := w.owner
	var g directory.GroupView
	owner.post("/admin/groups", map[string]any{"name": "Team", "address": "team@northquay.co", "who_can_post": "workspace"}).want(200).decode(&g)
	for _, u := range []uuid.UUID{w.ownerID, w.anaID} {
		owner.do("PUT", "/groups/"+g.ID.String()+"/members/"+u.String(), map[string]string{}).want(204)
	}
	r, err := w.e.inbound.Resolve(context.Background(), "team+news@northquay.co")
	if err != nil || r.GroupID != g.ID {
		t.Fatalf("resolve: %+v %v", r, err)
	}

	// From the workspace, authenticated: both get a copy.
	w.e.deliverWith("From: ana@northquay.co\r\nTo: team@northquay.co\r\nSubject: lunch\r\n\r\nnoon\r\n", "ana@northquay.co", passed, "team@northquay.co")
	if w.count(w.ownerBox, "lunch") != 1 || w.count(w.anaBox, "lunch") != 1 {
		t.Fatal("workspace post not delivered to every member")
	}
	// Addressed to the group and to a member directly: one copy each.
	w.e.deliverWith("From: ana@northquay.co\r\nSubject: twice\r\n\r\nx\r\n", "ana@northquay.co", passed, "team@northquay.co", "harriet@northquay.co")
	if w.count(w.ownerBox, "twice") != 1 {
		t.Fatal("a member addressed twice got more than one copy")
	}
	// From outside, or unproven: refused, and recorded.
	w.e.deliverWith("From: stranger@outside.example\r\nSubject: offer\r\n\r\nx\r\n", "stranger@outside.example", passed, "team@northquay.co")
	w.e.deliverWith("From: ana@northquay.co\r\nSubject: forged\r\n\r\nx\r\n", "ana@northquay.co", msgauth.Result{DMARC: msgauth.Fail}, "team@northquay.co")
	if w.count(w.ownerBox, "offer")+w.count(w.ownerBox, "forged") != 0 {
		t.Fatal("refused posts were delivered")
	}
	var entries []struct {
		Action string         `json:"action"`
		Detail map[string]any `json:"detail"`
	}
	owner.get("/admin/audit-logs").want(200).decode(&entries)
	refused := 0
	for _, e := range entries {
		if e.Action == "group.post_refused" {
			refused++
		}
	}
	if refused != 2 {
		t.Fatalf("%d refusals recorded, want 2", refused)
	}

	// Members only.
	gid := g.ID.String()
	owner.do("PUT", "/admin/groups/"+gid, map[string]any{"name": "Team", "address": "team@northquay.co", "who_can_post": "members"}).want(200)
	owner.do("DELETE", "/groups/"+gid+"/members/"+w.anaID.String(), nil).want(204)
	w.e.deliverWith("From: ana@northquay.co\r\nSubject: not a member\r\n\r\nx\r\n", "ana@northquay.co", passed, "team@northquay.co")
	w.e.deliverWith("From: harriet@northquay.co\r\nSubject: member\r\n\r\nx\r\n", "harriet@northquay.co", passed, "team@northquay.co")
	if w.count(w.ownerBox, "not a member") != 0 || w.count(w.ownerBox, "member") != 1 || w.count(w.anaBox, "member") != 0 {
		t.Fatal("members-only policy not applied")
	}

	// Anyone.
	owner.do("PUT", "/admin/groups/"+gid, map[string]any{"name": "Team", "address": "team@northquay.co", "who_can_post": "anyone"}).want(200)
	w.e.deliverWith("From: x@outside.example\r\nSubject: open\r\n\r\nx\r\n", "x@outside.example", msgauth.Result{}, "team@northquay.co")
	if w.count(w.ownerBox, "open") != 1 {
		t.Fatal("open group did not take outside mail")
	}
}

func TestGroupSendAs(t *testing.T) {
	w := newGroupWorld(t)
	owner := w.owner
	owner.post("/admin/relays", w.e.smtpRelay("Relay")).want(200)
	var g directory.GroupView
	owner.post("/admin/groups", map[string]any{"name": "Support", "address": "support@northquay.co"}).want(200).decode(&g)
	owner.do("PUT", "/groups/"+g.ID.String()+"/members/"+w.ownerID.String(), map[string]string{}).want(204)

	send := map[string]any{"from": "support@northquay.co", "to": []string{"customer@outside.example"}, "subject": "hello", "text": "x"}
	owner.post("/mail/send", send).wantError(403, "sender_not_allowed")
	identities := func() []string {
		var out []string
		for _, i := range owner.call("Identity/get", map[string]any{"accountId": w.ownerBox.String()})["list"].([]any) {
			out = append(out, i.(map[string]any)["email"].(string))
		}
		return out
	}
	if got := identities(); len(got) != 1 {
		t.Fatalf("identities before: %v", got)
	}
	state := owner.call("Identity/get", map[string]any{"accountId": w.ownerBox.String()})["state"].(string)

	owner.do("PUT", "/admin/groups/"+g.ID.String(), map[string]any{"name": "Support", "address": "support@northquay.co", "members_send": true}).want(200)
	if got := identities(); len(got) != 2 || got[1] != "support@northquay.co" {
		t.Fatalf("identities after: %v", got)
	}
	changes := owner.call("Identity/changes", map[string]any{"accountId": w.ownerBox.String(), "sinceState": state})
	if len(changes["created"].([]any)) != 1 {
		t.Fatalf("identity changes: %v", changes)
	}
	var res struct {
		JobID uuid.UUID `json:"job_id"`
	}
	owner.post("/mail/send", send).want(200).decode(&res)
	w.e.waitSent(res.JobID)
	// Ana is not a member.
	w.ana.post("/mail/send", send).wantError(403, "sender_not_allowed")
}
