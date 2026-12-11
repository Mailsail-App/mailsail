//go:build integration

package api

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/drive"
	"github.com/mailsail-app/mailsail/internal/mail/reader"
)

// uploadFile uploads data in parts and adds it to the drive.
func (c *client) uploadFile(parent *uuid.UUID, name string, data []byte) drive.Item {
	c.e.t.Helper()
	var up drive.Upload
	c.post("/drive/uploads", map[string]any{"parent_id": parent, "name": name, "size": len(data)}).want(200).decode(&up)
	for n := 0; n < up.Parts; n++ {
		end := min((n+1)*drive.PartSize, len(data))
		c.do("PUT", fmt.Sprintf("/drive/uploads/%s/parts/%d", up.ID, n), data[n*drive.PartSize:end]).want(200)
	}
	var it drive.Item
	c.post("/drive/uploads/"+up.ID.String()+"/finish", nil).want(200).decode(&it)
	return it
}

func (c *client) listDrive(parent string) drive.Listing {
	c.e.t.Helper()
	path := "/drive/items"
	if parent != "" {
		path += "?parent=" + parent
	}
	var l drive.Listing
	c.get(path).want(200).decode(&l)
	return l
}

func names(items []drive.Item) string {
	var out []string
	for _, it := range items {
		out = append(out, it.Name)
	}
	return strings.Join(out, ",")
}

// M7: folders, renaming and moving, and names that must stay unique.
func TestDriveFolders(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	var docs, reports drive.Item
	owner.post("/drive/folders", map[string]any{"name": "Documents"}).want(200).decode(&docs)
	owner.post("/drive/folders", map[string]any{"name": "Reports", "parent_id": docs.ID}).want(200).decode(&reports)
	owner.post("/drive/folders", map[string]any{"name": "documents"}).wantError(409, "name_taken")
	owner.post("/drive/folders", map[string]any{"name": "a/b"}).wantError(400, "invalid_item_name")
	owner.post("/drive/folders", map[string]any{"name": " "}).wantError(400, "invalid_item_name")
	note := owner.uploadFile(&reports.ID, "q3.txt", []byte("third quarter"))
	if note.ContentType != "text/plain" || note.Size != 13 {
		t.Fatalf("file %+v", note)
	}
	owner.post("/drive/folders", map[string]any{"name": "x", "parent_id": note.ID}).wantError(400, "not_a_folder")

	l := owner.listDrive(reports.ID.String())
	if names(l.Path) != "Documents,Reports" || names(l.Items) != "q3.txt" {
		t.Fatalf("listing %+v", l)
	}
	if top := owner.listDrive(""); names(top.Items) != "Documents" || top.Folder != nil {
		t.Fatalf("top %+v", top)
	}

	// Rename and move; a folder cannot go inside itself.
	owner.do("PATCH", "/drive/items/"+note.ID.String(), map[string]any{"name": "Q3 report.txt"}).want(200)
	owner.do("PATCH", "/drive/items/"+note.ID.String(), map[string]any{"move_to_top": true}).want(200)
	owner.do("PATCH", "/drive/items/"+docs.ID.String(), map[string]any{"parent_id": reports.ID}).wantError(400, "invalid_move")
	owner.do("PATCH", "/drive/items/"+docs.ID.String(), map[string]any{"parent_id": docs.ID}).wantError(400, "invalid_move")
	if top := owner.listDrive(""); names(top.Items) != "Documents,Q3 report.txt" {
		t.Fatalf("after move %s", names(top.Items))
	}
	owner.do("PATCH", "/drive/items/"+note.ID.String(), map[string]any{"name": "documents"}).wantError(409, "name_taken")

	// Another user's drive is their own.
	staff, _ := e.member(owner, "staff@northquay.co", "member")
	staff.get("/drive/items/"+docs.ID.String()).wantError(404, "not_found")
	staff.get("/drive/items/"+note.ID.String()+"/download").wantError(404, "not_found")
	if l := staff.listDrive(""); len(l.Items) != 0 {
		t.Fatalf("staff sees %s", names(l.Items))
	}
}

