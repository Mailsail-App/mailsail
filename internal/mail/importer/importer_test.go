package importer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/mailsail-app/mailsail/internal/storage"
)

func TestMapGmailLabels(t *testing.T) {
	for _, c := range []struct {
		header string
		place  placement
		kws    []string
		skip   bool
	}{
		{"Inbox,Opened,Category Personal", placement{Role: "inbox"}, []string{"$seen", "category_personal"}, false},
		{"Inbox,Unread,Starred,Important", placement{Role: "inbox"}, []string{"$flagged", "$important"}, false},
		{"Sent,Opened", placement{Role: "sent"}, []string{"$seen"}, false},
		{"Inbox,Sent", placement{Role: "inbox"}, []string{"$seen"}, false},
		{"Trash,Inbox", placement{Role: "trash"}, []string{"$seen"}, false},
		{"Spam,Unread", placement{Role: "junk"}, nil, false},
		{"Drafts", placement{Role: "drafts"}, []string{"$seen", "$draft"}, false},
		{"Archived,Opened", placement{Role: "archive"}, []string{"$seen"}, false},
		{"", placement{Role: "archive"}, []string{"$seen"}, false},
		{"Work/Projects,Receipts,Opened", placement{Path: []string{"Work", "Projects"}}, []string{"$seen", "receipts"}, false},
		{`"Clients, 2026",Inbox`, placement{Role: "inbox"}, []string{"$seen", "clients,_2026"}, false},
		{"=?UTF-8?B?5bel5L2c?=,Opened", placement{Path: []string{"工作"}}, []string{"$seen"}, false},
		{"Chat,Opened", placement{Role: "archive"}, []string{"$seen"}, true},
	} {
		got := mapGmailLabels(c.header)
		if got.Place.key() != c.place.key() || !slices.Equal(got.Keywords, c.kws) || got.Skip != c.skip {
			t.Errorf("%q: %+v", c.header, got)
		}
	}
}

