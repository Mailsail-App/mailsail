//go:build integration

package api

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"github.com/mailsail-app/mailsail/internal/mail/importer"
)

// testIMAP is an in-memory IMAP server on localhost, over TLS with its own
// certificate.
type testIMAP struct {
	port  int
	user  *imapmemserver.User
	roots *x509.CertPool
}

func startIMAP(t *testing.T, caps ...imap.Cap) *testIMAP {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(cert)

	mem := imapmemserver.New()
	user := imapmemserver.NewUser("old@provider.example", "secret")
	mem.AddUser(user)
	set := imap.CapSet{imap.CapIMAP4rev1: {}}
	for _, c := range caps {
		set[c] = struct{}{}
	}
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps: set,
	})
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { srv.Close() })
	return &testIMAP{port: l.Addr().(*net.TCPAddr).Port, user: user, roots: roots}
}

func (s *testIMAP) folder(t *testing.T, name string) {
	t.Helper()
	if err := s.user.Create(name, nil); err != nil {
		t.Fatal(err)
	}
}

func (s *testIMAP) add(t *testing.T, folder, msgID, subject string, at time.Time, flags ...imap.Flag) {
	t.Helper()
	raw := fmt.Sprintf("From: Old Friend <friend@provider.example>\r\nTo: harriet@northquay.co\r\nSubject: %s\r\nMessage-ID: <%s>\r\nDate: %s\r\n\r\nBody of %s.\r\n",
		subject, msgID, at.Format(time.RFC1123Z), subject)
	if _, err := s.user.Append(folder, bytes.NewReader([]byte(raw)), &imap.AppendOptions{Flags: flags, Time: at}); err != nil {
		t.Fatal(err)
	}
}

// useIMAP lets the importer reach the local test server.
func (e *env) useIMAP(s *testIMAP) {
	e.imports.SetIMAPDialer((&net.Dialer{Timeout: 5 * time.Second}).DialContext, s.roots)
}