// M7: a file of more than one part uploads out of order and resumes,
// downloads whole and by range, and the 5 GB limit holds.
func TestDriveUploadResumes(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	data := make([]byte, drive.PartSize*2+1234)
	for i := range data {
		data[i] = byte(i * 7)
	}
	var up drive.Upload
	owner.post("/drive/uploads", map[string]any{"name": "video.mp4", "size": len(data)}).want(200).decode(&up)
	if up.Parts != 3 || up.NextPart != 0 || up.PartSize != drive.PartSize || up.ContentType != "video/mp4" {
		t.Fatalf("upload %+v", up)
	}
	part := func(n int) []byte { return data[n*drive.PartSize : min((n+1)*drive.PartSize, len(data))] }
	// The connection drops after part 0; part 2 went up earlier.
	owner.do("PUT", "/drive/uploads/"+up.ID.String()+"/parts/2", part(2)).want(200)
	owner.do("PUT", "/drive/uploads/"+up.ID.String()+"/parts/0", part(0)).want(200)
	owner.do("PUT", "/drive/uploads/"+up.ID.String()+"/parts/1", part(1)[:100]).wantError(400, "invalid_part")
	owner.post("/drive/uploads/"+up.ID.String()+"/finish", nil).wantError(409, "upload_incomplete")
	// Resuming: the client asks where to carry on.
	owner.get("/drive/uploads/" + up.ID.String()).want(200).decode(&up)
	if up.NextPart != 1 || up.Uploaded != int64(drive.PartSize+len(part(2))) {
		t.Fatalf("resume at %+v", up)
	}
	owner.do("PUT", "/drive/uploads/"+up.ID.String()+"/parts/1", part(1)).want(200)
	owner.do("PUT", "/drive/uploads/"+up.ID.String()+"/parts/3", []byte("x")).wantError(400, "invalid_part")
	var it drive.Item
	owner.post("/drive/uploads/"+up.ID.String()+"/finish", nil).want(200).decode(&it)
	owner.get("/drive/uploads/"+up.ID.String()).wantError(404, "not_found")

	res := owner.get("/drive/items/" + it.ID.String() + "/download").want(200)
	if !bytes.Equal(res.Body, data) || res.Header.Get("Content-Disposition") != `attachment; filename=video.mp4` {
		t.Fatalf("download: %d bytes, %v", len(res.Body), res.Header)
	}
	// A range across the boundary of parts 0 and 1.
	from, to := drive.PartSize-10, drive.PartSize+9
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/drive/items/"+it.ID.String()+"/download", nil)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, to))
	for k, v := range owner.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := new(bytes.Buffer)
	_, _ = buf.ReadFrom(r.Body)
	r.Body.Close()
	if r.StatusCode != 206 || !bytes.Equal(buf.Bytes(), data[from:to+1]) {
		t.Fatalf("range: %d, %d bytes", r.StatusCode, buf.Len())
	}

	owner.post("/drive/uploads", map[string]any{"name": "huge.iso", "size": int64(5<<30) + 1}).wantError(400, "invalid_size")
	owner.post("/drive/uploads", map[string]any{"name": "max.iso", "size": int64(5 << 30)}).want(200).decode(&up)
	owner.do("DELETE", "/drive/uploads/"+up.ID.String(), nil).want(204)

	// HTML is never served as HTML from the server's origin.
	page := owner.uploadFile(nil, "page.html", []byte("<script>alert(1)</script>"))
	res = owner.get("/drive/items/" + page.ID.String() + "/download?inline=1").want(200)
	if res.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("html served as %v", res.Header)
	}
}

