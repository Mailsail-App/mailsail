//go:build integration

package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/control"
	"github.com/mailsail-app/mailsail/internal/domain"
	"github.com/mailsail-app/mailsail/internal/export"
	"github.com/mailsail-app/mailsail/internal/mail/inbound"
	"github.com/mailsail-app/mailsail/internal/storage"
	"github.com/mailsail-app/mailsail/internal/tenant"
)

// waitExport polls until the export is done or failed.
func (c *client) waitExport(id string) export.Export {
	c.e.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var list []export.Export
		c.get("/admin/exports").want(200).decode(&list)
		for _, x := range list {
			if x.ID.String() == id && (x.Status == "done" || x.Status == "failed") {
				return x
			}
		}
		if time.Now().After(deadline) {
			c.e.t.Fatalf("export %s not finished: %+v", id, list)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// M7 acceptance: a workspace exports all its data: mail as mbox, calendars
// as ics, contacts as vcf, and files.
func TestWorkspaceExport(t *testing.T) {
	w := newJMAPWorld(t)
	e, owner := w.e, w.owner
	e.deliver("From: Bob <bob@example.org>\r\nTo: harriet@northquay.co\r\nSubject: Plans\r\n\r\nHello.\r\nFrom the start, >From here.\r\n", w.address)
	e.deliver("From: Cy <cy@example.org>\r\nTo: harriet@northquay.co\r\nSubject: Second\r\n\r\nAgain.\r\n", w.address)
	cal := w.defaultCalendar()
	owner.post("/calendars/"+cal+"/events", map[string]any{"summary": "Board meeting", "start": "2026-03-03T09:00:00Z", "end": "2026-03-03T10:00:00Z"}).want(200)
	var books []struct {
		ID string `json:"id"`
	}
	owner.get("/addressbooks").want(200).decode(&books)
	owner.post("/addressbooks/"+books[0].ID+"/contacts", map[string]any{"full_name": "Zoe Contact"}).want(200)
	var docs struct{ ID string }
	owner.post("/drive/folders", map[string]any{"name": "Docs"}).want(200).decode(&docs)
	big := bytes.Repeat([]byte("0123456789abcdef"), 600_000) // two parts
	owner.uploadFile(ptrUUID(docs.ID), "big.bin", big)
	gone := owner.uploadFile(nil, "gone.txt", []byte("trashed"))
	owner.do("DELETE", "/drive/items/"+gone.ID.String(), nil).want(204)

	// Members cannot export; admins can, even while read-only.
	ana, _ := e.member(owner, "ana@northquay.co", "member")
	ana.post("/admin/exports", nil).wantError(403, "forbidden")
	if _, err := e.store.Pool().Exec(context.Background(), `UPDATE tenants SET status = 'read_only'`); err != nil {
		t.Fatal(err)
	}
	var x export.Export
	owner.post("/admin/exports", nil).want(200).decode(&x)
	done := owner.waitExport(x.ID.String())
	if done.Status != "done" || done.ExpiresAt == nil || done.Size == 0 {
		t.Fatalf("%+v", done)
	}
	res := owner.get("/admin/exports/" + x.ID.String() + "/download").want(200)
	if res.Header.Get("Content-Type") != "application/zip" || !strings.Contains(res.Header.Get("Content-Disposition"), "attachment") {
		t.Errorf("%v", res.Header)
	}
	z, err := zip.NewReader(bytes.NewReader(res.Body), int64(len(res.Body)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range z.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = string(b)
	}
	inbox := files["mail/harriet@northquay.co/Inbox.mbox"]
	if strings.Count(inbox, "\nFrom ") != 1 || !strings.HasPrefix(inbox, "From bob@example.org ") ||
		!strings.Contains(inbox, "\n>From the start, >From here.\n") || !strings.Contains(inbox, "Subject: Second") || strings.Contains(inbox, "\r") {
		t.Errorf("inbox mbox:\n%s", inbox)
	}
	if _, ok := files["mail/harriet@northquay.co/Sent.mbox"]; !ok {
		t.Errorf("empty folders are exported too: %v", keys(files))
	}
	var ics, vcf string
	for name, body := range files {
		switch {
		case strings.HasPrefix(name, "calendars/owner@northquay.co/") && strings.HasSuffix(name, ".ics"):
			ics += body
		case strings.HasPrefix(name, "contacts/owner@northquay.co/") && strings.HasSuffix(name, ".vcf"):
			vcf += body
		}
	}
	if !strings.Contains(ics, "SUMMARY:Board meeting") || strings.Count(ics, "BEGIN:VCALENDAR") != 1 {
		t.Errorf("ics: %s", ics)
	}
	if !strings.Contains(vcf, "FN:Zoe Contact") {
		t.Errorf("vcf: %s", vcf)
	}
	if !bytes.Equal([]byte(files["files/owner@northquay.co/Docs/big.bin"]), big) {
		t.Errorf("file content differs (%d bytes)", len(files["files/owner@northquay.co/Docs/big.bin"]))
	}
	if _, ok := files["files/owner@northquay.co/gone.txt"]; ok {
		t.Error("the trash is exported")
	}
	var manifest struct {
		Counts export.Counts `json:"counts"`
	}
	if err := json.Unmarshal([]byte(files["manifest.json"]), &manifest); err != nil || manifest.Counts.Messages != 2 ||
		manifest.Counts.Files != 1 || manifest.Counts.Contacts != 1 || manifest.Counts.Events < 1 {
		t.Errorf("manifest %s %v", files["manifest.json"], err)
	}

	// Another workspace cannot reach it; expired exports are removed.
	rival, _ := e.otherTenant("Rival", "boss@rival.example")
	rival.get("/admin/exports/" + x.ID.String() + "/download").want(404)
	e.advance(export.KeepFor + time.Hour)
	owner.get("/admin/exports/" + x.ID.String() + "/download").want(404)
	if n, err := e.exports.Cleanup(context.Background()); err != nil || n != 1 {
		t.Fatalf("cleanup %d %v", n, err)
	}
	if _, err := e.blobs.Stat(context.Background(), export.Key(tenantIDOf(t, e, "owner@northquay.co"), done.ID)); err == nil {
		t.Error("export object kept")
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// Admins rename the workspace; names need not be unique.
func TestWorkspaceRename(t *testing.T) {
	e := newEnv(t)
	e.tenants.SetBlockedWords([]string{"Mailsail", "pay-pal"})
	e.provision("acme", "ana")
	e.provision("other", "olga")
	ana := e.client()
	ana.login("ana@acme.hosted.test", testPassword).want(200)
	admin, _ := e.member(ana, "ben@acme.hosted.test", "admin")
	member, _ := e.member(ana, "cy@acme.hosted.test", "member")
	put := func(c *client, name string) *response {
		return c.do("PUT", "/admin/workspace/name", map[string]any{"name": name})
	}

	put(member, "Acme Inc").want(403)
	put(ana, "  ").wantError(400, "invalid_workspace_name")
	put(ana, strings.Repeat("名", 101)).wantError(400, "invalid_workspace_name")
	put(ana, "Mail-Sail Support").wantError(400, "workspace_name_blocked")
	put(ana, "PayPa1 Help").wantError(400, "workspace_name_blocked")
	put(ana, "Acme other").want(200)

	var ws tenant.Workspace
	put(admin, "  Acme   公司 ").want(200).decode(&ws)
	if ws.Name != "Acme 公司" {
		t.Fatalf("name %q", ws.Name)
	}
	var s struct {
		Workspace struct{ Name string }
	}
	ana.get("/session").want(200).decode(&s)
	if s.Workspace.Name != "Acme 公司" {
		t.Errorf("session says %q", s.Workspace.Name)
	}
}

// An owner changes the free subdomain: what is on it moves along, the old
// address works until the next change, and nobody else can have either.
func TestWorkspaceAddress(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.tenants.SetHostedDomain("hosted.test")
	e.tenants.SetBlockedWords([]string{"mailsail"})
	e.provision("amce", "ana")
	e.provision("other", "olga")
	ana := e.client()
	ana.login("ana@amce.hosted.test", testPassword).want(200)
	admin, _ := e.member(ana, "ben@amce.hosted.test", "admin")
	put := func(c *client, sub string) *response {
		return c.do("PUT", "/admin/workspace/address", map[string]any{"subdomain": sub})
	}
	resolves := func(addr string) bool {
		t.Helper()
		_, err := e.inbound.Resolve(ctx, addr)
		if err != nil && !errors.Is(err, inbound.ErrUnknownRecipient) {
			t.Fatal(err)
		}
		return err == nil
	}
	opens := func(host string) bool {
		t.Helper()
		_, ok, err := e.tenants.HostWorkspace(ctx, host)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	taken := func(sub string) {
		t.Helper()
		e.ctl("POST", "/tenants", map[string]any{"name": "Late", "subdomain": sub, "trial_ends_at": e.clock().Add(24 * time.Hour),
			"owner": map[string]any{"local_part": "x", "password": testPassword}}).wantError(409, "subdomain_taken")
	}

	put(admin, "acme").wantError(403, "owner_required")
	put(ana, "other").wantError(409, "subdomain_taken")
	put(ana, "www").wantError(400, "invalid_subdomain")
	put(ana, "a--b").wantError(400, "invalid_subdomain")
	put(ana, "mailsail-help").wantError(400, "workspace_name_blocked")
	var addr control.Address
	put(ana, "amce").want(200).decode(&addr) // the one it has
	if addr.Host != "amce.hosted.test" || addr.PreviousHost != "" {
		t.Fatalf("%+v", addr)
	}

	put(ana, " ACME ").want(200).decode(&addr)
	if addr.Host != "acme.hosted.test" || addr.PreviousHost != "amce.hosted.test" {
		t.Fatalf("%+v", addr)
	}
	var ws tenant.Workspace
	ana.get("/admin/workspace").want(200).decode(&ws) // still signed in
	if ws.Address != "acme.hosted.test" || !ws.CanChangeAddress {
		t.Errorf("%+v", ws)
	}
	if who := whoAmI(ana); who != "ana@acme.hosted.test" {
		t.Errorf("signed in as %s", who)
	}
	e.client().login("ben@acme.hosted.test", testPassword).want(200)
	e.client().login("ben@amce.hosted.test", testPassword).want(401)
	for _, a := range []string{"ana@acme.hosted.test", "ana@amce.hosted.test"} {
		if !resolves(a) {
			t.Errorf("no mail for %s", a)
		}
	}
	if !opens("acme.hosted.test") || !opens("amce.hosted.test") {
		t.Error("an address does not open the workspace")
	}
	taken("acme")
	taken("amce")
	olga := e.client()
	olga.login("olga@other.hosted.test", testPassword).want(200)
	put(olga, "amce").wantError(409, "subdomain_taken")

	// The old address is not offered for new mailboxes.
	e.domains.SetHostedDomain("hosted.test")
	var doms []domain.View
	ana.get("/admin/domains").want(200).decode(&doms)
	if len(doms) != 1 || doms[0].Name != "acme.hosted.test" {
		t.Errorf("domains %+v", doms)
	}

	// Invitations to the old address are still Ana's.
	id := tenantIDOf(t, e, "ana@acme.hosted.test")
	var anaID uuid.UUID
	if err := e.store.Pool().QueryRow(ctx, `SELECT id FROM users WHERE email = 'ana@acme.hosted.test'`).Scan(&anaID); err != nil {
		t.Fatal(err)
	}
	if list, err := e.cals.Addresses(ctx, id, anaID); err != nil || !slices.Equal(list, []string{"ana@acme.hosted.test", "ana@amce.hosted.test"}) {
		t.Errorf("addresses %v %v", list, err)
	}
	if list, err := e.cals.UsersForAddress(ctx, id, "ana@amce.hosted.test"); err != nil || len(list) != 1 || list[0].UserID != anaID {
		t.Errorf("users %v %v", list, err)
	}

	// Back to the one before: the two change places.
	put(ana, "amce").want(200)
	if !resolves("ana@acme.hosted.test") || !resolves("ana@amce.hosted.test") || whoAmI(ana) != "ana@amce.hosted.test" {
		t.Error("swapping the addresses lost one")
	}
	// Another one: the one before the last is free again.
	put(ana, "acme-inc").want(200)
	if !resolves("ana@acme-inc.hosted.test") || !resolves("ana@amce.hosted.test") || resolves("ana@acme.hosted.test") || opens("acme.hosted.test") {
		t.Error("wrong addresses after the third change")
	}
	put(olga, "acme").want(200)
	put(ana, "acme-co").wantError(429, "address_change_limit")
}

// M7 acceptance: a workspace deletes itself; it can be restored for 30
// days, then everything in it is purged.
func TestWorkspaceDeletion(t *testing.T) {
	e := newEnv(t)
	p := e.provision("acme", "ana")
	id := p.Tenant.ID.String()
	ana := e.client()
	ana.login("ana@acme.hosted.test", testPassword).want(200)
	ana.uploadFile(nil, "keep.txt", []byte("some content"))
	e.deliver("From: bob@example.org\r\nTo: ana@acme.hosted.test\r\nSubject: Hi\r\n\r\nHi.\r\n", "ana@acme.hosted.test")
	admin, _ := e.member(ana, "ben@acme.hosted.test", "admin")

	admin.post("/admin/workspace/delete", map[string]any{"name": "Acme acme", "password": testPassword}).wantError(403, "owner_required")
	ana.post("/admin/workspace/delete", map[string]any{"name": "Acme", "password": testPassword}).wantError(400, "name_mismatch")
	ana.post("/admin/workspace/delete", map[string]any{"name": "Acme acme", "password": "wrong password here"}).wantError(400, "wrong_password")
	var del tenant.Deleted
	ana.post("/admin/workspace/delete", map[string]any{"name": "Acme acme", "password": testPassword}).want(200).decode(&del)
	if d := del.PurgeAt.Sub(e.clock()); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Errorf("purge at %v", del.PurgeAt)
	}

	// Signed out, cannot sign in, and mail is refused.
	ana.get("/drive/items").want(401)
	admin.get("/drive/items").want(401)
	e.client().login("ana@acme.hosted.test", testPassword).want(401)
	if _, err := e.inbound.Resolve(context.Background(), "ana@acme.hosted.test"); !errors.Is(err, inbound.ErrUnknownRecipient) {
		t.Errorf("mail still accepted: %v", err)
	}
	var tn control.Tenant
	e.ctl("GET", "/tenants/"+id, nil).want(200).decode(&tn)
	if tn.Status != "deleted" || tn.PurgeAt == nil {
		t.Fatalf("%+v", tn)
	}
	e.ctl("PUT", "/tenants/"+id+"/status", map[string]any{"status": "active"}).wantError(409, "tenant_deleted")

	// Restored by the operator within 30 days, everything is back.
	tn = control.Tenant{}
	e.ctl("POST", "/tenants/"+id+"/restore", nil).want(200).decode(&tn)
	if tn.Status != "active" || tn.DeletedAt != nil {
		t.Fatalf("%+v", tn)
	}
	ana.login("ana@acme.hosted.test", testPassword).want(200)
	if l := ana.listDrive(""); names(l.Items) != "keep.txt" {
		t.Errorf("%s", names(l.Items))
	}
	e.ctl("POST", "/tenants/"+id+"/restore", nil).wantError(409, "not_deleted")

	// Deleted again (by the operator this time) and left: purged after 30 days.
	ctx := context.Background()
	rows, _ := e.store.Pool().Query(ctx, `SELECT storage_key FROM blobs WHERE tenant_id = $1 UNION ALL SELECT storage_key FROM drive_file_parts WHERE tenant_id = $1`, id)
	var objects []string
	for rows.Next() {
		var k string
		_ = rows.Scan(&k)
		objects = append(objects, k)
	}
	if len(objects) < 2 {
		t.Fatalf("objects %v", objects)
	}
	e.ctl("DELETE", "/tenants/"+id, nil).want(200)
	e.advance(29 * 24 * time.Hour)
	if n, err := e.control.Purge(ctx); err != nil || n != 0 {
		t.Fatalf("%d %v", n, err)
	}
	e.advance(2 * 24 * time.Hour)
	if n, err := e.control.Purge(ctx); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	var left int
	_ = e.store.Pool().QueryRow(ctx, `SELECT (SELECT count(*) FROM tenants WHERE id = $1) + (SELECT count(*) FROM users WHERE tenant_id = $1)
		+ (SELECT count(*) FROM messages WHERE tenant_id = $1) + (SELECT count(*) FROM drive_items WHERE tenant_id = $1)`, id).Scan(&left)
	if left != 0 {
		t.Errorf("%d rows left", left)
	}
	for _, k := range objects {
		if _, err := e.blobs.Stat(ctx, k); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("object %s: %v", k, err)
		}
	}
	e.ctl("GET", "/tenants/"+id, nil).want(404)
	var acts []control.Action
	e.ctl("GET", "/actions?tenant="+id, nil).want(200).decode(&acts)
	if len(acts) == 0 || acts[0].Action != "tenant.purged" && acts[1].Action != "tenant.purged" {
		t.Errorf("purge not logged: %+v", acts[:min(2, len(acts))])
	}
	// The subdomain is free again.
	e.provision("acme", "ana")
}

func ptrUUID(s string) *uuid.UUID {
	id := uuid.MustParse(s)
	return &id
}

func tenantIDOf(t *testing.T, e *env, email string) uuid.UUID {
	var id uuid.UUID
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT tenant_id FROM users WHERE email = $1`, email).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
