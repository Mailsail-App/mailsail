package importer

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/mailsail-app/mailsail/internal/storage"
)

func TestKindOf(t *testing.T) {
	for _, c := range []struct {
		name, head, want string
	}{
		{"takeout.zip", "PK\x03\x04", "zip"},
		{"archive.bin", "PK\x03\x04", "zip"},
		{"All mail.mbox", "", "mbox"},
		{"export.txt", "From a@b Tue Mar 04 10:00:00 2025\n", "mbox"},
		{"note.EML", "", "eml"},
		{"message", "Received: from x\r\n", "eml"},
		{"Work.ics", "", "ics"},
		{"cal", "\ufeffBEGIN:VCALENDAR\r\n", "ics"},
		{"people", "begin:vcard\r\n", "vcf"},
		{"photo.jpg", "\xff\xd8\xff\xe0", ""},
		{"notes", "just some text", ""},
	} {
		if got := kindOf(c.name, []byte(c.head)); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.name, c.head, got, c.want)
		}
	}
}

func TestEntryAndDrivePath(t *testing.T) {
	for _, c := range []struct {
		name  string
		segs  []string
		drive []string
	}{
		{"Takeout/Drive/a/b.docx", []string{"Takeout", "Drive", "a", "b.docx"}, []string{"a", "b.docx"}},
		{"Drive/b.txt", []string{"Drive", "b.txt"}, []string{"b.txt"}},
		{`Takeout\Google Drive\x.pdf`, []string{"Takeout", "Google Drive", "x.pdf"}, []string{"x.pdf"}},
		{"Takeout/Mail/All.mbox", []string{"Takeout", "Mail", "All.mbox"}, nil},
		{"Other/Drive/x", []string{"Other", "Drive", "x"}, nil},
		{"Takeout/Drive/../x", nil, nil},
		{"__MACOSX/Takeout/._x", nil, nil},
		{"a/.DS_Store", nil, nil},
		{"./a//b", []string{"a", "b"}, nil},
	} {
		segs := entryPath(c.name)
		if !slices.Equal(segs, c.segs) {
			t.Errorf("%s: %q", c.name, segs)
			continue
		}
		if segs == nil {
			continue
		}
		if got := drivePath(segs); !slices.Equal(got, c.drive) || (got == nil) != (c.drive == nil) {
			t.Errorf("%s: drive %q", c.name, got)
		}
	}
}

func TestCalendarName(t *testing.T) {
	for _, c := range []struct{ file, data, want string }{
		{"Takeout/Calendar/Work.ics", "BEGIN:VCALENDAR\r\nX-WR-CALNAME:Team\\, Ops\r\nEND:VCALENDAR\r\n", "Team, Ops"},
		{"me@example.org.ics", "BEGIN:VCALENDAR\nBEGIN:VEVENT\nX-WR-CALNAME:no\nEND:VEVENT\n", "me@example.org"},
		{".ics", "", "Calendar"},
		{"x.ics", "X-WR-CALNAME:" + strings.Repeat("日", 100) + "\n", strings.Repeat("日", 66)},
	} {
		if got := calendarName(c.file, []byte(c.data)); got != c.want {
			t.Errorf("%s: %q", c.file, got)
		}
	}
}

func TestPartsAt(t *testing.T) {
	ctx := context.Background()
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("0123456789abcdefghij")
	var parts []part
	for i, p := range []string{"0123456", "789abcd", "efghij"} {
		key := "p" + string(rune('0'+i))
		if err := blobs.Put(ctx, key, strings.NewReader(p), int64(len(p))); err != nil {
			t.Fatal(err)
		}
		parts = append(parts, part{Key: key, Size: int64(len(p))})
	}
	// The section from 3 to 18.
	r := newPartsAt(ctx, blobs, parts, 3, 15)
	for _, c := range []struct {
		off, n int
		err    error
	}{{0, 15, nil}, {5, 4, nil}, {10, 10, io.EOF}, {15, 1, io.EOF}, {2, 9, nil}} {
		b := make([]byte, c.n)
		n, err := r.ReadAt(b, int64(c.off))
		want := data[3+c.off : min(3+c.off+c.n, 18)]
		if err != c.err || !bytes.Equal(b[:n], want) {
			t.Errorf("ReadAt(%d, %d) = %q, %v; want %q, %v", c.off, c.n, b[:n], err, want, c.err)
		}
	}
}

func TestMboxLongLine(t *testing.T) {
	// A line far longer than the message limit is not kept whole.
	src := "From a@b Tue Mar 04 10:00:00 2025\n" + strings.Repeat("x", 3000) + "\nFrom a@b Tue Mar 04 10:00:00 2025\nSubject: ok\n\nhi\n"
	sc := newMboxScanner(strings.NewReader(src), 0, 1000)
	m, err := sc.Next()
	if err != nil || !m.TooLarge {
		t.Fatalf("%+v %v", m, err)
	}
	if m, err := sc.Next(); err != nil || m.TooLarge || !strings.Contains(string(m.Raw), "Subject: ok") {
		t.Fatalf("%+v %v", m, err)
	}
}
