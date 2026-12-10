package mime

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestParseHeaders(t *testing.T) {
	raw := "From: \"Zhang San\" <Zhang.San@Example.COM>\r\n" +
		"Sender: list@example.org\r\n" +
		"To: a@example.com, \"B, Person\" <b@example.com>\r\n" +
		"To: c@example.com\r\n" +
		"Cc: =?UTF-8?B?5p2O5Zub?= <li@example.com>\r\n" +
		"Bcc: hidden@example.com\r\n" +
		"Reply-To: replies@example.com\r\n" +
		"Subject: =?UTF-8?Q?Caf=C3=A9?= =?UTF-8?Q?_ok?=\r\n" +
		"Date: Thu, 10 Dec 2026 09:30:00 +0800 (CST)\r\n" +
		"Message-ID: <abc@example.com>\r\n" +
		"In-Reply-To: <parent@example.com>\r\n" +
		"References: <root@example.com>\r\n <parent@example.com>\r\n" +
		"\r\nhi\r\n"
	m := ParseBytes([]byte(raw))
	if m.Subject != "Café ok" {
		t.Errorf("subject %q", m.Subject)
	}
	if m.From == nil || m.From.Email != "zhang.san@example.com" || m.From.Name != "Zhang San" {
		t.Errorf("from %+v", m.From)
	}
	if m.Sender == nil || m.Sender.Email != "list@example.org" {
		t.Errorf("sender %+v", m.Sender)
	}
	if len(m.To) != 3 || m.To[1].Name != "B, Person" || m.To[2].Email != "c@example.com" {
		t.Errorf("to %+v", m.To)
	}
	if len(m.Cc) != 1 || m.Cc[0].Name != "李四" {
		t.Errorf("cc %+v", m.Cc)
	}
	if len(m.Bcc) != 1 || len(m.ReplyTo) != 1 {
		t.Errorf("bcc %+v reply-to %+v", m.Bcc, m.ReplyTo)
	}
	if want := time.Date(2026, 12, 10, 1, 30, 0, 0, time.UTC); !m.Date.Equal(want) {
		t.Errorf("date %v", m.Date)
	}
	if m.MessageID != "abc@example.com" || len(m.InReplyTo) != 1 || len(m.References) != 2 || m.References[0] != "root@example.com" {
		t.Errorf("ids %q %q %q", m.MessageID, m.InReplyTo, m.References)
	}
	if m.Text != "hi\n" {
		t.Errorf("text %q", m.Text)
	}
}

func TestParseLooseValues(t *testing.T) {
	raw := "From: broken address with someone@example.com inside\n" +
		"To: <a@example.com>;, b@example.com\n" +
		"Date: not a date\n" +
		"Message-ID: bare-id@example.com\n" +
		"Subject: =?x-unknown?Q?Hello_there?=\n\nbody\n"
	m := ParseBytes([]byte(raw))
	if m.From == nil || m.From.Email != "someone@example.com" {
		t.Errorf("from %+v", m.From)
	}
	if len(m.To) != 2 {
		t.Errorf("to %+v", m.To)
	}
	if !m.Date.IsZero() || !contains(m.Problems, "unparsable Date header") {
		t.Errorf("date %v problems %q", m.Date, m.Problems)
	}
	if m.MessageID != "bare-id@example.com" {
		t.Errorf("message id %q", m.MessageID)
	}
	if m.Subject != "Hello there" {
		t.Errorf("subject %q", m.Subject)
	}
}

func TestParseAttachmentsAndInline(t *testing.T) {
	raw := "Subject: files\nContent-Type: multipart/mixed; boundary=X\n\n" +
		"--X\nContent-Type: text/plain; charset=utf-8\n\nfirst\n" +
		"--X\nContent-Type: image/png\nContent-ID: <img1>\nContent-Transfer-Encoding: base64\n\naGVsbG8=\n" +
		"--X\nContent-Type: application/octet-stream; name=\"..\\\\..\\\\evil\\x01.exe\"\nContent-Disposition: attachment\n\nbinary\n" +
		"--X\nContent-Type: text/plain\nContent-Disposition: inline\n\nsecond\n" +
		"--X\nContent-Type: message/rfc822\n\nSubject: inner\n\ninner body\n" +
		"--X--\n"
	m := ParseBytes([]byte(raw))
	if !strings.Contains(m.Text, "first") || !strings.Contains(m.Text, "second") || strings.Contains(m.Text, "inner body") {
		t.Errorf("text %q", m.Text)
	}
	if len(m.Attachments) != 3 {
		t.Fatalf("attachments %+v", m.Attachments)
	}
	img := m.Attachments[0]
	if !img.Inline || img.ContentID != "img1" || string(img.Data) != "hello" || img.PartID != "2" {
		t.Errorf("image %+v", img)
	}
	exe := m.Attachments[1]
	if exe.Inline || strings.ContainsAny(exe.Filename, "\\/\x01") || !strings.HasSuffix(exe.Filename, ".exe") {
		t.Errorf("exe %+v", exe)
	}
	if m.Attachments[2].ContentType != "message/rfc822" {
		t.Errorf("rfc822 %+v", m.Attachments[2])
	}
}

func TestParseHTMLOnlyMakesText(t *testing.T) {
	raw := "Content-Type: text/html; charset=utf-8\n\n<html><head><style>x{}</style><script>alert(1)</script></head><body><p>Hello</p><p>World &amp; more</p><ul><li>one</li></ul></body></html>\n"
	m := ParseBytes([]byte(raw))
	if !strings.Contains(m.HTML, "<p>Hello</p>") {
		t.Errorf("html %q", m.HTML)
	}
	if strings.Contains(m.Text, "alert") || strings.Contains(m.Text, "x{}") || !strings.Contains(m.Text, "Hello\n") || !strings.Contains(m.Text, "World & more") {
		t.Errorf("text %q", m.Text)
	}
}

