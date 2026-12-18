//go:build integration

package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/backup"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/export"
	"github.com/mailsail-app/mailsail/internal/storage"
	"github.com/mailsail-app/mailsail/internal/testutil"
)

var testMasterKey = bytes.Repeat([]byte{3}, 32)

// exportFiles exports the workspace and returns the zip's entries.
func (c *client) exportFiles() map[string]string {
	c.e.t.Helper()
	var x export.Export
	c.post("/admin/exports", nil).want(200).decode(&x)
	c.waitExport(x.ID.String())
	res := c.get("/admin/exports/" + x.ID.String() + "/download").want(200)
	z, err := zip.NewReader(bytes.NewReader(res.Body), int64(len(res.Body)))
	if err != nil {
		c.e.t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range z.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		out[f.Name] = string(b)
	}
	return out
}

// emptyInstance is a migrated database with nothing in it, and an empty
// blob directory.
func emptyInstance(t *testing.T) (string, string) {
	url := testutil.NewDatabase(t)
	pool, err := db.Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.Migrate(context.Background(), pool); err != nil {
		t.Fatal(err)
	}
	return url, t.TempDir()
}

func restoreInto(t *testing.T, url, dir string, archive []byte, opt backup.RestoreOptions) (backup.Summary, error) {
	pool, err := db.Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	blobs, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	if opt.MasterKey == nil {
		opt.MasterKey = testMasterKey
	}
	_, sum, err := backup.Restore(context.Background(), pool, blobs, bytes.NewReader(archive), opt)
	return sum, err
}