func TestLabelKeyword(t *testing.T) {
	for in, want := range map[string]string{
		"Receipts": "receipts", "Category Promotions": "category_promotions", "a&b": "a&-b",
		"工作": "&XeVPXA-", "Work (old)": "work__old_", "  ": "", "$Junk": "", strings.Repeat("x", 300): "",
	} {
		if got := labelKeyword(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestFlagKeywords(t *testing.T) {
	got := flagKeywords([]imap.Flag{imap.FlagSeen, imap.FlagFlagged, imap.FlagAnswered, imap.FlagDraft, "$Forwarded", imap.FlagDeleted, "$Junk", "ProjectX", `\Recent`})
	want := []string{"$seen", "$flagged", "$answered", "$draft", "$forwarded", "projectx"}
	if !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
}

func TestPlanFolder(t *testing.T) {
	for _, c := range []struct {
		list  imap.ListData
		gmail bool
		ok    bool
		place placement
		label bool
	}{
		{imap.ListData{Mailbox: "INBOX", Delim: '/'}, false, true, placement{Role: "inbox"}, false},
		{imap.ListData{Mailbox: "Sent Items", Delim: '/'}, false, true, placement{Role: "sent"}, false},
		{imap.ListData{Mailbox: "Archive", Delim: '.', Attrs: []imap.MailboxAttr{imap.MailboxAttrArchive}}, false, true, placement{Role: "archive"}, false},
		{imap.ListData{Mailbox: "INBOX.Work.Q1", Delim: '.'}, false, true, placement{Path: []string{"Work", "Q1"}}, false},
		{imap.ListData{Mailbox: "垃圾邮件", Delim: '/'}, false, true, placement{Role: "junk"}, false},
		{imap.ListData{Mailbox: "[Gmail]", Delim: '/', Attrs: []imap.MailboxAttr{imap.MailboxAttrNoSelect}}, true, false, placement{}, false},
		{imap.ListData{Mailbox: "[Gmail]/All Mail", Delim: '/', Attrs: []imap.MailboxAttr{imap.MailboxAttrAll}}, true, true, placement{Role: "archive"}, false},
		{imap.ListData{Mailbox: "[Gmail]/Starred", Delim: '/', Attrs: []imap.MailboxAttr{imap.MailboxAttrFlagged}}, true, false, placement{}, false},
		{imap.ListData{Mailbox: "[Gmail]/Sent Mail", Delim: '/'}, true, true, placement{Role: "sent"}, false},
		{imap.ListData{Mailbox: "Clients/Acme", Delim: '/'}, true, true, placement{Path: []string{"Clients", "Acme"}}, true},
	} {
		f, ok := planFolder(&c.list, c.gmail)
		if ok != c.ok || (ok && (f.Place.key() != c.place.key() || f.Label != c.label)) {
			t.Errorf("%s: %v %+v", c.list.Mailbox, ok, f)
		}
	}
}

const sampleMbox = "From 1234@xxx Tue Dec 01 09:00:00 +0000 2026\r\n" +
	"X-Gmail-Labels: Inbox,Opened\r\nFrom: Ana <ana@example.org>\r\nSubject: One\r\nMessage-ID: <one@example.org>\r\n\r\n" +
	"Hello\r\n>From the start\r\n>>From quoted\r\n\r\n" +
	"From 5678@xxx Wed Dec 02 10:30:00 2026\r\n" +
	"Subject: Two\r\n\r\nSecond\r\n"

func scanAll(t *testing.T, r io.Reader, offset int64) []*mboxMessage {
	t.Helper()
	sc := newMboxScanner(r, offset, 1<<20)
	var out []*mboxMessage
	for {
		m, err := sc.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
}

func TestMboxScanner(t *testing.T) {
	msgs := scanAll(t, strings.NewReader(sampleMbox), 0)
	if len(msgs) != 2 {
		t.Fatalf("%d messages", len(msgs))
	}
	if got := string(msgs[0].Raw); !strings.HasSuffix(got, "Hello\r\nFrom the start\r\n>From quoted\r\n") {
		t.Errorf("first: %q", got)
	}
	if !msgs[0].From.Equal(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)) || msgs[1].From.IsZero() {
		t.Errorf("dates: %v %v", msgs[0].From, msgs[1].From)
	}
	if string(msgs[1].Raw) != "Subject: Two\r\n\r\nSecond\r\n" || msgs[1].End != int64(len(sampleMbox)) {
		t.Errorf("second: %q end %d", msgs[1].Raw, msgs[1].End)
	}
	// Resuming at a message's end reads the rest.
	rest := scanAll(t, strings.NewReader(sampleMbox[msgs[0].End:]), msgs[0].End)
	if len(rest) != 1 || string(rest[0].Raw) != string(msgs[1].Raw) || rest[0].End != msgs[1].End {
		t.Errorf("resume: %+v", rest)
	}
	if l := gmailHeader(msgs[0].Raw); l == nil || l.Place.Role != "inbox" {
		t.Errorf("labels: %+v", l)
	}
	if gmailHeader(msgs[1].Raw) != nil {
		t.Error("labels on a message without them")
	}

	// Too large: skipped whole, the next message still read.
	big := "From a Tue Dec 01 09:00:00 2026\n" + strings.Repeat("x", 2000) + "\n\nFrom b Tue Dec 01 09:00:00 2026\nSubject: ok\n\nok\n"
	sc := newMboxScanner(strings.NewReader(big), 0, 1000)
	m1, _ := sc.Next()
	m2, _ := sc.Next()
	if !m1.TooLarge || m1.Raw != nil || m2 == nil || string(m2.Raw) != "Subject: ok\n\nok\n" {
		t.Errorf("too large: %+v %+v", m1, m2)
	}
	// Long lines are read whole.
	long := "From a Tue Dec 01 09:00:00 2026\nSubject: x\n\n" + strings.Repeat("y", 600<<10) + "\n"
	if msgs := scanAll(t, strings.NewReader(long), 0); len(msgs) != 1 || len(msgs[0].Raw) != len(long)-32 {
		t.Errorf("long line: %d", len(msgs[0].Raw))
	}
	if _, err := newMboxScanner(strings.NewReader("\n\nSubject: not mbox\n"), 0, 100).Next(); !errors.Is(err, errNotMbox) {
		t.Errorf("not mbox: %v", err)
	}
	if _, err := newMboxScanner(strings.NewReader(""), 0, 100).Next(); !errors.Is(err, io.EOF) {
		t.Errorf("empty: %v", err)
	}
}

// Text lines that start with "From " are not separators, even when the app
// that wrote the file did not quote them.
func TestMboxUnquotedFrom(t *testing.T) {
	one := "Subject: One\n\nFrom Goog=\nle Cloud <http://example.org>\n\n" +
		"From our blog\nhttps://example.org/a\n\nFrom today: more\nNote: this is text\n"
	for name, seps := range map[string][2]string{
		"dated":        {"From a@x Tue Dec  1 09:00:00 2026\n", "From b@x Wed Dec 02 10:30:00 +0000 2026\n"},
		"named zone":   {"From a@x Tue Dec  1 09:00:00 UTC 2026\n", "From b@x Wed Dec  2 10:30:00 2026 +0100\n"},
		"odd senders":  {"From Tue Dec  1 09:00:00 2026\n", "From Ana B Wed Dec  2 10:30:00 2026\n"},
		"windows line": {"From - Tue Dec 01 09:00:00 2026\r\n", "From - Wed Dec 02 10:30:00 2026\r\n"},
	} {
		msgs := scanAll(t, strings.NewReader(seps[0]+one+"\n"+seps[1]+"Subject: Two\n\nx\n"), 0)
		if len(msgs) != 2 || string(msgs[0].Raw) != one || string(msgs[1].Raw) != "Subject: Two\n\nx\n" {
			t.Errorf("%s: %d messages, first %q", name, len(msgs), msgs[0].Raw)
		} else if msgs[0].From.IsZero() || msgs[1].From.IsZero() {
			t.Errorf("%s: no date", name)
		}
	}

	// What the old splitting made of it, to find and replace.
	msgs := scanAll(t, strings.NewReader("From a@x Tue Dec  1 09:00:00 2026\n"+one+"\nFrom b@x Wed Dec  2 10:30:00 2026\nSubject: Two\n\n>From x\n"), 0)
	want := []string{"Subject: One\n", "le Cloud <http://example.org>\n", "https://example.org/a\n", "Note: this is text\n"}
	if !slices.EqualFunc(msgs[0].Pieces, want, func(a []byte, b string) bool { return string(a) == b }) {
		t.Errorf("pieces: %q", msgs[0].Pieces)
	}
	if msgs[1].Pieces != nil {
		t.Errorf("pieces of a quoted line: %q", msgs[1].Pieces)
	}

	// Separators without dates: a blank line before and a header after.
	text := "Subject: One\n\nHello\nFrom me\nNote: text\n\nFrom our blog\nhttps://example.org/a\n"
	msgs = scanAll(t, strings.NewReader("From a@x\n"+text+"\nFrom b@x\nSubject: Two\n\nx\n"), 0)
	if len(msgs) != 2 || string(msgs[0].Raw) != text {
		t.Errorf("undated: %d messages, first %q", len(msgs), msgs[0].Raw)
	}
}

func TestPartsReader(t *testing.T) {
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	data := []byte(sampleMbox)
	var parts []part
	for i, chunk := range [][]byte{data[:10], data[10:100], data[100:]} {
		key := "p/" + string(rune('a'+i))
		if err := blobs.Put(ctx, key, bytes.NewReader(chunk), int64(len(chunk))); err != nil {
			t.Fatal(err)
		}
		parts = append(parts, part{Key: key, Size: int64(len(chunk))})
	}
	for _, off := range []int64{0, 5, 10, 57, 100, 150, int64(len(data))} {
		r := newPartsReader(ctx, blobs, parts, off)
		got, err := io.ReadAll(r)
		r.Close()
		if err != nil || !bytes.Equal(got, data[off:]) {
			t.Errorf("offset %d: %v %q", off, err, got)
		}
	}
}

func TestPartCount(t *testing.T) {
	for size, want := range map[int64]int{1: 1, PartSize: 1, PartSize + 1: 2, 3 * PartSize: 3} {
		if got := partCount(size); got != want {
			t.Errorf("%d: %d", size, got)
		}
	}
}
