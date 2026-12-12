//go:build integration

package api

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/backup"
)

// waitBackup polls the list until the backup has finished.
func (c *client) waitBackup(id string) backup.Backup {
	c.e.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		for _, b := range c.backups() {
			if b.ID.String() == id && (b.Status == "done" || b.Status == "failed") {
				return b
			}
		}
		if time.Now().After(deadline) {
			c.e.t.Fatalf("backup %s not finished", id)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (c *client) backups() []backup.Backup {
	c.e.t.Helper()
	var list []backup.Backup
	c.get("/admin/backups").want(200).decode(&list)
	return list
}

func (c *client) makeBackup() backup.Backup {
	c.e.t.Helper()
	var b backup.Backup
	c.post("/admin/backups", nil).want(200).decode(&b)
	if b.Status != "queued" || b.Origin != "manual" {
		c.e.t.Fatalf("%+v", b)
	}
	return c.waitBackup(b.ID.String())
}

func (e *env) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.store.Pool().QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// The owner of a self-hosted install backs it up from the admin pages,
// downloads and uploads archives, and restores one: everything goes back
// to the moment of the backup, and the list of backups survives.
func TestBackupAdminRoundTrip(t *testing.T) {
	w := newJMAPWorld(t)
	e, owner := w.e, w.owner
	e.deliver("From: Bob <bob@example.org>\r\nTo: harriet@northquay.co\r\nSubject: Plans\r\n\r\nThe harbour plans.\r\n", w.address)
	owner.uploadFile(nil, "before.txt", []byte("kept"))

	// Only the owner: another admin and members are turned away.
	admin, _ := e.member(owner, "ada@northquay.co", "admin")
	admin.get("/admin/backups").wantError(403, "owner_only")
	admin.post("/admin/backups", nil).wantError(403, "owner_only")
	user, _ := e.member(owner, "ulla@northquay.co", "member")
	user.get("/admin/backups").want(403)

	b := owner.makeBackup()
	if b.Status != "done" || b.Size == 0 || !b.Restorable || b.Problem != "" || b.TakenAt == nil || b.RequestedBy != "owner@northquay.co" {
		t.Fatalf("%+v", b)
	}
	res := owner.get("/admin/backups/" + b.ID.String() + "/download").want(200)
	if int64(len(res.Body)) != b.Size || res.Header.Get("Content-Type") != "application/gzip" {
		t.Fatalf("%d bytes, %s", len(res.Body), res.Header.Get("Content-Type"))
	}
	h, err := backup.ReadHeader(bytes.NewReader(res.Body))
	if err != nil || !h.ObjectsInside || h.KeyCheck != backup.KeyCheck(testMasterKey) {
		t.Fatalf("%+v %v", h, err)
	}
	for _, tab := range h.Tables {
		if tab == "backups" || tab == "backup_settings" || tab == "backup_restores" {
			t.Errorf("the archive holds %s", tab)
		}
	}

	// An archive uploaded is listed and can be restored; anything else is
	// refused.
	var up backup.Backup
	owner.do("PUT", "/admin/backups/upload", res.Body).want(200).decode(&up)
	if up.Origin != "uploaded" || up.Status != "done" || !up.Restorable || up.Size != b.Size {
		t.Fatalf("%+v", up)
	}
	owner.do("PUT", "/admin/backups/upload", []byte("not a backup")).wantError(400, "not_a_backup")

	// Things change after the backup.
	e.deliver("From: Cy <cy@example.org>\r\nTo: harriet@northquay.co\r\nSubject: After\r\n\r\nLater.\r\n", w.address)
	owner.uploadFile(nil, "after.txt", []byte("gone"))
	owner.post("/admin/members", map[string]string{"email": "late@northquay.co", "role": "member", "password": testPassword}).want(200)
	if e.count(`SELECT count(*) FROM messages WHERE subject = 'After'`) != 1 {
		t.Fatal("no new message")
	}

	// The restore wants the workspace's name typed out.
	owner.post("/admin/backups/"+up.ID.String()+"/restore", map[string]string{"confirm": "north quay"}).wantError(400, "confirmation_mismatch")
	admin.post("/admin/backups/"+up.ID.String()+"/restore", map[string]string{"confirm": "North Quay"}).wantError(403, "owner_only")
	var run backup.RestoreRun
	owner.post("/admin/backups/"+up.ID.String()+"/restore", map[string]string{"confirm": "North Quay"}).want(200).decode(&run)
	if run.Status != "running" || run.BackupID != up.ID {
		t.Fatalf("%+v", run)
	}
	e.backups.WaitRestore()
	var st backup.RestoreState
	owner.get("/admin/backups/restore").want(200).decode(&st)
	if st.Last == nil || st.Last.Status != "done" || st.Last.Error != "" || st.Last.FinishedAt == nil {
		t.Fatalf("%+v", st.Last)
	}

	// Back to the moment of the backup.
	if n := e.count(`SELECT count(*) FROM messages WHERE subject = 'After'`); n != 0 {
		t.Errorf("%d messages from after the backup", n)
	}
	if n := e.count(`SELECT count(*) FROM messages WHERE subject = 'Plans'`); n != 1 {
		t.Errorf("%d messages from before", n)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE email = 'late@northquay.co'`); n != 0 {
		t.Errorf("the later user is still there")
	}
	if l := owner.listDrive(""); names(l.Items) != "before.txt" {
		t.Errorf("drive: %s", names(l.Items))
	}
	e.checkCounts()
	// The list of backups is the install's, not the backup's: it is kept.
	if list := owner.backups(); len(list) != 2 {
		t.Errorf("%d backups after the restore", len(list))
	}
	// The install keeps working: mail arrives, and the next backup is made.
	e.deliver("From: Dee <dee@example.org>\r\nTo: harriet@northquay.co\r\nSubject: Again\r\n\r\nHi.\r\n", w.address)
	if n := e.count(`SELECT count(*) FROM messages WHERE subject = 'Again'`); n != 1 {
		t.Errorf("%d new messages after the restore", n)
	}
	if again := owner.makeBackup(); again.Status != "done" {
		t.Errorf("%+v", again)
	}

	// Deleting removes the archive.
	owner.do("DELETE", "/admin/backups/"+b.ID.String(), nil).want(204)
	owner.get("/admin/backups/" + b.ID.String() + "/download").want(404)
	if _, err := e.blobs.Stat(context.Background(), backup.ObjectKey(b.ID)); err == nil {
		t.Error("the deleted backup's archive is still stored")
	}
	if list := owner.backups(); len(list) != 2 {
		t.Errorf("%d backups after deleting one", len(list))
	}
}

// Scheduled backups start when due and only the newest N are kept;
// backups made by hand are never pruned.
func TestBackupScheduleRetention(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	ctx := context.Background()

	var st backup.Settings
	owner.get("/admin/backups/settings").want(200).decode(&st)
	if st.Schedule != "off" || st.Keep != 7 || st.NextRun != nil {
		t.Fatalf("%+v", st)
	}
	owner.do("PUT", "/admin/backups/settings", map[string]any{"schedule": "hourly", "keep": 2}).wantError(400, "invalid_schedule")
	owner.do("PUT", "/admin/backups/settings", map[string]any{"schedule": "daily", "keep": 0}).wantError(400, "invalid_keep")
	manual := owner.makeBackup()

	// Off: nothing starts.
	if err := e.backups.RunSchedule(ctx); err != nil {
		t.Fatal(err)
	}
	if len(owner.backups()) != 1 {
		t.Fatal("a backup started with the schedule off")
	}
	owner.do("PUT", "/admin/backups/settings", map[string]any{"schedule": "daily", "keep": 2}).want(200).decode(&st)
	if st.Schedule != "daily" || st.Keep != 2 || st.NextRun == nil {
		t.Fatalf("%+v", st)
	}

	var scheduled []string
	for day := 0; day < 4; day++ {
		if err := e.backups.RunSchedule(ctx); err != nil {
			t.Fatal(err)
		}
		// Not due again within the day.
		if err := e.backups.RunSchedule(ctx); err != nil {
			t.Fatal(err)
		}
		var newest *backup.Backup
		for _, b := range owner.backups() {
			if b.Origin == "scheduled" {
				newest = &b
				break
			}
		}
		if newest == nil {
			t.Fatalf("day %d: no scheduled backup", day)
		}
		scheduled = append(scheduled, newest.ID.String())
		if got := owner.waitBackup(newest.ID.String()); got.Status != "done" {
			t.Fatalf("%+v", got)
		}
		e.advance(24 * time.Hour)
	}
	if len(scheduled) != 4 || scheduled[0] == scheduled[1] {
		t.Fatalf("%v", scheduled)
	}
	var kept []string
	sawManual := false
	for _, b := range owner.backups() {
		switch {
		case b.ID == manual.ID:
			sawManual = true
		case b.Origin == "scheduled":
			kept = append(kept, b.ID.String())
		}
	}
	if !sawManual || len(kept) != 2 || kept[0] != scheduled[3] || kept[1] != scheduled[2] {
		t.Fatalf("manual %v, kept %v of %v", sawManual, kept, scheduled)
	}
	for _, id := range scheduled[:2] {
		if n := e.count(`SELECT count(*) FROM backups WHERE id = $1`, id); n != 0 {
			t.Errorf("pruned backup %s still listed", id)
		}
	}

	// Keeping fewer prunes at once.
	owner.do("PUT", "/admin/backups/settings", map[string]any{"schedule": "weekly", "keep": 1}).want(200)
	n := 0
	for _, b := range owner.backups() {
		if b.Origin == "scheduled" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d scheduled backups kept, want 1", n)
	}
}

// On a hosted (multi-tenant) install the whole-install backup does not
// exist for workspace admins; they export their workspace instead.
func TestBackupRefusedWhenHosted(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	e.tenants.SetHosted()
	for _, r := range []struct{ method, path string }{
		{"GET", "/admin/backups"}, {"POST", "/admin/backups"}, {"PUT", "/admin/backups/upload"},
		{"GET", "/admin/backups/settings"}, {"PUT", "/admin/backups/settings"}, {"GET", "/admin/backups/restore"},
		{"GET", "/admin/backups/0193b0a4-0000-7000-8000-000000000000/download"},
		{"DELETE", "/admin/backups/0193b0a4-0000-7000-8000-000000000000"},
		{"POST", "/admin/backups/0193b0a4-0000-7000-8000-000000000000/restore"},
	} {
		if res := owner.do(r.method, r.path, map[string]any{"confirm": "North Quay"}); res.Status != 404 {
			t.Errorf("%s %s: %d %s", r.method, r.path, res.Status, res.Body)
		}
	}
	if n := e.count(`SELECT count(*) FROM backups`); n != 0 {
		t.Errorf("%d backups on a hosted install", n)
	}
	// The workspace export is what a hosted admin gets.
	owner.post("/admin/exports", nil).want(200)
}