func TestParseCharsets(t *testing.T) {
	cases := []struct{ name, raw, want string }{
		{"latin1 fallback for invalid utf-8", "Content-Type: text/plain; charset=utf-8\n\ncaf\xe9\n", "café"},
		{"unknown charset label", "Content-Type: text/plain; charset=x-made-up\n\nplain ascii\n", "plain ascii"},
		{"gb2312 alias", "Content-Type: text/plain; charset=GB2312\n\n\xc4\xe3\xba\xc3\n", "你好"},
		{"cp1252 alias", "Content-Type: text/plain; charset=cp1252\n\n\x93quoted\x94\n", "“quoted”"},
		{"unknown transfer encoding", "Content-Type: text/plain\nContent-Transfer-Encoding: x-weird\n\nstill readable\n", "still readable"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if m := ParseBytes([]byte(c.raw)); !strings.Contains(m.Text, c.want) {
				t.Errorf("text %q, want %q", m.Text, c.want)
			}
		})
	}
}

func TestParseMalformed(t *testing.T) {
	cases := map[string]string{
		"empty":             "",
		"no header":         "just some text without a header\n",
		"no boundary":       "Content-Type: multipart/mixed\n\nbody text\n",
		"boundary missing":  "Content-Type: multipart/mixed; boundary=Q\n\nno parts here\n",
		"unterminated":      "Content-Type: multipart/mixed; boundary=Q\n\n--Q\n\nlast part\n",
		"bad base64":        "Content-Transfer-Encoding: base64\n\n!!!not base64!!!\n",
		"header only":       "Subject: x",
		"binary garbage":    "\x00\x01\x02\xff\xfe\n\n\x00",
		"leading blank":     "\n\nSubject: x\n\nbody\n",
		"mbox and bom":      "From someone Thu Jan  1 00:00:00 2026\n\xef\xbb\xbfSubject: hi\n\nbody\n",
		"continuation only": " folded\nSubject: x\n\nbody\n",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			m := ParseBytes([]byte(raw))
			if m == nil {
				t.Fatal("nil message")
			}
		})
	}
	m := ParseBytes([]byte("Content-Type: multipart/mixed; boundary=Q\n\n--Q\n\nlast part\n"))
	if !strings.Contains(m.Text, "last part") || !contains(m.Problems, "missing closing boundary") {
		t.Errorf("unterminated: text %q problems %q", m.Text, m.Problems)
	}
	m = ParseBytes([]byte("From someone Thu Jan  1 00:00:00 2026\n\xef\xbb\xbfSubject: hi\n\nbody\n"))
	if m.Subject != "hi" {
		t.Errorf("mbox subject %q", m.Subject)
	}
}

func TestParseDeepAndWide(t *testing.T) {
	inner := "Content-Type: text/plain\n\nbottom\n"
	for i := range 40 {
		b := "B" + strings.Repeat("x", i)
		inner = "Content-Type: multipart/mixed; boundary=\"" + b + "\"\n\n--" + b + "\n" + inner + "--" + b + "--\n"
	}
	m := ParseBytes([]byte(inner))
	if !contains(m.Problems, "too deep") {
		t.Errorf("deep: problems %q", m.Problems)
	}

	var wide bytes.Buffer
	wide.WriteString("Content-Type: multipart/mixed; boundary=W\n\n")
	for range maxParts + 50 {
		wide.WriteString("--W\nContent-Type: application/octet-stream\n\nx\n")
	}
	wide.WriteString("--W--\n")
	m = ParseBytes(wide.Bytes())
	if len(m.Attachments) > maxParts {
		t.Errorf("wide: %d attachments", len(m.Attachments))
	}
}

func TestParseReader(t *testing.T) {
	m, err := Parse(strings.NewReader("Subject: r\n\nx\n"))
	if err != nil || m.Subject != "r" {
		t.Fatalf("%v %+v", err, m)
	}
	if _, err := Parse(failingReader{}); err == nil {
		t.Fatal("want read error")
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestDecodeWordLoosely(t *testing.T) {
	cases := map[string]string{
		"=?NONE?B?VEVTVA=?=":    "TEST",
		"=?bogus?Q?caf=E9_ok?=": "café ok",
		"=?bogus?Q?a=ZZb?=":     "a=ZZb",
		"=?bogus?X?abc?=":       "=?bogus?X?abc?=",
		"=?bogus?B?***?=":       "=?bogus?B?***?=",
		"=?broken?=":            "=?broken?=",
	}
	for in, want := range cases {
		if got := decodeWordLoosely(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}

func TestSplitMultipart(t *testing.T) {
	parts, problems := splitMultipart([]byte("pre\n--b  \nA\n--b\nB\n--b--  \nepilogue"), "b")
	if len(parts) != 2 || string(parts[0]) != "A" || string(parts[1]) != "B" || len(problems) != 0 {
		t.Errorf("parts %q problems %q", parts, problems)
	}
	// A boundary ending in a space only matches exactly.
	parts, _ = splitMultipart([]byte("--b \nA\n--b\nstill A\n--b --\n"), "b ")
	if len(parts) != 1 || !strings.Contains(string(parts[0]), "still A") {
		t.Errorf("space boundary: %q", parts)
	}
	if parts, _ := splitMultipart([]byte("x"), ""); parts != nil {
		t.Error("empty boundary should fail")
	}
}

func contains(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
