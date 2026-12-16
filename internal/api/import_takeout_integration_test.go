//go:build integration

package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/mail/importer"
)

// zipEntry is one file of a test archive; a name ending in / is a folder.
type zipEntry struct {
	name  string
	data  []byte
	store bool // not compressed
}

func makeZip(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, e := range entries {
		method := zip.Deflate
		if e.store {
			method = zip.Store
		}
		w, err := z.CreateHeader(&zip.FileHeader{Name: e.name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type uploadFile struct {
	name string
	data []byte
}

// uploadImport sends files as one upload, starts it and waits for it.
func (w *jmapWorld) uploadImport(files ...uploadFile) importer.Import {
	w.e.t.Helper()
	var all []byte
	var list []map[string]any
	for _, f := range files {
		all = append(all, f.data...)
		list = append(list, map[string]any{"name": f.name, "size": len(f.data)})
	}
	body := map[string]any{"mailbox_id": w.account, "filename": files[0].name, "size": len(all)}
	if len(files) > 1 {
		body["files"] = list
	}
	var imp importer.Import
	w.owner.post("/mail/imports/mbox", body).want(200).decode(&imp)
	id := imp.ID.String()
	for n := 0; n*importer.PartSize < len(all); n++ {
		w.owner.do("PUT", fmt.Sprintf("/mail/imports/%s/parts/%d", id, n), all[n*importer.PartSize:min((n+1)*importer.PartSize, len(all))]).want(200)
	}
	w.owner.post("/mail/imports/"+id+"/start", nil).want(200)
	return w.owner.waitImport(id)
}

func plainMessage(from, msgID, subject string) string {
	return "From: " + from + "\r\nTo: someone@example.org\r\nSubject: " + subject + "\r\nMessage-ID: <" + msgID + ">\r\n" +
		"Date: Tue, 04 Mar 2025 10:00:00 +0000\r\n\r\nHello\r\n"
}

const workICS = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Google Inc//Google Calendar 70.9054//EN\r\nX-WR-CALNAME:Work\\, shared\r\n" +
	"BEGIN:VEVENT\r\nUID:w1@google.com\r\nDTSTAMP:20250101T000000Z\r\nDTSTART:20250310T090000Z\r\nDTEND:20250310T100000Z\r\nSUMMARY:Standup\r\nEND:VEVENT\r\n" +
	"BEGIN:VEVENT\r\nUID:w2@google.com\r\nDTSTAMP:20250101T000000Z\r\nDTSTART:20250311T090000Z\r\nDTEND:20250311T100000Z\r\nSUMMARY:Review\r\nEND:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

const personalICS = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\n" +
	"BEGIN:VEVENT\r\nUID:p1@google.com\r\nDTSTAMP:20250101T000000Z\r\nDTSTART;VALUE=DATE:20250401\r\nDTEND;VALUE=DATE:20250402\r\nSUMMARY:Birthday\r\nEND:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

const contactsVCF = "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:c1\r\nFN:Ada Lovelace\r\nEMAIL:ada@example.org\r\nEND:VCARD\r\n" +
	"BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Bob Builder\r\nEMAIL;TYPE=INTERNET:bob@example.org\r\nEND:VCARD\r\n" +
	"BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Carol No Mail\r\nTEL:+15550100\r\nEND:VCARD\r\n"

func TestImportTakeoutArchive(t *testing.T) {
	w := newJMAPWorld(t)
	ctx := context.Background()
	pool := w.e.store.Pool()
	docx := []byte("PK\x03\x04 pretend this is a Word document")
	xlsx := bytes.Repeat([]byte("sheet "), 2000)
	mbox := takeoutMessage("Inbox,Opened", "z1@gmail.example", "Zipped inbox", "hello") +
		takeoutMessage("Sent,Opened", "z2@gmail.example", "Zipped sent", "bye")
	archive := makeZip(t,
		zipEntry{name: "Takeout/archive_browser.html", data: []byte("<html></html>")},
		zipEntry{name: "Takeout/Mail/All mail Including Spam and Trash.mbox", data: []byte(mbox)},
		zipEntry{name: "Takeout/Calendar/Work.ics", data: []byte(workICS)},
		zipEntry{name: "Takeout/Calendar/harriet@northquay.co.ics", data: []byte(personalICS)},
		zipEntry{name: "Takeout/Contacts/My Contacts/My Contacts.vcf", data: []byte(contactsVCF)},
		zipEntry{name: "Takeout/Drive/Report.docx", data: docx, store: true},
		zipEntry{name: "Takeout/Drive/Projects/", data: nil},
		zipEntry{name: "Takeout/Drive/Projects/Empty/", data: nil},
		zipEntry{name: "Takeout/Drive/Projects/Plan.xlsx", data: xlsx},
		// A zip bomb: 60 MB of zeros in a few kilobytes.
		zipEntry{name: "Takeout/Drive/zeros.bin", data: make([]byte, 60<<20)},
		zipEntry{name: "Takeout/Drive/../escape.txt", data: []byte("no")},
	)

	imp := w.uploadImport(uploadFile{"takeout-20250301T000000Z-001.zip", archive})
	want := importer.Counts{
		Events:   importer.Tally{Imported: 3},
		Contacts: importer.Tally{Imported: 3},
		Files:    importer.Tally{Imported: 2, Failed: 1},
	}
	if imp.Status != importer.StatusDone || imp.Imported != 2 || imp.Skipped != 0 || imp.Failed != 0 || imp.Counts != want || imp.Error != "" ||
		imp.BytesDone != int64(len(archive)) {
		t.Fatalf("first import: %+v", imp)
	}
	if p := w.placed("Zipped sent"); p.Role != "sent" {
		t.Errorf("zipped sent: %+v", p)
	}

	// One calendar per file, named as in the file.
	rows, _ := pool.Query(ctx, `
		SELECT c.name, count(o.id) FROM calendars c LEFT JOIN calendar_objects o ON o.calendar_id = c.id
		WHERE c.owner_id = $1 AND NOT c.is_default GROUP BY c.name ORDER BY c.name`, w.ownerID)
	var cals []string
	for rows.Next() {
		var name string
		var n int
		_ = rows.Scan(&name, &n)
		cals = append(cals, fmt.Sprintf("%s=%d", name, n))
	}
	rows.Close()
	slices.Sort(cals)
	if !slices.Equal(cals, []string{"Work, shared=2", "harriet@northquay.co=1"}) {
		t.Errorf("calendars: %v", cals)
	}
	var names []string
	_ = pool.QueryRow(ctx, `SELECT array_agg(c.full_name ORDER BY c.full_name COLLATE "C") FROM contacts c JOIN addressbooks b ON b.id = c.addressbook_id
		WHERE b.owner_id = $1`, w.ownerID).Scan(&names)
	if !slices.Equal(names, []string{"Ada Lovelace", "Bob Builder", "Carol No Mail"}) {
		t.Errorf("contacts: %v", names)
	}
	// The Drive tree, under its own folder.
	drivePaths := func() []string {
		rows, err := pool.Query(ctx, `
			WITH RECURSIVE t AS (
				SELECT id, name::text AS path, kind, size FROM drive_items WHERE owner_id = $1 AND parent_id IS NULL
				UNION ALL SELECT i.id, t.path || '/' || i.name, i.kind, i.size FROM drive_items i JOIN t ON i.parent_id = t.id)
			SELECT path || CASE WHEN kind = 'folder' THEN '/' ELSE ':' || size END FROM t`, w.ownerID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var p string
			_ = rows.Scan(&p)
			out = append(out, p)
		}
		slices.Sort(out)
		return out
	}
	wantTree := []string{
		"Google Drive/",
		"Google Drive/Projects/",
		"Google Drive/Projects/Empty/",
		fmt.Sprintf("Google Drive/Projects/Plan.xlsx:%d", len(xlsx)),
		fmt.Sprintf("Google Drive/Report.docx:%d", len(docx)),
	}
	if got := drivePaths(); !slices.Equal(got, wantTree) {
		t.Errorf("drive: %v", got)
	}
	var planID string
	_ = pool.QueryRow(ctx, `SELECT id FROM drive_items WHERE name = 'Plan.xlsx'`).Scan(&planID)
	if got := w.owner.get("/drive/items/" + planID + "/download").want(200).Body; !bytes.Equal(got, xlsx) {
		t.Errorf("Plan.xlsx has %d bytes", len(got))
	}

	// The same archive again adds nothing. A changed contact without a UID
	// whose address is known is the same person.
	changed := strings.Replace(contactsVCF, "FN:Bob Builder", "FN:Robert Builder", 1)
	again := makeZip(t,
		zipEntry{name: "Takeout/Mail/All mail Including Spam and Trash.mbox", data: []byte(mbox)},
		zipEntry{name: "Takeout/Calendar/Work.ics", data: []byte(workICS)},
		zipEntry{name: "Takeout/Calendar/harriet@northquay.co.ics", data: []byte(personalICS)},
		zipEntry{name: "Takeout/Contacts/My Contacts/My Contacts.vcf", data: []byte(changed)},
		zipEntry{name: "Takeout/Drive/Report.docx", data: docx, store: true},
		zipEntry{name: "Takeout/Drive/Projects/Plan.xlsx", data: xlsx},
	)
	imp = w.uploadImport(uploadFile{"takeout-20250301T000000Z-001.zip", again})
	want = importer.Counts{Events: importer.Tally{Skipped: 3}, Contacts: importer.Tally{Skipped: 3}, Files: importer.Tally{Skipped: 2}}
	if imp.Status != importer.StatusDone || imp.Imported != 0 || imp.Skipped != 2 || imp.Counts != want {
		t.Fatalf("second import: %+v", imp)
	}
	var calendars, contacts int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM calendars WHERE owner_id = $1`, w.ownerID).Scan(&calendars)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM contacts`).Scan(&contacts)
	if calendars != 3 || contacts != 3 {
		t.Errorf("after the second import: %d calendars, %d contacts", calendars, contacts)
	}
	if got := drivePaths(); !slices.Equal(got, wantTree) {
		t.Errorf("drive after the second import: %v", got)
	}

	// Calendars and contacts may also come as files of their own.
	imp = w.uploadImport(uploadFile{"Work.ics", []byte(workICS)}, uploadFile{"contacts.vcf",
		[]byte("BEGIN:VCARD\r\nVERSION:3.0\r\nUID:c9\r\nFN:Dan New\r\nEND:VCARD\r\n")})
	want = importer.Counts{Events: importer.Tally{Skipped: 2}, Contacts: importer.Tally{Imported: 1}}
	if imp.Status != importer.StatusDone || imp.Counts != want {
		t.Fatalf("ics and vcf: %+v", imp)
	}
}

func TestImportEmlFiles(t *testing.T) {
	w := newJMAPWorld(t)
	a := plainMessage("Harriet <harriet@northquay.co>", "e1@x", "Eml sent")
	b := plainMessage("Bob <bob@example.org>", "e2@x", "Eml received")
	c := plainMessage("Carol <carol@example.org>", "e3@x", "Eml zipped")
	noID := "From: Dave <dave@example.org>\r\nSubject: Eml without id\r\n\r\nhi\r\n"
	archive := makeZip(t,
		zipEntry{name: "export/c.eml", data: []byte(c)},
		zipEntry{name: "export/a copy.eml", data: []byte(a)}, // a duplicate of a.eml
		zipEntry{name: "export/readme.txt", data: []byte("ignored")},
		zipEntry{name: "export/broken.eml", data: []byte("\x00\x01 not mail")},
	)
	withFromLine := "From eve@example.org Tue Mar 04 10:00:00 2025\r\n" + plainMessage("Eve <eve@example.org>", "e4@x", "Eml with From line")
	imp := w.uploadImport(uploadFile{"a.eml", []byte(a)}, uploadFile{"b.eml", []byte(b)},
		uploadFile{"no-id.eml", []byte(noID)}, uploadFile{"more.zip", archive}, uploadFile{"eve.eml", []byte(withFromLine)})
	if imp.Status != importer.StatusDone || imp.Imported != 5 || imp.Skipped != 1 || imp.Failed != 1 || len(imp.Files) != 5 {
		t.Fatalf("%+v", imp)
	}
	for subject, role := range map[string]string{"Eml sent": "sent", "Eml received": "inbox", "Eml zipped": "inbox", "Eml without id": "inbox", "Eml with From line": "inbox"} {
		if p := w.placed(subject); p.Role != role || !slices.Equal(p.Keywords, []string{"$seen"}) {
			t.Errorf("%s: %+v", subject, p)
		}
	}
	// Again: everything is a duplicate, by Message-ID or by content.
	imp = w.uploadImport(uploadFile{"b.eml", []byte(b)}, uploadFile{"no-id.eml", []byte(noID)})
	if imp.Status != importer.StatusDone || imp.Imported != 0 || imp.Skipped != 2 {
		t.Fatalf("again: %+v", imp)
	}
	if w.count("Eml without id") != 1 {
		t.Error("message without Message-ID imported twice")
	}

	// The files must add up to the upload.
	w.owner.post("/mail/imports/mbox", map[string]any{"mailbox_id": w.account, "filename": "a.eml", "size": 10,
		"files": []map[string]any{{"name": "a.eml", "size": 4}, {"name": "b.eml", "size": 5}}}).wantError(400, "invalid_files")
	// A file of another kind fails the import with its name.
	imp = w.uploadImport(uploadFile{"photo.jpg", []byte("\xff\xd8\xff\xe0 jpeg")})
	if imp.Status != importer.StatusFailed || !strings.Contains(imp.Error, "photo.jpg") {
		t.Errorf("jpeg: %+v", imp)
	}
}

func TestImportTakeoutQuota(t *testing.T) {
	w := newJMAPWorld(t)
	ctx := context.Background()
	pool := w.e.store.Pool()
	file := func() []byte {
		b := make([]byte, 300<<10)
		_, _ = rand.Read(b)
		return b
	}
	archive := makeZip(t,
		zipEntry{name: "Takeout/Drive/one.bin", data: file(), store: true},
		zipEntry{name: "Takeout/Drive/two.bin", data: file(), store: true},
		zipEntry{name: "Takeout/Drive/three.bin", data: file(), store: true},
		zipEntry{name: "Takeout/Contacts/All/All.vcf", data: []byte(contactsVCF)},
	)
	// Room for one file and a half.
	var used int64
	if err := pool.QueryRow(ctx, `SELECT coalesce(sum(size), 0)::bigint FROM blobs`).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE tenants SET quota_storage_bytes = $1`, used+450<<10); err != nil {
		t.Fatal(err)
	}
	imp := w.uploadImport(uploadFile{"takeout.zip", archive})
	want := importer.Counts{Contacts: importer.Tally{Imported: 3}, Files: importer.Tally{Imported: 1, Failed: 2}}
	if imp.Status != importer.StatusDone || imp.Counts != want || !strings.Contains(imp.Error, "storage is full: 2 Drive files") {
		t.Fatalf("%+v", imp)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM drive_items WHERE kind = 'file'`).Scan(&n)
	if n != 1 {
		t.Errorf("%d files in the drive", n)
	}

	// With room again, importing the archive once more adds the rest.
	if _, err := pool.Exec(ctx, `UPDATE tenants SET quota_storage_bytes = NULL`); err != nil {
		t.Fatal(err)
	}
	imp = w.uploadImport(uploadFile{"takeout.zip", archive})
	want = importer.Counts{Contacts: importer.Tally{Skipped: 3}, Files: importer.Tally{Imported: 2, Skipped: 1}}
	if imp.Status != importer.StatusDone || imp.Counts != want || imp.Error != "" {
		t.Fatalf("with room: %+v", imp)
	}
}

// An archive larger than a part, imported in runs that each stop after
// one message or entry, resumes inside the zipped mbox without copying
// anything twice.
func TestImportTakeoutResumes(t *testing.T) {
	w := newJMAPWorld(t)
	var mbox strings.Builder
	for i := range 6 {
		mbox.WriteString(takeoutMessage("Inbox,Opened", fmt.Sprintf("r%d@gmail.example", i), fmt.Sprintf("Resumed %d", i), "hi"))
	}
	big := make([]byte, 10<<20)
	_, _ = rand.Read(big)
	archive := makeZip(t,
		zipEntry{name: "Takeout/Drive/big.bin", data: big, store: true},
		zipEntry{name: "Takeout/Mail/All mail.mbox", data: []byte(mbox.String())},
		zipEntry{name: "Takeout/Contacts/All/All.vcf", data: []byte(contactsVCF)},
	)
	if len(archive) <= importer.PartSize {
		t.Fatalf("archive of %d bytes fits one part", len(archive))
	}
	w.e.imports.SetRunFor(time.Nanosecond)
	imp := w.uploadImport(uploadFile{"takeout.zip", archive})
	want := importer.Counts{Contacts: importer.Tally{Imported: 3}, Files: importer.Tally{Imported: 1}}
	if imp.Status != importer.StatusDone || imp.Imported != 6 || imp.Skipped != 0 || imp.Counts != want {
		t.Fatalf("%+v", imp)
	}
	for i := range 6 {
		if n := w.count(fmt.Sprintf("Resumed %d", i)); n != 1 {
			t.Errorf("message %d: %d copies", i, n)
		}
	}
	var id string
	_ = w.e.store.Pool().QueryRow(context.Background(), `SELECT id FROM drive_items WHERE name = 'big.bin'`).Scan(&id)
	if got := w.owner.get("/drive/items/" + id + "/download").want(200).Body; !bytes.Equal(got, big) {
		t.Errorf("big.bin: %d bytes back", len(got))
	}
}

// Up to 0.0.22 a line of text starting with "From " cut a message in two.
// Importing the file again puts such messages back together.
func TestImportRepairsCutMessages(t *testing.T) {
	w := newJMAPWorld(t)
	ctx := context.Background()
	const sep = "From x@example.org Tue Mar 04 10:00:00 2025\r\n"
	start := plainMessage("Bob <bob@example.org>", "cut@x", "Cut up")
	piece1, piece2 := "le Cloud <http://example.org>\r\n", "the end\r\n"
	other := "someone else's text\r\n"
	total := func() (n int) {
		t.Helper()
		if err := w.e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM messages WHERE mailbox_id = $1`, w.account).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := total()

	// The pieces as the old import left them, and one of another message.
	imp := w.uploadImport(uploadFile{"old.mbox", []byte(sep + start + "\r\n" + sep + piece1 + "\r\n" + sep + piece2 + "\r\n" + sep + other)})
	if imp.Imported != 4 || total() != before+4 {
		t.Fatalf("old: %+v, %d messages", imp, total()-before)
	}
	if _, err := w.e.store.Pool().Exec(ctx, `
		UPDATE messages SET keywords = '{$flagged}', folder_id = (SELECT id FROM folders WHERE mailbox_id = $1 AND role = 'archive')
		WHERE mailbox_id = $1 AND subject = 'Cut up'`, w.account); err != nil {
		t.Fatal(err)
	}

	full := start + "\r\nFrom Goog=\r\n" + piece1 + "\r\nFrom here to\r\n" + piece2
	mbox := []byte(sep + full)
	imp = w.uploadImport(uploadFile{"again.mbox", mbox})
	if imp.Status != importer.StatusDone || imp.Imported != 1 || imp.Failed != 0 {
		t.Fatalf("again: %+v", imp)
	}
	if n := total() - before; n != 2 { // the whole message and the other text
		t.Errorf("%d messages left", n)
	}
	if p := w.placed("Cut up"); p.Role != "archive" || !slices.Equal(p.Keywords, []string{"$flagged"}) {
		t.Errorf("placed: %+v", p)
	}
	var size int
	if err := w.e.store.Pool().QueryRow(ctx, `SELECT size FROM messages WHERE mailbox_id = $1 AND subject = 'Cut up'`, w.account).Scan(&size); err != nil || size != len(full) {
		t.Errorf("size %d, want %d: %v", size, len(full), err)
	}

	// A piece left next to the whole message goes too; the message stays.
	w.uploadImport(uploadFile{"piece.mbox", []byte(sep + piece1)})
	imp = w.uploadImport(uploadFile{"again.mbox", mbox})
	if imp.Imported != 0 || imp.Skipped != 1 || total() != before+2 || w.count("Cut up") != 1 {
		t.Errorf("third: %+v, %d messages", imp, total()-before)
	}
}
