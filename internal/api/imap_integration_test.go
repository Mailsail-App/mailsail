//go:build integration

package api

import (
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	mimap "github.com/mailsail-app/mailsail/internal/imap"
)

// imapWorld is a JMAP world with an IMAP server and an app password.
type imapWorld struct {
	*jmapWorld
	addr   string
	secret string
}

func newIMAPWorld(t *testing.T) *imapWorld {
	w := newJMAPWorld(t)
	var pw struct{ Secret string }
	w.owner.post("/account/app-passwords", map[string]string{"name": "Thunderbird"}).want(200).decode(&pw)
	srv := mimap.New(mimap.Options{Store: w.e.store, JMAP: w.e.jmap, Auth: w.e.auth, InsecureAuth: true, MaxConnsPerUser: 4})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return &imapWorld{jmapWorld: w, addr: ln.Addr().String(), secret: pw.Secret}
}

// updates collects what the server says on its own.
type updates struct {
	mu       sync.Mutex
	exists   []uint32
	expunged []uint32
	flags    map[uint32][]imap.Flag
	signal   chan struct{}
}

func (u *updates) handler() *imapclient.UnilateralDataHandler {
	note := func() {
		select {
		case u.signal <- struct{}{}:
		default:
		}
	}
	return &imapclient.UnilateralDataHandler{
		Expunge: func(seq uint32) {
			u.mu.Lock()
			u.expunged = append(u.expunged, seq)
			u.mu.Unlock()
			note()
		},
		Mailbox: func(d *imapclient.UnilateralDataMailbox) {
			if d.NumMessages != nil {
				u.mu.Lock()
				u.exists = append(u.exists, *d.NumMessages)
				u.mu.Unlock()
				note()
			}
		},
		Fetch: func(m *imapclient.FetchMessageData) {
			buf, err := m.Collect()
			if err != nil {
				return
			}
			u.mu.Lock()
			u.flags[buf.SeqNum] = buf.Flags
			u.mu.Unlock()
			note()
		},
	}
}