// M7: uploads are refused once the workspace's storage is used up.
func TestDriveQuota(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	if _, err := e.store.Pool().Exec(context.Background(), `UPDATE tenants SET quota_storage_bytes = 100`); err != nil {
		t.Fatal(err)
	}
	owner.uploadFile(nil, "a.txt", bytes.Repeat([]byte("a"), 60))
	// An announced upload holds its space until it finishes or is dropped.
	var up drive.Upload
	owner.post("/drive/uploads", map[string]any{"name": "b.txt", "size": 30}).want(200).decode(&up)
	res := owner.post("/drive/uploads", map[string]any{"name": "c.txt", "size": 11})
	res.wantError(413, "quota_exceeded")
	if !strings.Contains(string(res.Body), "storage") {
		t.Fatalf("message %s", res.Body)
	}
	var u drive.Usage
	owner.get("/drive/usage").want(200).decode(&u)
	if u.Used != 90 || u.Limit == nil || *u.Limit != 100 || u.Drive != 60 {
		t.Fatalf("usage %+v", u)
	}
	owner.do("DELETE", "/drive/uploads/"+up.ID.String(), nil).want(204)
	owner.uploadFile(nil, "c.txt", bytes.Repeat([]byte("c"), 40))
	owner.post("/drive/uploads", map[string]any{"name": "d.txt", "size": 1}).wantError(413, "quota_exceeded")
	// Trash still takes space until it is emptied.
	l := owner.listDrive("")
	owner.do("DELETE", "/drive/items/"+l.Items[0].ID.String(), nil).want(204)
	owner.post("/drive/uploads", map[string]any{"name": "d.txt", "size": 1}).wantError(413, "quota_exceeded")
	owner.do("DELETE", "/drive/trash", nil).want(204)
	owner.post("/drive/uploads", map[string]any{"name": "d.txt", "size": 1}).want(200)
}