// Reliability acceptance: the built-in backup restored into a new
// instance gives back mail, calendars, contacts and files intact (an
// automated restore drill).
func TestBackupRestoreDrill(t *testing.T) {
	w := newJMAPWorld(t)
	e, owner := w.e, w.owner
	e.deliver("From: Bob <bob@example.org>\r\nTo: harriet@northquay.co\r\nSubject: Plans\r\n\r\nThe harbour plans.\r\n", w.address)
	cal := w.defaultCalendar()
	owner.post("/calendars/"+cal+"/events", map[string]any{"summary": "Board meeting", "start": "2026-03-03T09:00:00Z", "end": "2026-03-03T10:00:00Z"}).want(200)
	var books []struct {
		ID string `json:"id"`
	}
	owner.get("/addressbooks").want(200).decode(&books)
	owner.post("/addressbooks/"+books[0].ID+"/contacts", map[string]any{"full_name": "Zoe Contact"}).want(200)
	var docs struct{ ID string }
	owner.post("/drive/folders", map[string]any{"name": "Docs"}).want(200).decode(&docs)
	owner.uploadFile(ptrUUID(docs.ID), "big.bin", bytes.Repeat([]byte("0123456789abcdef"), 600_000))
	before := owner.exportFiles()
	validity := func(pool interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}) map[string]int64 {
		out := map[string]int64{}
		var raw []byte
		if err := pool.QueryRow(context.Background(), `SELECT coalesce(jsonb_object_agg(folder_id, uidvalidity), '{}') FROM imap_folder_uids`).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	validBefore := validity(e.store.Pool())

	var archive bytes.Buffer
	sum, err := backup.Write(context.Background(), e.store.Pool(), e.blobs, &archive, backup.Options{Version: "test", MasterKey: testMasterKey, TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Tables < 30 || sum.Objects < 4 || sum.Rows < 20 {
		t.Errorf("%+v", sum)
	}
	h, err := backup.ReadHeader(bytes.NewReader(archive.Bytes()))
	if err != nil || h.Schema == 0 || !h.ObjectsInside || h.KeyCheck != backup.KeyCheck(testMasterKey) {
		t.Fatalf("%+v %v", h, err)
	}

	// Restored into a new instance, everyone signs in as before and the
	// workspace's data comes out the same.
	url, dir := emptyInstance(t)
	got, err := restoreInto(t, url, dir, archive.Bytes(), backup.RestoreOptions{})
	if err != nil || got.Rows != sum.Rows || got.Objects != sum.Objects {
		t.Fatalf("%+v %+v %v", got, sum, err)
	}
	b := newEnvOn(t, url, dir)
	b.checkCounts()
	// IMAP clients start over: every folder has a new UIDVALIDITY.
	validAfter := validity(b.store.Pool())
	if len(validAfter) != len(validBefore) || len(validAfter) == 0 {
		t.Errorf("%d folders with IMAP counters after, %d before", len(validAfter), len(validBefore))
	}
	for f, v := range validBefore {
		if validAfter[f] <= v {
			t.Errorf("folder %s: UIDVALIDITY %d after the restore, %d before", f, validAfter[f], v)
		}
	}
	owner2 := b.client()
	owner2.login("owner@northquay.co", testPassword).want(200)
	after := owner2.exportFiles()
	for name, body := range before {
		if name == "manifest.json" {
			continue
		}
		if after[name] != body {
			t.Errorf("%s differs after the restore (%d → %d bytes)", name, len(body), len(after[name]))
		}
	}
	if len(after) != len(before) {
		t.Errorf("%d entries before, %d after", len(before), len(after))
	}
	// The restored instance keeps working: mail arrives, secrets open
	// (the relay's), and new rows take new ids.
	b.deliver("From: Cy <cy@example.org>\r\nTo: harriet@northquay.co\r\nSubject: After\r\n\r\nStill here.\r\n", w.address)
	var uids string
	if err := b.store.Pool().QueryRow(context.Background(), `SELECT string_agg(m.uid::text, ',' ORDER BY m.uid) FROM messages m
		JOIN folders f ON f.id = m.folder_id WHERE f.role = 'inbox'`).Scan(&uids); err != nil || uids != "1,2" {
		t.Errorf("inbox UIDs after the restore: %q %v", uids, err)
	}
	owner2.post("/mail/send", map[string]any{"from": w.address, "to": []string{"someone@example.org"}, "subject": "Out", "text": "Hi"}).want(200)
	owner2.post("/admin/exports", nil).want(200)

	// Refusals: a database with workspaces, another master key, a damaged
	// or foreign archive, a newer schema.
	if _, err := restoreInto(t, url, dir, archive.Bytes(), backup.RestoreOptions{}); !errors.Is(err, backup.ErrNotEmpty) {
		t.Errorf("restored over data: %v", err)
	}
	url2, dir2 := emptyInstance(t)
	if _, err := restoreInto(t, url2, dir2, archive.Bytes(), backup.RestoreOptions{MasterKey: bytes.Repeat([]byte{9}, 32)}); !errors.Is(err, backup.ErrOtherKey) {
		t.Errorf("other key: %v", err)
	}
	if _, err := restoreInto(t, url2, dir2, []byte("not a backup"), backup.RestoreOptions{}); !errors.Is(err, backup.ErrNotABackup) {
		t.Errorf("garbage: %v", err)
	}
	cut := archive.Bytes()[:archive.Len()/2]
	if _, err := restoreInto(t, url2, dir2, cut, backup.RestoreOptions{}); err == nil {
		t.Error("a cut archive restored")
	}
	var tenants int
	pool2, _ := db.Open(context.Background(), url2)
	defer pool2.Close()
	_ = pool2.QueryRow(context.Background(), `SELECT count(*) FROM tenants`).Scan(&tenants)
	if tenants != 0 {
		t.Errorf("a failed restore left %d workspaces", tenants)
	}
	if _, err := pool2.Exec(context.Background(), `INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, true)`); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreInto(t, url2, dir2, archive.Bytes(), backup.RestoreOptions{}); !errors.Is(err, backup.ErrSchema) {
		t.Errorf("newer schema: %v", err)
	}
	// --force replaces what is there.
	if _, err := restoreInto(t, url, dir, archive.Bytes(), backup.RestoreOptions{Force: true}); err != nil {
		t.Errorf("force: %v", err)
	}
}

// With storage backed up on its own, the archive lists the objects and
// the restore checks they are all there.
func TestBackupWithoutObjects(t *testing.T) {
	w := newJMAPWorld(t)
	e, owner := w.e, w.owner
	e.deliver("From: bob@example.org\r\nTo: harriet@northquay.co\r\nSubject: Plans\r\n\r\nHi.\r\n", w.address)
	owner.uploadFile(nil, "note.txt", []byte("a note"))
	var archive bytes.Buffer
	sum, err := backup.Write(context.Background(), e.store.Pool(), e.blobs, &archive, backup.Options{MasterKey: testMasterKey, NoObjects: true, TempDir: t.TempDir()})
	if err != nil || sum.Objects < 2 || sum.Bytes != 0 {
		t.Fatalf("%+v %v", sum, err)
	}
	url, dir := emptyInstance(t)
	if _, err := restoreInto(t, url, dir, archive.Bytes(), backup.RestoreOptions{}); !errors.Is(err, backup.ErrMissingObject) {
		t.Fatalf("restored without the objects: %v", err)
	}
	// The objects copied by other means: the restore goes through.
	if err := copyDir(e.blobDir, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreInto(t, url, dir, archive.Bytes(), backup.RestoreOptions{}); err != nil {
		t.Fatal(err)
	}
	b := newEnvOn(t, url, dir)
	c := b.client()
	c.login("owner@northquay.co", testPassword).want(200)
	if l := c.listDrive(""); names(l.Items) != "note.txt" {
		t.Errorf("%s", names(l.Items))
	}
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o700)
		}
		if strings.HasPrefix(d.Name(), ".tmp") {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o600)
	})
}
