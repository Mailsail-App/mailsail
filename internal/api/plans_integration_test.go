//go:build integration

package api

import (
	"context"
	"testing"
)

// M7 acceptance: a read-only workspace (unpaid for too long) can be read
// and exported, and nothing in it can be changed, by any protocol.
func TestReadOnlyWorkspace(t *testing.T) {
	w := newJMAPWorld(t)
	e, owner := w.e, w.owner
	owner.post("/drive/folders", map[string]any{"name": "Before"}).want(200)
	dav := e.davFor(owner, "owner@northquay.co", "test")
	if _, err := e.store.Pool().Exec(context.Background(), `UPDATE tenants SET status = 'read_only'`); err != nil {
		t.Fatal(err)
	}

	var s sessionView
	owner.get("/session").want(200).decode(&s)
	if s.Workspace == nil || !s.Workspace.ReadOnly {
		t.Fatalf("%+v", s.Workspace)
	}
	if l := owner.listDrive(""); names(l.Items) != "Before" {
		t.Errorf("%s", names(l.Items))
	}
	owner.post("/drive/folders", map[string]any{"name": "After"}).wantError(403, "workspace_read_only")
	owner.post("/admin/members", map[string]any{"email": "new@northquay.co", "password": "a long enough password"}).wantError(403, "workspace_read_only")
	owner.post("/mail/send", map[string]any{"from": w.address, "to": []string{"x@example.org"}, "subject": "hi", "text": "hi"}).
		wantError(403, "workspace_read_only")
	// The caller's own account security still works.
	owner.post("/account/app-passwords", map[string]string{"name": "phone"}).want(200)

	// JMAP: the account says it is read-only and refuses changes.
	session := owner.get("!/.well-known/jmap").want(200)
	var js struct {
		Accounts map[string]struct {
			IsReadOnly bool `json:"isReadOnly"`
		} `json:"accounts"`
	}
	session.decode(&js)
	if !js.Accounts[w.account].IsReadOnly {
		t.Errorf("%+v", js.Accounts)
	}
	if typ := owner.callErr("Mailbox/set", map[string]any{"accountId": w.account, "create": map[string]any{"a": map[string]any{"name": "New"}}}); typ != "accountReadOnly" {
		t.Errorf("%s", typ)
	}

	// CalDAV and CardDAV: reads work, writes are refused.
	dav.do("PROPFIND", "/dav/", map[string]string{"Depth": "0"}, "").want(207)
	dav.do("PUT", "/dav/calendars/"+dav.id.String()+"/default/x.ics", nil, "BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n").want(403)

	// Back to active, everything works again.
	if _, err := e.store.Pool().Exec(context.Background(), `UPDATE tenants SET status = 'active'`); err != nil {
		t.Fatal(err)
	}
	owner.post("/drive/folders", map[string]any{"name": "After"}).want(200)
}

// The plan's number of users is enforced when members are added.
func TestUserLimit(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	if _, err := e.store.Pool().Exec(context.Background(), `UPDATE tenants SET quota_users = 2`); err != nil {
		t.Fatal(err)
	}
	e.member(owner, "ana@northquay.co", "member")
	owner.post("/admin/members", map[string]any{"email": "ben@northquay.co", "password": "a long enough password"}).
		wantError(403, "user_limit_reached")
}