// M7 (trash and search): deleted items go to the trash with what they
// contain, can be restored, and are purged after 30 days.
func TestDriveTrashAndSearch(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	var docs, sub drive.Item
	owner.post("/drive/folders", map[string]any{"name": "Docs"}).want(200).decode(&docs)
	owner.post("/drive/folders", map[string]any{"name": "Budget 2026", "parent_id": docs.ID}).want(200).decode(&sub)
	budget := owner.uploadFile(&sub.ID, "budget.xlsx", []byte("numbers"))
	owner.uploadFile(nil, "Budget notes.txt", []byte("notes"))
	owner.uploadFile(nil, "50%_off.txt", []byte("sale"))

	var found []drive.Item
	owner.get("/drive/search?q=budget").want(200).decode(&found)
	if names(found) != "Budget 2026,Budget notes.txt,budget.xlsx" {
		t.Fatalf("search %s", names(found))
	}
	owner.get("/drive/search?q=%25").want(200).decode(&found)
	if names(found) != "50%_off.txt" {
		t.Fatalf("search for %% %s", names(found))
	}

	owner.do("DELETE", "/drive/items/"+docs.ID.String(), nil).want(204)
	owner.get("/drive/search?q=budget").want(200).decode(&found)
	if names(found) != "Budget notes.txt" {
		t.Fatalf("search after trash %s", names(found))
	}
	owner.get("/drive/items/"+budget.ID.String()).wantError(404, "not_found")
	owner.get("/drive/items/"+budget.ID.String()+"/download").wantError(404, "not_found")
	var trash []drive.Item
	owner.get("/drive/trash").want(200).decode(&trash)
	if names(trash) != "Docs" || trash[0].TrashedAt == nil {
		t.Fatalf("trash %+v", trash)
	}
	// Only what is in the trash can be deleted for good.
	owner.do("DELETE", "/drive/trash/"+sub.ID.String(), nil).wantError(409, "not_in_trash")

	// Restoring brings the folder back with its contents.
	owner.post("/drive/trash/"+docs.ID.String()+"/restore", nil).want(200)
	owner.get("/drive/items/" + budget.ID.String() + "/download").want(200)

	// A restored item whose folder is in the trash comes back at the top.
	owner.do("DELETE", "/drive/items/"+budget.ID.String(), nil).want(204)
	owner.do("DELETE", "/drive/items/"+docs.ID.String(), nil).want(204)
	var back drive.Item
	owner.post("/drive/trash/"+budget.ID.String()+"/restore", nil).want(200).decode(&back)
	if back.ParentID != nil {
		t.Fatalf("restored into a trashed folder: %+v", back)
	}

	// After 30 days the trash is purged, objects included.
	e.advance(drive.TrashFor + time.Hour)
	if err := e.drive.Cleanup(context.Background()); err != nil {
		t.Fatal(err)
	}
	owner.get("/drive/trash").want(200).decode(&trash)
	var parts int
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM drive_items WHERE id = $1`, sub.ID).Scan(&parts)
	if len(trash) != 0 || parts != 0 {
		t.Fatalf("trash after 30 days: %s, %d", names(trash), parts)
	}
	owner.get("/drive/items/" + back.ID.String() + "/download").want(200)
}

// M7: links with a password and an expiry; expired links are 404.
func TestDriveShareLinks(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	var album drive.Item
	owner.post("/drive/folders", map[string]any{"name": "Album"}).want(200).decode(&album)
	photo := owner.uploadFile(&album.ID, "sea.jpg", []byte("\xff\xd8 jpeg"))
	private := owner.uploadFile(nil, "private.txt", []byte("secret"))

	expires := e.clock().Add(48 * time.Hour)
	var link drive.ShareCreated
	owner.post("/drive/items/"+album.ID.String()+"/shares", map[string]any{"password": "open sesame", "expires_at": expires}).want(200).decode(&link)
	if link.Token == "" || !link.HasPassword || link.ExpiresAt == nil {
		t.Fatalf("link %+v", link)
	}
	owner.post("/drive/items/"+album.ID.String()+"/shares", map[string]any{"expires_at": e.clock().Add(-time.Hour)}).wantError(400, "invalid_expiry")

	visitor := e.client()
	visitor.cookies = map[string]string{}
	var seen drive.Shared
	visitor.get("/shares/" + link.Token).want(200).decode(&seen)
	if !seen.NeedsPassword || seen.Item != nil {
		t.Fatalf("locked link shows %+v", seen)
	}
	visitor.get("/shares/"+link.Token+"/download?item="+photo.ID.String()).wantError(401, "password_required")
	visitor.post("/shares/"+link.Token+"/unlock", map[string]string{"password": "wrong"}).wantError(401, "wrong_password")
	var key shareKey
	visitor.post("/shares/"+link.Token+"/unlock", map[string]string{"password": "open sesame"}).want(200).decode(&key)
	visitor.get("/shares/" + link.Token + "?key=" + key.Key).want(200).decode(&seen)
	if seen.NeedsPassword || seen.Item == nil || seen.Item.Name != "Album" || names(seen.Items) != "sea.jpg" {
		t.Fatalf("unlocked link shows %+v", seen)
	}
	res := visitor.get("/shares/" + link.Token + "/download?item=" + photo.ID.String() + "&key=" + key.Key).want(200)
	if string(res.Body) != "\xff\xd8 jpeg" {
		t.Fatalf("shared download %q", res.Body)
	}
	// Nothing outside the shared folder, and a forged key opens nothing.
	visitor.get("/shares/"+link.Token+"/download?item="+private.ID.String()+"&key="+key.Key).wantError(404, "not_found")
	visitor.get("/shares/"+link.Token+"?folder="+private.ID.String()+"&key="+key.Key).wantError(404, "not_found")
	visitor.get("/shares/"+link.Token+"/download?item="+photo.ID.String()+"&key=AAAA").wantError(401, "password_required")

	// Too many wrong passwords from one address are refused for a while.
	for range 9 {
		visitor.post("/shares/"+link.Token+"/unlock", map[string]string{"password": "guess"}).wantError(401, "wrong_password")
	}
	visitor.post("/shares/"+link.Token+"/unlock", map[string]string{"password": "open sesame"}).wantError(429, "rate_limited")

	// The owner sees the link; past its expiry it is 404.
	var shares []drive.Share
	owner.get("/drive/items/" + album.ID.String() + "/shares").want(200).decode(&shares)
	if len(shares) != 1 || shares[0].Expired {
		t.Fatalf("shares %+v", shares)
	}
	if l := owner.listDrive(""); !l.Items[0].Shared {
		t.Fatalf("album not marked shared: %+v", l.Items[0])
	}
	e.advance(49 * time.Hour)
	visitor.get("/shares/"+link.Token).wantError(404, "not_found")
	visitor.get("/shares/"+link.Token+"/download?item="+photo.ID.String()+"&key="+key.Key).wantError(404, "not_found")
	owner.get("/drive/items/" + album.ID.String() + "/shares").want(200).decode(&shares)
	if !shares[0].Expired {
		t.Fatalf("expired link not marked: %+v", shares)
	}

	// An open link to a file, turned off, then 404; trashed items too.
	var open drive.ShareCreated
	owner.post("/drive/items/"+private.ID.String()+"/shares", map[string]any{}).want(200).decode(&open)
	visitor.get("/shares/" + open.Token).want(200).decode(&seen)
	if seen.NeedsPassword || seen.Item.Name != "private.txt" {
		t.Fatalf("open link %+v", seen)
	}
	if string(visitor.get("/shares/"+open.Token+"/download").want(200).Body) != "secret" {
		t.Fatal("open link download")
	}
	owner.do("DELETE", "/drive/items/"+private.ID.String(), nil).want(204)
	visitor.get("/shares/"+open.Token).wantError(404, "not_found")
	owner.post("/drive/trash/"+private.ID.String()+"/restore", nil).want(200)
	visitor.get("/shares/" + open.Token).want(200)
	owner.do("DELETE", "/drive/shares/"+open.ID.String(), nil).want(204)
	visitor.get("/shares/"+open.Token).wantError(404, "not_found")
	visitor.get("/shares/not-a-token").wantError(404, "not_found")
}

// M7: a mail attachment saved to the drive.
func TestDriveSaveAttachment(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	var sess sessionView
	owner.get("/session").want(200).decode(&sess)
	e.verifyDomain(owner, "northquay.co")
	owner.post("/admin/mailboxes", map[string]any{"address": "harriet@northquay.co", "type": "personal", "user_id": sess.User.ID}).want(200)
	e.deliver(mailMsg("Invoice", "inv@x", "Content-Type: multipart/mixed; boundary=B\r\n",
		"--B\r\nContent-Type: text/plain\r\n\r\nsee attached\r\n"+
			"--B\r\nContent-Type: application/pdf; name=\"invoice.pdf\"\r\nContent-Disposition: attachment; filename=\"invoice.pdf\"\r\n\r\n%PDF-1.4 invoice\r\n--B--"), "harriet@northquay.co")
	var msgID uuid.UUID
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT id FROM messages WHERE subject = 'Invoice'`).Scan(&msgID); err != nil {
		t.Fatal(err)
	}
	var msg reader.Message
	owner.get("/mail/messages/" + msgID.String()).want(200).decode(&msg)
	if len(msg.Attachments) != 1 {
		t.Fatalf("attachments %+v", msg.Attachments)
	}
	var it drive.Item
	owner.post("/drive/attachments", map[string]any{"attachment_id": msg.Attachments[0].ID}).want(200).decode(&it)
	if it.Name != "invoice.pdf" || it.ContentType != "application/pdf" {
		t.Fatalf("saved %+v", it)
	}
	if body := owner.get("/drive/items/" + it.ID.String() + "/download").want(200).Body; !strings.HasPrefix(string(body), "%PDF-1.4 invoice") {
		t.Fatalf("content %q", body)
	}
	owner.post("/drive/attachments", map[string]any{"attachment_id": msg.Attachments[0].ID}).wantError(409, "name_taken")
	owner.post("/drive/attachments", map[string]any{"attachment_id": msg.Attachments[0].ID, "name": "Invoice March.pdf"}).want(200)
	// As the web app names it: the email and the blob JMAP gave.
	var blobID uuid.UUID
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT blob_id FROM attachments WHERE id = $1`, msg.Attachments[0].ID).Scan(&blobID); err != nil {
		t.Fatal(err)
	}
	owner.post("/drive/attachments", map[string]any{"email_id": msgID, "blob_id": blobID, "name": "Invoice copy.pdf"}).want(200)
	owner.post("/drive/attachments", map[string]any{"email_id": msgID}).wantError(400, "invalid_attachment")
	// Someone who cannot read the mailbox cannot save its attachments.
	staff, _ := e.member(owner, "staff@northquay.co", "member")
	staff.post("/drive/attachments", map[string]any{"attachment_id": msg.Attachments[0].ID}).wantError(404, "not_found")
}