// wait waits until cond holds, polling the server with NOOP when idle is
// nil.
func (u *updates) wait(t *testing.T, c *imapclient.Client, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		u.mu.Lock()
		ok := cond()
		u.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		if c != nil {
			if err := c.Noop().Wait(); err != nil {
				t.Fatal(err)
			}
		}
		select {
		case <-u.signal:
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (w *imapWorld) dial(t *testing.T, u *updates) *imapclient.Client {
	t.Helper()
	o := &imapclient.Options{}
	if u != nil {
		o.UnilateralDataHandler = u.handler()
	}
	c, err := imapclient.DialInsecure(w.addr, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func (w *imapWorld) login(t *testing.T, u *updates) *imapclient.Client {
	t.Helper()
	c := w.dial(t, u)
	if err := c.Login("owner@northquay.co", w.secret).Wait(); err != nil {
		t.Fatal(err)
	}
	return c
}

func newUpdates() *updates {
	return &updates{flags: map[uint32][]imap.Flag{}, signal: make(chan struct{}, 1)}
}

// emailIn returns the ids and keywords of the messages in a JMAP mailbox.
func (w *imapWorld) emailIn(box string) map[string]map[string]any {
	ids := w.owner.call("Email/query", map[string]any{"accountId": w.account, "filter": map[string]any{"inMailbox": box}})["ids"].([]any)
	out := map[string]map[string]any{}
	if len(ids) == 0 {
		return out
	}
	list := w.owner.call("Email/get", map[string]any{"accountId": w.account, "ids": ids, "properties": []string{"subject", "keywords"}})["list"].([]any)
	for _, e := range list {
		m := e.(map[string]any)
		out[m["subject"].(string)] = m["keywords"].(map[string]any)
	}
	return out
}

func mailText(i int) string {
	return fmt.Sprintf("From: Bob <bob@example.org>\r\nTo: harriet@northquay.co\r\nSubject: Hello %d\r\nMessage-ID: <hello%d@example.org>\r\n"+
		"Date: Mon, 07 Dec 2026 10:00:00 +0000\r\n\r\nBody number %d with a pineapple%d.\r\n", i, i, i, i)
}

// An IMAP client signs in with an app password and reads, flags, moves,
// files and deletes mail, and hears about changes made elsewhere.
func TestIMAPMail(t *testing.T) {
	w := newIMAPWorld(t)
	for i := 1; i <= 3; i++ {
		w.e.deliver(mailText(i), w.address)
	}
	roles := w.owner.roles(w.account)

	// Wrong passwords are refused; the app password works.
	bad := w.dial(t, nil)
	if err := bad.Login("owner@northquay.co", testPassword).Wait(); err == nil {
		t.Fatal("the account password signed in over IMAP")
	}
	u := newUpdates()
	c := w.login(t, u)

	// Folders: INBOX and the standard ones with their special use.
	list, err := c.List("", "*", &imap.ListOptions{ReturnSpecialUse: true}).Collect()
	if err != nil {
		t.Fatal(err)
	}
	attrs := map[string][]imap.MailboxAttr{}
	for _, l := range list {
		attrs[l.Mailbox] = l.Attrs
	}
	for name, want := range map[string]imap.MailboxAttr{"Sent": imap.MailboxAttrSent, "Drafts": imap.MailboxAttrDrafts,
		"Trash": imap.MailboxAttrTrash, "Junk": imap.MailboxAttrJunk, "Archive": imap.MailboxAttrArchive} {
		if !slices.Contains(attrs[name], want) {
			t.Errorf("%s: %v", name, attrs[name])
		}
	}
	if _, ok := attrs["INBOX"]; !ok {
		t.Fatalf("no INBOX in %v", attrs)
	}

	// SELECT and FETCH.
	sel, err := c.Select("INBOX", nil).Wait()
	if err != nil {
		t.Fatal(err)
	}
	if sel.NumMessages != 3 || sel.UIDValidity == 0 || sel.UIDNext != 4 {
		t.Fatalf("select: %+v", sel)
	}
	whole := &imap.FetchItemBodySection{Peek: true}
	msgs, err := c.Fetch(imap.SeqSetNum(1, 2, 3), &imap.FetchOptions{UID: true, Flags: true, Envelope: true, RFC822Size: true,
		BodySection: []*imap.FetchItemBodySection{whole}}).Collect()
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 {
		t.Fatalf("%d messages", len(msgs))
	}
	for i, m := range msgs {
		body := m.FindBodySection(whole)
		if m.UID != imap.UID(i+1) || m.Envelope.Subject != fmt.Sprintf("Hello %d", i+1) || len(m.Flags) != 0 ||
			string(body) != mailText(i+1) || m.RFC822Size != int64(len(body)) {
			t.Errorf("message %d: uid %d subject %q flags %v size %d body %q", i+1, m.UID, m.Envelope.Subject, m.Flags, m.RFC822Size, body)
		}
	}

	// STORE reaches JMAP.
	if _, err := c.Store(imap.SeqSetNum(1), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagSeen, imap.FlagFlagged, "Important-Client"}}, nil).Collect(); err != nil {
		t.Fatal(err)
	}
	kws := w.emailIn(roles["inbox"])["Hello 1"]
	if kws["$seen"] != true || kws["$flagged"] != true || kws["important-client"] != true {
		t.Errorf("keywords after STORE: %v", kws)
	}

	// A change made over JMAP comes to the client as a FETCH FLAGS.
	ids := w.owner.call("Email/query", map[string]any{"accountId": w.account, "filter": map[string]any{"inMailbox": roles["inbox"], "text": "pineapple2"}})["ids"].([]any)
	w.owner.call("Email/set", map[string]any{"accountId": w.account, "update": map[string]any{ids[0].(string): map[string]any{"keywords/$answered": true}}})
	u.wait(t, c, "flags of message 2", func() bool { return slices.Contains(u.flags[2], imap.FlagAnswered) })

	// New mail arrives while idling.
	idle, err := c.Idle()
	if err != nil {
		t.Fatal(err)
	}
	w.e.deliver(mailText(4), w.address)
	u.wait(t, nil, "EXISTS 4", func() bool { return slices.Contains(u.exists, 4) })
	if err := idle.Close(); err != nil {
		t.Fatal(err)
	}
	if err := idle.Wait(); err != nil {
		t.Fatal(err)
	}

	// SEARCH on flags, headers and text.
	search := func(crit *imap.SearchCriteria) []uint32 {
		t.Helper()
		d, err := c.Search(crit, nil).Wait()
		if err != nil {
			t.Fatal(err)
		}
		return d.AllSeqNums()
	}
	if got := search(&imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagSeen}}); fmt.Sprint(got) != "[2 3 4]" {
		t.Errorf("UNSEEN: %v", got)
	}
	if got := search(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: "hello 3"}}}); fmt.Sprint(got) != "[3]" {
		t.Errorf("SUBJECT: %v", got)
	}
	if got := search(&imap.SearchCriteria{Body: []string{"PINEAPPLE4"}}); fmt.Sprint(got) != "[4]" {
		t.Errorf("BODY: %v", got)
	}
	if got := search(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: "hello2@"}}}); fmt.Sprint(got) != "[2]" {
		t.Errorf("HEADER Message-ID: %v", got)
	}
	uidRes, err := c.UIDSearch(&imap.SearchCriteria{Flag: []imap.Flag{imap.FlagFlagged}}, nil).Wait()
	if err != nil || fmt.Sprint(uidRes.AllUIDs()) != "[1]" {
		t.Errorf("UID SEARCH FLAGGED: %v %v", uidRes, err)
	}

	// MOVE to Archive: a new UID there, gone from INBOX.
	moved, err := c.Move(imap.UIDSetNum(3), "Archive").Wait()
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(moved.SourceUIDs) != "3" || fmt.Sprint(moved.DestUIDs) != "1" {
		t.Errorf("move: %+v", moved)
	}
	if _, ok := w.emailIn(roles["archive"])["Hello 3"]; !ok {
		t.Error("the moved message is not in Archive")
	}

	// APPEND a draft, CREATE a folder and COPY into it.
	draft := "From: harriet@northquay.co\r\nTo: bob@example.org\r\nSubject: Draft reply\r\n\r\nNot sent yet.\r\n"
	app := c.Append("Drafts", int64(len(draft)), &imap.AppendOptions{Flags: []imap.Flag{imap.FlagDraft, imap.FlagSeen}})
	if _, err := app.Write([]byte(draft)); err != nil {
		t.Fatal(err)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	appended, err := app.Wait()
	if err != nil || appended.UID != 1 {
		t.Fatalf("append: %+v %v", appended, err)
	}
	if kws := w.emailIn(roles["drafts"])["Draft reply"]; kws["$draft"] != true || kws["$seen"] != true {
		t.Errorf("draft keywords: %v", kws)
	}
	if err := c.Create("Projects/2026", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	if copied, err := c.Copy(imap.SeqSetNum(1), "Projects/2026").Wait(); err != nil || fmt.Sprint(copied.DestUIDs) != "1" {
		t.Fatalf("copy: %+v %v", copied, err)
	}
	if _, err := c.Copy(imap.SeqSetNum(1), "Nowhere").Wait(); err == nil || !strings.Contains(err.Error(), "TRYCREATE") {
		t.Errorf("COPY to a missing mailbox: %v", err)
	}
	st, err := c.Status("Projects/2026", &imap.StatusOptions{NumMessages: true, NumUnseen: true, UIDNext: true}).Wait()
	if err != nil || *st.NumMessages != 1 || *st.NumUnseen != 0 || st.UIDNext != 2 {
		t.Errorf("status: %+v %v", st, err)
	}

	// \Deleted and EXPUNGE destroy the message.
	if _, err := c.Store(imap.SeqSetNum(1), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Collect(); err != nil {
		t.Fatal(err)
	}
	gone, err := c.Expunge().Collect()
	if err != nil || fmt.Sprint(gone) != "[1]" {
		t.Fatalf("expunge: %v %v", gone, err)
	}
	if _, ok := w.emailIn(roles["inbox"])["Hello 1"]; ok {
		t.Error("the expunged message is still in the inbox")
	}

	// Reading a message (not PEEK) marks it seen.
	m, err := c.Fetch(imap.SeqSetNum(1), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{{}}}).Collect()
	if err != nil || len(m) != 1 || !slices.Contains(m[0].Flags, imap.FlagSeen) {
		t.Fatalf("fetch BODY[]: %+v %v", m, err)
	}

	// A message deleted elsewhere is expunged at the next NOOP.
	ids = w.owner.call("Email/query", map[string]any{"accountId": w.account, "filter": map[string]any{"inMailbox": roles["inbox"], "text": "pineapple4"}})["ids"].([]any)
	w.owner.call("Email/set", map[string]any{"accountId": w.account, "destroy": ids})
	u.wait(t, c, "EXPUNGE", func() bool { return len(u.expunged) > 0 })

	// RENAME and DELETE.
	if err := c.Rename("Projects/2026", "Projects/2027", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete("Projects/2027").Wait(); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete("Sent").Wait(); err == nil {
		t.Error("deleted Sent")
	}
	list, _ = c.List("", "Projects*", nil).Collect()
	if len(list) != 1 || list[0].Mailbox != "Projects" {
		t.Errorf("after rename and delete: %v", list)
	}

	// Several connections at once, up to the limit.
	for range 3 {
		w.login(t, nil)
	}
	extra := w.dial(t, nil)
	if err := extra.Login("owner@northquay.co", w.secret).Wait(); err == nil {
		t.Error("a fifth connection signed in")
	}
}

// A mailbox shared with someone appears under Shared Mailboxes; with read
// permission they can read it but change nothing.
func TestIMAPSharedReadOnly(t *testing.T) {
	w := newIMAPWorld(t)
	w.e.deliver(mailText(1), w.address)
	reader, readerM := w.e.member(w.owner, "reader@northquay.co", "member")
	w.owner.post("/admin/mailboxes", map[string]any{"address": "reader@northquay.co", "display_name": "Reader", "type": "personal", "user_id": readerM.ID}).want(200)
	w.owner.do("PUT", "/admin/mailboxes/"+w.account+"/members/"+readerM.ID.String(), map[string]string{"permission": "read"}).want(204)
	var pw struct{ Secret string }
	reader.post("/account/app-passwords", map[string]string{"name": "Mail"}).want(200).decode(&pw)
	c := w.dial(t, nil)
	if err := c.Login("reader@northquay.co", pw.Secret).Wait(); err != nil {
		t.Fatal(err)
	}

	ns, err := c.Namespace().Wait()
	if err != nil || len(ns.Shared) != 1 || ns.Shared[0].Prefix != "Shared Mailboxes/" {
		t.Fatalf("namespace: %+v %v", ns, err)
	}
	shared := "Shared Mailboxes/harriet@northquay.co/Inbox"
	list, err := c.List("", "Shared Mailboxes/*", nil).Collect()
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, l := range list {
		names[l.Mailbox] = true
	}
	if !names["Shared Mailboxes/harriet@northquay.co"] || !names[shared] {
		t.Fatalf("shared list: %v", names)
	}
	// The reader's own INBOX is empty; the shared one has the message.
	if sel, err := c.Select("INBOX", nil).Wait(); err != nil || sel.NumMessages != 0 || sel.ReadOnly {
		t.Fatalf("own inbox: %+v %v", sel, err)
	}
	sel, err := c.Select(shared, nil).Wait()
	if err != nil || sel.NumMessages != 1 || !sel.ReadOnly {
		t.Fatalf("shared inbox: %+v %v", sel, err)
	}
	// Reading does not mark it seen; nothing can be changed.
	if _, err := c.Fetch(imap.SeqSetNum(1), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{{}}}).Collect(); err != nil {
		t.Fatal(err)
	}
	if kws := w.emailIn(w.owner.roles(w.account)["inbox"])["Hello 1"]; kws["$seen"] == true {
		t.Error("a read-only reader marked the message seen")
	}
	if _, err := c.Store(imap.SeqSetNum(1), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagFlagged}}, nil).Collect(); err == nil {
		t.Error("STORE in a read-only mailbox")
	}
	if _, err := c.Move(imap.SeqSetNum(1), "INBOX").Wait(); err == nil {
		t.Error("MOVE out of a read-only mailbox")
	}
	if err := c.Create("Shared Mailboxes/harriet@northquay.co/New", nil).Wait(); err == nil {
		t.Error("CREATE in a read-only mailbox")
	}
	// Copying out of it into their own mailbox is fine.
	if _, err := c.Copy(imap.SeqSetNum(1), "INBOX").Wait(); err != nil {
		t.Errorf("COPY to own inbox: %v", err)
	}
	if st, err := c.Status("INBOX", &imap.StatusOptions{NumMessages: true}).Wait(); err != nil || *st.NumMessages != 1 {
		t.Errorf("own inbox after copy: %+v %v", st, err)
	}
}