func (c *client) waitImport(id string) importer.Import {
	c.e.t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		var v importer.Import
		c.get("/mail/imports/" + id).want(200).decode(&v)
		if v.Status == importer.StatusDone || v.Status == importer.StatusFailed || v.Status == importer.StatusCanceled {
			return v
		}
		if time.Now().After(deadline) {
			c.e.t.Fatalf("import still %s: %+v", v.Status, v)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// placed is where a message with this subject ended up in the mailbox.
type placed struct {
	Role, Folder, Parent string
	Keywords             []string
	Received             time.Time
}

func (w *jmapWorld) placed(subject string) placed {
	w.e.t.Helper()
	var p placed
	var role, parent *string
	err := w.e.store.Pool().QueryRow(context.Background(), `
		SELECT f.role, f.name, pf.name, m.keywords, m.received_at FROM messages m JOIN folders f ON f.id = m.folder_id
		LEFT JOIN folders pf ON pf.id = f.parent_id WHERE m.mailbox_id = $1 AND m.subject = $2`, w.account, subject).
		Scan(&role, &p.Folder, &parent, &p.Keywords, &p.Received)
	if err != nil {
		w.e.t.Fatalf("%s: %v", subject, err)
	}
	if role != nil {
		p.Role = *role
	}
	if parent != nil {
		p.Parent = *parent
	}
	return p
}

func (w *jmapWorld) count(subject string) int {
	var n int
	_ = w.e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM messages WHERE mailbox_id = $1 AND subject = $2`, w.account, subject).Scan(&n)
	return n
}

func TestImportFromIMAP(t *testing.T) {
	w := newJMAPWorld(t)
	src := startIMAP(t)
	w.e.useIMAP(src)
	at := time.Date(2025, 3, 1, 8, 30, 0, 0, time.UTC)
	src.folder(t, "INBOX")
	src.folder(t, "Sent Items")
	src.folder(t, "Projects")
	src.folder(t, "Projects/Alpha")
	src.folder(t, "Trash")
	src.add(t, "INBOX", "m1@provider.example", "Welcome back", at, imap.FlagSeen)
	src.add(t, "INBOX", "m2@provider.example", "Flagged news", at.Add(time.Hour), imap.FlagFlagged)
	src.add(t, "INBOX", "m3@provider.example", "Deleted one", at, imap.FlagDeleted, imap.FlagSeen)
	src.add(t, "INBOX", "already@northquay.co", "Already here", at)
	src.add(t, "Sent Items", "s1@provider.example", "My reply", at, imap.FlagSeen, imap.FlagAnswered)
	src.add(t, "Projects/Alpha", "p1@provider.example", "Alpha kickoff", at, imap.FlagSeen, "ProjectX")
	src.add(t, "Projects/Alpha", "m1@provider.example", "Welcome back", at, imap.FlagSeen)
	src.add(t, "Trash", "t1@provider.example", "Old spam", at, imap.FlagSeen)
	w.e.deliver("From: x@sender.example\r\nTo: harriet@northquay.co\r\nSubject: Already here\r\nMessage-ID: <already@northquay.co>\r\n\r\nhi\r\n", w.address)

	in := map[string]any{"mailbox_id": w.account, "host": "localhost", "port": src.port, "username": "old@provider.example", "password": "wrong"}
	w.owner.post("/mail/imports/imap", in).wantError(400, "imap_login_failed")
	w.owner.post("/mail/imports/imap", map[string]any{"mailbox_id": w.account, "host": "localhost", "security": "none", "username": "a", "password": "b"}).wantError(400, "invalid_imap_security")
	w.owner.post("/mail/imports/imap", map[string]any{"mailbox_id": w.account, "host": "localhost:993", "username": "a", "password": "b"}).wantError(400, "invalid_imap_host")
	w.owner.post("/mail/imports/imap", map[string]any{"mailbox_id": w.account, "host": "localhost", "port": 1, "username": "a", "password": "b"}).wantError(400, "imap_connect_failed")

	// Many short runs: each copies one batch or folder, then yields.
	w.e.imports.SetRunFor(time.Nanosecond)
	in["password"] = "secret"
	var imp importer.Import
	w.owner.post("/mail/imports/imap", in).want(200).decode(&imp)
	if imp.Status != importer.StatusQueued || imp.IMAPHost != "localhost" || imp.Kind != "imap" {
		t.Fatalf("%+v", imp)
	}
	w.owner.post("/mail/imports/imap", in).wantError(409, "import_in_progress")
	done := w.owner.waitImport(imp.ID.String())
	if done.Status != importer.StatusDone || done.Imported != 5 || done.Skipped != 3 || done.Failed != 0 || done.Total != 8 {
		t.Fatalf("%+v", done)
	}

	for subject, want := range map[string]placed{
		"Welcome back":  {Role: "inbox", Keywords: []string{"$seen"}},
		"Flagged news":  {Role: "inbox", Keywords: []string{"$flagged"}},
		"My reply":      {Role: "sent", Keywords: []string{"$answered", "$seen"}},
		"Alpha kickoff": {Folder: "Alpha", Parent: "Projects", Keywords: []string{"$seen", "projectx"}},
		"Old spam":      {Role: "trash", Keywords: []string{"$seen"}},
	} {
		got := w.placed(subject)
		if got.Role != want.Role || (want.Folder != "" && (got.Folder != want.Folder || got.Parent != want.Parent)) || !slices.Equal(got.Keywords, want.Keywords) {
			t.Errorf("%s: %+v", subject, got)
		}
	}
	if got := w.placed("Welcome back").Received; !got.Equal(at) {
		t.Errorf("received %v, want the server's internal date", got)
	}
	if w.count("Welcome back") != 1 || w.count("Already here") != 1 || w.count("Deleted one") != 0 {
		t.Error("duplicates or deleted mail copied")
	}
	var pw []byte
	_ = w.e.store.Pool().QueryRow(context.Background(), `SELECT imap_password FROM mail_imports WHERE id = $1`, imp.ID).Scan(&pw)
	if pw != nil {
		t.Error("the IMAP password is kept after the import")
	}
	// The import shows up in JMAP like any new mail.
	if n := len(w.owner.call("Email/query", map[string]any{"accountId": w.account, "filter": map[string]any{"text": "kickoff"}})["ids"].([]any)); n != 1 {
		t.Errorf("search finds %d", n)
	}

	// Running it again copies nothing new.
	w.e.imports.SetRunFor(time.Minute)
	w.owner.post("/mail/imports/imap", in).want(200).decode(&imp)
	again := w.owner.waitImport(imp.ID.String())
	if again.Imported != 0 || again.Skipped != 8 {
		t.Errorf("second import: %+v", again)
	}

	var list []importer.Import
	w.owner.get("/mail/imports").want(200).decode(&list)
	if len(list) != 2 || list[0].ID != imp.ID {
		t.Errorf("list: %+v", list)
	}
	w.owner.do("DELETE", "/mail/imports/"+imp.ID.String(), nil).want(204)
	w.owner.get("/mail/imports/"+imp.ID.String()).wantError(404, "not_found")
}

// Gmail over IMAP: a message in several label folders is copied once; the
// other labels become keywords.
func TestImportFromGmailIMAP(t *testing.T) {
	w := newJMAPWorld(t)
	src := startIMAP(t, "X-GM-EXT-1")
	w.e.useIMAP(src)
	at := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)
	for _, f := range []string{"INBOX", "Clients", "Clients/Acme", "[Gmail]", "[Gmail]/All Mail", "[Gmail]/Sent Mail"} {
		src.folder(t, f)
	}
	src.add(t, "INBOX", "g1@gmail.example", "Contract draft", at, imap.FlagSeen)
	src.add(t, "Clients/Acme", "g1@gmail.example", "Contract draft", at, imap.FlagSeen)
	src.add(t, "Clients/Acme", "g2@gmail.example", "Acme invoice", at)
	src.add(t, "[Gmail]/All Mail", "g1@gmail.example", "Contract draft", at, imap.FlagSeen)
	src.add(t, "[Gmail]/All Mail", "g2@gmail.example", "Acme invoice", at)
	src.add(t, "[Gmail]/All Mail", "g3@gmail.example", "Archived note", at, imap.FlagSeen)
	src.add(t, "[Gmail]/Sent Mail", "g4@gmail.example", "Sent from Gmail", at, imap.FlagSeen)

	var imp importer.Import
	w.owner.post("/mail/imports/imap", map[string]any{"mailbox_id": w.account, "host": "localhost", "port": src.port,
		"username": "old@provider.example", "password": "secret"}).want(200).decode(&imp)
	done := w.owner.waitImport(imp.ID.String())
	if done.Status != importer.StatusDone || done.Imported != 4 {
		t.Fatalf("%+v", done)
	}
	if p := w.placed("Contract draft"); p.Role != "inbox" || !slices.Contains(p.Keywords, "clients/acme") {
		t.Errorf("contract: %+v", p)
	}
	if p := w.placed("Acme invoice"); p.Folder != "Acme" || p.Parent != "Clients" || slices.Contains(p.Keywords, "$seen") {
		t.Errorf("invoice: %+v", p)
	}
	if p := w.placed("Archived note"); p.Role != "archive" {
		t.Errorf("archived: %+v", p)
	}
	if p := w.placed("Sent from Gmail"); p.Role != "sent" {
		t.Errorf("sent: %+v", p)
	}
}

// takeoutMessage is one message as Google Takeout writes it.
func takeoutMessage(labels, msgID, subject, body string) string {
	h := ""
	if labels != "" {
		h = "X-Gmail-Labels: " + labels + "\r\n"
	}
	return "From 1700000000000000000@xxx Tue Mar 04 10:00:00 +0000 2025\r\n" + h +
		"From: Sender <sender@gmail.example>\r\nTo: harriet@northquay.co\r\nSubject: " + subject + "\r\nMessage-ID: <" + msgID + ">\r\n" +
		"Date: Tue, 04 Mar 2025 10:00:00 +0000\r\n\r\n" + body + "\r\n\r\n"
}

func TestImportGoogleTakeout(t *testing.T) {
	w := newJMAPWorld(t)
	// A 17 MB file: three parts.
	padding := strings.Repeat("Lorem ipsum dolor sit amet.\r\n", 600_000)
	mbox := []byte(takeoutMessage("Inbox,Opened,Category Personal", "t1@gmail.example", "Takeout inbox", "Hello\r\n>From a quoted line") +
		takeoutMessage("Sent,Opened", "t2@gmail.example", "Takeout sent", "sent") +
		takeoutMessage("Work/Clients,Starred,Unread", "t3@gmail.example", "Takeout client", "client") +
		takeoutMessage("Spam,Opened", "t4@gmail.example", "Takeout spam", "spam") +
		takeoutMessage("Chat,Opened", "t5@gmail.example", "Takeout chat", "chat") +
		takeoutMessage("Trash,Receipts,Opened", "t6@gmail.example", "Takeout receipt", "receipt") +
		takeoutMessage("", "t7@gmail.example", "Takeout big", padding) +
		takeoutMessage("Inbox,Opened", "t1@gmail.example", "Takeout inbox", "dup"))
	size := len(mbox)
	if importer.PartSize*2 >= size {
		t.Fatalf("test file too small: %d", size)
	}

	var imp importer.Import
	w.owner.post("/mail/imports/mbox", map[string]any{"mailbox_id": w.account, "filename": "All mail Including Spam and Trash.mbox", "size": size}).want(200).decode(&imp)
	if imp.Status != importer.StatusUploading || imp.PartSize != importer.PartSize || imp.NextPart != 0 {
		t.Fatalf("%+v", imp)
	}
	id := imp.ID.String()
	put := func(n int, b []byte) *response {
		return w.owner.do("PUT", fmt.Sprintf("/mail/imports/%s/parts/%d", id, n), b)
	}
	part := func(n int) []byte { return mbox[n*importer.PartSize : min((n+1)*importer.PartSize, size)] }
	put(0, part(0)).want(200).decode(&imp)
	put(2, part(2)).want(200).decode(&imp)
	if imp.NextPart != 1 || imp.Uploaded != int64(importer.PartSize+len(part(2))) {
		t.Fatalf("after parts 0 and 2: %+v", imp)
	}
	w.owner.post("/mail/imports/"+id+"/start", nil).wantError(409, "upload_incomplete")
	put(1, part(1)[:100]).wantError(400, "invalid_part")
	put(3, []byte("x")).wantError(400, "invalid_part")
	w.owner.post("/mail/imports/mbox", map[string]any{"mailbox_id": w.account, "filename": "b.mbox", "size": 10}).wantError(409, "import_in_progress")
	put(1, part(1)).want(200)
	w.owner.post("/mail/imports/"+id+"/start", nil).want(200).decode(&imp)
	if imp.Status != importer.StatusQueued {
		t.Fatalf("%+v", imp)
	}
	put(1, part(1)).wantError(409, "import_not_uploading")

	done := w.owner.waitImport(id)
	if done.Status != importer.StatusDone || done.Imported != 6 || done.Skipped != 2 || done.Failed != 0 || done.BytesDone != int64(size) {
		t.Fatalf("%+v", done)
	}
	for subject, want := range map[string]placed{
		"Takeout inbox":   {Role: "inbox", Keywords: []string{"$seen", "category_personal"}},
		"Takeout sent":    {Role: "sent", Keywords: []string{"$seen"}},
		"Takeout client":  {Folder: "Clients", Parent: "Work", Keywords: []string{"$flagged"}},
		"Takeout spam":    {Role: "junk", Keywords: []string{"$seen"}},
		"Takeout receipt": {Role: "trash", Keywords: []string{"$seen", "receipts"}},
		"Takeout big":     {Role: "inbox", Keywords: []string{"$seen"}}, // no labels: as a plain mbox
	} {
		got := w.placed(subject)
		if got.Role != want.Role || (want.Folder != "" && (got.Folder != want.Folder || got.Parent != want.Parent)) || !slices.Equal(got.Keywords, want.Keywords) {
			t.Errorf("%s: %+v", subject, got)
		}
	}
	if w.count("Takeout chat") != 0 || w.count("Takeout inbox") != 1 {
		t.Error("chat or duplicate imported")
	}
	if got := w.placed("Takeout inbox").Received; !got.Equal(time.Date(2025, 3, 4, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("received %v", got)
	}
	var parts int
	_ = w.e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM mail_import_parts WHERE import_id = $1`, imp.ID).Scan(&parts)
	if parts != 0 {
		t.Errorf("%d parts kept after the import", parts)
	}
	var raw string
	_ = w.e.store.Pool().QueryRow(context.Background(), `SELECT preview FROM messages WHERE mailbox_id = $1 AND subject = 'Takeout inbox'`, w.account).Scan(&raw)
	if !strings.Contains(raw, "From a quoted line") || strings.Contains(raw, ">From") {
		t.Errorf("mboxrd quoting: %q", raw)
	}

	// A file that is not an mbox fails with a reason.
	junk := []byte("PK\x03\x04 this is a zip file\n")
	w.owner.post("/mail/imports/mbox", map[string]any{"mailbox_id": w.account, "filename": "takeout.zip", "size": len(junk)}).want(200).decode(&imp)
	w.owner.do("PUT", "/mail/imports/"+imp.ID.String()+"/parts/0", junk).want(200)
	w.owner.post("/mail/imports/"+imp.ID.String()+"/start", nil).want(200)
	if failed := w.owner.waitImport(imp.ID.String()); failed.Status != importer.StatusFailed || !strings.Contains(failed.Error, "takeout.zip is not a zip file") {
		t.Errorf("%+v", failed)
	}

	// An mbox from another mail app has no folders: what the mailbox sent
	// goes to Sent, the rest to the Inbox.
	plain := []byte("From a@b Tue Mar 04 10:00:00 2025\r\nFrom: Bob <bob@example.org>\r\nTo: harriet@northquay.co\r\nSubject: Plain received\r\nMessage-ID: <p1@x>\r\n\r\nhi\r\n\r\n" +
		"From a@b Tue Mar 04 11:00:00 2025\r\nFrom: Harriet <Harriet@NorthQuay.co>\r\nTo: bob@example.org\r\nSubject: Plain sent\r\nMessage-ID: <p2@x>\r\n\r\nyo\r\n\r\n")
	w.owner.post("/mail/imports/mbox", map[string]any{"mailbox_id": w.account, "filename": "Emails exported.mbox", "size": len(plain)}).want(200).decode(&imp)
	w.owner.do("PUT", "/mail/imports/"+imp.ID.String()+"/parts/0", plain).want(200)
	w.owner.post("/mail/imports/"+imp.ID.String()+"/start", nil).want(200)
	if d := w.owner.waitImport(imp.ID.String()); d.Status != importer.StatusDone || d.Imported != 2 {
		t.Fatalf("plain: %+v", d)
	}
	if p := w.placed("Plain received"); p.Role != "inbox" {
		t.Errorf("plain received: %+v", p)
	}
	if p := w.placed("Plain sent"); p.Role != "sent" {
		t.Errorf("plain sent: %+v", p)
	}
}

func TestImportAccessAndLifecycle(t *testing.T) {
	w := newJMAPWorld(t)
	stranger, _ := w.e.member(w.owner, "stranger@northquay.co", "member")
	reader, readerM := w.e.member(w.owner, "reader@northquay.co", "member")
	w.owner.do("PUT", "/admin/mailboxes/"+w.account+"/members/"+readerM.ID.String(), map[string]string{"permission": "read"}).want(204)
	mbox := map[string]any{"mailbox_id": w.account, "filename": "a.mbox", "size": 100}
	stranger.post("/mail/imports/mbox", mbox).wantError(404, "not_found")
	reader.post("/mail/imports/mbox", mbox).wantError(403, "forbidden")
	w.owner.post("/mail/imports/mbox", map[string]any{"mailbox_id": w.account, "filename": "", "size": 100}).wantError(400, "invalid_filename")
	w.owner.post("/mail/imports/mbox", map[string]any{"mailbox_id": w.account, "filename": "a", "size": 0}).wantError(400, "invalid_upload_size")

	var imp importer.Import
	w.owner.post("/mail/imports/mbox", mbox).want(200).decode(&imp)
	id := imp.ID.String()
	// Others cannot see or touch it; the reader sees it but cannot act.
	stranger.get("/mail/imports/"+id).wantError(404, "not_found")
	reader.get("/mail/imports/"+id).wantError(404, "not_found")
	var list []importer.Import
	stranger.get("/mail/imports").want(200).decode(&list)
	if len(list) != 0 {
		t.Errorf("stranger sees %d imports", len(list))
	}
	w.owner.do("DELETE", "/mail/imports/"+id, nil).wantError(409, "import_unfinished")
	w.owner.post("/mail/imports/"+id+"/cancel", nil).want(200).decode(&imp)
	if imp.Status != importer.StatusCanceled || imp.FinishedAt == nil {
		t.Fatalf("%+v", imp)
	}
	w.owner.post("/mail/imports/"+id+"/cancel", nil).wantError(409, "import_finished")
	w.owner.do("PUT", "/mail/imports/"+id+"/parts/0", make([]byte, 100)).wantError(409, "import_not_uploading")
	w.owner.do("DELETE", "/mail/imports/"+id, nil).want(204)

	// Uploads left unfinished for a week are canceled and their parts deleted.
	w.owner.post("/mail/imports/mbox", map[string]any{"mailbox_id": w.account, "filename": "a.mbox", "size": 10}).want(200).decode(&imp)
	w.owner.do("PUT", "/mail/imports/"+imp.ID.String()+"/parts/0", []byte("From a b\n\n")).want(200)
	ctx := context.Background()
	if _, err := w.e.store.Pool().Exec(ctx, `UPDATE mail_imports SET created_at = now() - interval '8 days' WHERE id = $1`, imp.ID); err != nil {
		t.Fatal(err)
	}
	if err := w.e.imports.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	w.owner.get("/mail/imports/" + imp.ID.String()).want(200).decode(&imp)
	if imp.Status != importer.StatusCanceled || imp.Uploaded != 0 {
		t.Errorf("abandoned upload: %+v", imp)
	}
}
