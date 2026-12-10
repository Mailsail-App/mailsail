// Package mime turns raw RFC 5322 messages into the fields Mailsail stores
// and indexes: decoded headers, a text and an HTML body, and attachments.
//
// Real-world mail is often malformed. Parse never panics and never fails on
// content: unknown charsets, broken encodings, bad boundaries and invalid
// headers degrade to the best text it can recover, with a note in Problems.
// It only returns an error when the input cannot be read at all.
package mime

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	stdmime "mime"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/charset"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/transform"
)

// Limits that keep a hostile message from exhausting memory or CPU.
const (
	maxDepth = 20   // nested multipart / message/rfc822 levels
	maxParts = 1000 // MIME parts in one message
)

// Address is a mailbox in a header field.
type Address struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email"`
}

// Attachment is a part that is not the body.
type Attachment struct {
	// PartID is the part's position, e.g. "2" or "1.2" (IMAP style).
	PartID      string
	Filename    string
	ContentType string
	ContentID   string // without angle brackets
	Inline      bool
	Data        []byte
}

// Message is a parsed message.
type Message struct {
	Subject    string
	From       *Address
	Sender     *Address
	To         []Address
	Cc         []Address
	Bcc        []Address
	ReplyTo    []Address
	Date       time.Time // zero when missing or unparsable
	MessageID  string    // without angle brackets
	InReplyTo  []string
	References []string

	// Text is the plain-text body; when the message only has HTML, it is
	// derived from it. HTML is the HTML body, unsanitized.
	Text string
	HTML string

	Attachments []Attachment
	Header      message.Header
	// Problems lists what had to be repaired or skipped.
	Problems []string
}

func init() {
	// Decode every charset golang.org/x/text knows, not just UTF-8/ASCII.
	message.CharsetReader = charsetReader
}

// charsetReader extends go-message's table with labels seen in the wild.
func charsetReader(label string, input io.Reader) (io.Reader, error) {
	l := strings.Trim(strings.ToLower(strings.TrimSpace(label)), `"'`)
	switch l {
	case "", "us-ascii", "ascii", "ansi_x3.4-1968", "utf-8", "utf8", "unicode-1-1-utf-8", "x-unknown", "unknown", "default":
		// Pass the bytes through: invalid UTF-8 is repaired by decodeText,
		// which can still recognise Windows-1252 text mislabelled as UTF-8.
		return input, nil
	case "gb2312", "x-gbk", "cp936", "euc-cn", "chinese":
		l = "gbk"
	case "big5-hkscs", "x-big5", "cp950":
		l = "big5"
	case "ks_c_5601-1987", "ks_c_5601", "cp949":
		l = "euc-kr"
	case "x-sjis", "shift-jis", "sjis", "ms_kanji", "windows-31j", "cp932":
		l = "shift_jis"
	case "latin1", "latin-1", "l1", "iso8859-1", "iso_8859-1", "cp819":
		l = "iso-8859-1"
	case "cp1252", "x-cp1252", "windows1252":
		l = "windows-1252"
	}
	return charset.Reader(l, input)
}

// Parse reads a whole message.
func Parse(r io.Reader) (m *Message, err error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("mime: read message: %w", err)
	}
	return ParseBytes(raw), nil
}

// ParseBytes parses a message held in memory. It always returns a message.
func ParseBytes(raw []byte) (m *Message) {
	m = &Message{}
	defer func() {
		// A parser bug must not lose mail: fall back to the raw text.
		if p := recover(); p != nil {
			fallback := &Message{Subject: m.Subject, From: m.From, To: m.To, MessageID: m.MessageID, Header: m.Header, Date: m.Date}
			fallback.Problems = append(m.Problems, fmt.Sprintf("parser panic: %v", p))
			fallback.Text = toValidUTF8(string(raw))
			m = fallback
		}
	}()

	raw = normalizeLineEndings(raw)
	raw, fixes := repairHeader(raw, true)
	m.Problems = append(m.Problems, fixes...)
	e, err := message.Read(bytes.NewReader(raw))
	if e == nil {
		// Not even a header could be read: keep the bytes as text.
		m.Problems = append(m.Problems, fmt.Sprintf("unreadable message: %v", err))
		m.Text = toValidUTF8(string(raw))
		return m
	}
	if err != nil {
		m.Problems = append(m.Problems, err.Error())
	}
	m.Header = e.Header
	m.readHeader(e.Header)

	p := &walker{msg: m}
	p.walk(e, "", 0, false)
	if p.text.Len() > 0 {
		m.Text = strings.TrimRight(p.text.String(), "\r\n\t ") + "\n"
	}
	m.HTML = p.html
	if m.Text == "" && m.HTML != "" {
		m.Text = HTMLToText(m.HTML)
	}
	return m
}

func (m *Message) readHeader(h message.Header) {
	cs := headerCharset(h)
	m.Subject = collapseSpace(decodeHeader(h.Get("Subject"), cs))
	if from := parseAddresses(h.Get("From"), cs); len(from) > 0 {
		m.From = &from[0]
	}
	if sender := parseAddresses(h.Get("Sender"), cs); len(sender) > 0 {
		m.Sender = &sender[0]
	}
	m.To = parseAddresses(joinValues(h, "To"), cs)
	m.Cc = parseAddresses(joinValues(h, "Cc"), cs)
	m.Bcc = parseAddresses(joinValues(h, "Bcc"), cs)
	m.ReplyTo = parseAddresses(h.Get("Reply-To"), cs)
	if d := h.Get("Date"); d != "" {
		if t, err := parseDate(d); err == nil {
			m.Date = t // keeps the sender's offset (JMAP sentAt)
		} else {
			m.Problems = append(m.Problems, "unparsable Date header")
		}
	}
	if ids := msgIDs(h.Get("Message-Id")); len(ids) > 0 {
		m.MessageID = ids[0]
	}
	m.InReplyTo = msgIDs(h.Get("In-Reply-To"))
	m.References = msgIDs(joinValues(h, "References"))
}

// walker collects bodies and attachments from the MIME tree.
type walker struct {
	msg   *Message
	text  strings.Builder
	html  string
	parts int
}

func (w *walker) problem(format string, args ...any) {
	if len(w.msg.Problems) < 50 {
		w.msg.Problems = append(w.msg.Problems, fmt.Sprintf(format, args...))
	}
}

// walk visits one entity. inAttachment is true below a part that is itself
// an attachment (an attached message), whose contents are not the body.
func (w *walker) walk(e *message.Entity, partID string, depth int, inAttachment bool) {
	w.parts++
	if w.parts > maxParts {
		if w.parts == maxParts+1 {
			w.problem("too many MIME parts; the rest are ignored")
		}
		return
	}
	mediaType, params := contentType(e.Header)

	if strings.HasPrefix(mediaType, "multipart/") {
		if depth >= maxDepth {
			w.problem("MIME nesting too deep at part %q", partID)
			return
		}
		body, err := io.ReadAll(e.Body)
		if err != nil {
			w.problem("part %q: %v", partIDOrRoot(partID), err)
		}
		raws, problems := splitMultipart(body, params["boundary"])
		for _, p := range problems {
			w.problem("part %q: %s", partIDOrRoot(partID), p)
		}
		if raws == nil {
			// No usable boundary: show the content as text.
			e.Body = bytes.NewReader(body)
			w.leaf(e, partID, "text/plain", params, inAttachment)
			return
		}
		children := w.children(raws, partID)
		if mediaType == "multipart/alternative" && !inAttachment {
			w.alternative(children, partID, depth)
			return
		}
		for _, c := range children {
			w.walk(c.entity, c.id, depth+1, inAttachment)
		}
		return
	}
	w.leaf(e, partID, mediaType, params, inAttachment)
}

type child struct {
	entity *message.Entity
	id     string
}

func (w *walker) children(raws [][]byte, partID string) []child {
	out := make([]child, 0, len(raws))
	for i, raw := range raws {
		id := childID(partID, i+1)
		raw, fixes := repairHeader(raw, false)
		for _, f := range fixes {
			w.problem("part %q: %s", id, f)
		}
		p, err := message.Read(bytes.NewReader(raw))
		if p == nil {
			w.problem("part %q: %v", id, err)
			continue
		}
		if err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err) {
			w.problem("part %q: %v", id, err)
		}
		out = append(out, child{entity: p, id: id})
		if w.parts+len(out) > maxParts {
			break
		}
	}
	return out
}

// splitMultipart cuts a multipart body into its parts (header and body of
// each). It tolerates a missing close delimiter, trailing whitespace after
// delimiters and boundaries of any length; it returns nil when the boundary
// never occurs.
func splitMultipart(body []byte, boundary string) ([][]byte, []string) {
	if boundary == "" {
		return nil, []string{"multipart without a boundary"}
	}
	delim := []byte("--" + boundary)
	// A boundary may not end in a space (RFC 2046), so for normal
	// boundaries trailing whitespace on a delimiter line is padding. For
	// boundaries that do end in one, only exact lines count.
	trimmedOK := strings.TrimRight(boundary, " \t") == boundary
	var parts [][]byte
	var problems []string
	start := -1 // offset of the current part's first byte
	closed := false
	pos := 0
	for pos <= len(body) {
		end := bytes.IndexByte(body[pos:], '\n')
		lineEnd := len(body)
		next := len(body) + 1
		if end >= 0 {
			lineEnd = pos + end
			next = lineEnd + 1
		}
		line := bytes.TrimRight(body[pos:lineEnd], "\r")
		if !bytes.HasPrefix(line, delim) && trimmedOK {
			line = bytes.TrimRight(line, " \t")
		} else if bytes.HasPrefix(line, delim) && trimmedOK {
			line = bytes.TrimRight(line, " \t") // transport padding after the delimiter
		}
		if bytes.HasPrefix(line, delim) {
			rest := line[len(delim):]
			isClose := bytes.Equal(rest, []byte("--"))
			if len(rest) == 0 || isClose {
				if start >= 0 {
					// The line break before a delimiter belongs to it.
					partEnd := pos
					if partEnd > start && body[partEnd-1] == '\n' {
						partEnd--
					}
					parts = append(parts, body[start:partEnd])
				}
				start = next
				if isClose {
					closed = true
					break
				}
			}
		}
		pos = next
	}
	if start < 0 {
		return nil, []string{"boundary not found"}
	}
	if !closed {
		problems = append(problems, "missing closing boundary")
		if start <= len(body) {
			parts = append(parts, body[start:])
		}
	}
	if parts == nil {
		parts = [][]byte{}
	}
	return parts, problems
}

// alternative picks the best plain and HTML versions among equivalent parts.
func (w *walker) alternative(children []child, partID string, depth int) {
	var plain, html *child
	var other []child
	for i := range children {
		c := &children[i]
		mt, _ := contentType(c.entity.Header)
		if isAttachment(c.entity.Header, mt) {
			other = append(other, *c)
			continue
		}
		switch {
		case mt == "text/plain":
			plain = c
		case mt == "text/html":
			html = c
		case strings.HasPrefix(mt, "multipart/"):
			// e.g. multipart/related holding HTML plus images.
			sub := &walker{msg: w.msg, parts: w.parts}
			sub.walk(c.entity, c.id, depth+1, false)
			w.parts = sub.parts
			if sub.html != "" {
				w.html = sub.html
			}
			if sub.text.Len() > 0 && plain == nil {
				w.appendText(sub.text.String())
			}
		default:
			other = append(other, *c)
		}
	}
	if plain != nil {
		w.leaf(plain.entity, plain.id, "text/plain", nil, false)
	}
	if html != nil {
		saved := w.text.String()
		w.leaf(html.entity, html.id, "text/html", nil, false)
		// leaf appends HTML-only text when there is no plain body; inside an
		// alternative the plain version (if any) is the text body.
		if plain != nil {
			w.text.Reset()
			w.text.WriteString(saved)
		}
	}
	for _, c := range other {
		w.walk(c.entity, c.id, depth+1, false)
	}
}

func (w *walker) leaf(e *message.Entity, partID, mediaType string, params map[string]string, inAttachment bool) {
	body, err := io.ReadAll(e.Body)
	if err != nil {
		// Typically a broken base64/quoted-printable tail: keep what decoded.
		w.problem("part %q: %v", partIDOrRoot(partID), err)
	}
	if params == nil {
		_, params = contentType(e.Header)
	}

	if !inAttachment && !isAttachment(e.Header, mediaType) {
		switch mediaType {
		case "text/plain", "text/enriched", "text/richtext", "":
			if mediaType == "" || w.text.Len() == 0 || !looksLikeSignature(body) {
				w.appendText(w.decodeText(body, params, partID))
			}
			return
		case "text/html":
			html := w.decodeText(body, params, partID)
			if w.html == "" {
				w.html = html
			} else {
				w.html += "\n<hr>\n" + html
			}
			return
		}
	}

	filename := partFilename(e.Header, params)
	if mediaType == "message/rfc822" && filename == "" {
		filename = "message.eml"
	}
	cid := strings.Trim(strings.TrimSpace(e.Header.Get("Content-Id")), "<>")
	disp, _, _ := e.Header.ContentDisposition()
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	w.msg.Attachments = append(w.msg.Attachments, Attachment{
		PartID:      partIDOrRoot(partID),
		Filename:    filename,
		ContentType: mediaType,
		ContentID:   cid,
		Inline:      strings.EqualFold(disp, "inline") || (disp == "" && cid != ""),
		Data:        body,
	})
}

func (w *walker) appendText(s string) {
	if strings.TrimSpace(s) == "" {
		return
	}
	if w.text.Len() > 0 {
		w.text.WriteString("\n\n")
	}
	w.text.WriteString(s)
}

// decodeText returns the part's text as valid UTF-8. go-message has already
// applied the declared charset when it knew it; otherwise guess.
func (w *walker) decodeText(body []byte, params map[string]string, partID string) string {
	if utf8.Valid(body) {
		return string(body)
	}
	if cs := params["charset"]; cs != "" {
		if r, err := charsetReader(cs, bytes.NewReader(body)); err == nil {
			if out, err := io.ReadAll(r); err == nil && utf8.Valid(out) {
				return string(out)
			}
		}
	}
	w.problem("part %q: text is not valid in its declared charset; decoded as Windows-1252", partIDOrRoot(partID))
	return decodeWindows1252(body)
}

// looksLikeSignature is true for the tiny text parts mailing lists append.
func looksLikeSignature(b []byte) bool { return len(bytes.TrimSpace(b)) == 0 }

func childID(parent string, i int) string {
	if parent == "" {
		return strconv.Itoa(i)
	}
	return parent + "." + strconv.Itoa(i)
}

func partIDOrRoot(id string) string {
	if id == "" {
		return "1"
	}
	return id
}

func contentType(h message.Header) (string, map[string]string) {
	v := h.Get("Content-Type")
	if v == "" {
		return "text/plain", map[string]string{}
	}
	t, params, err := stdmime.ParseMediaType(v)
	if err != nil {
		// Salvage "text/html; charset=utf-8;;" and similar.
		t = strings.ToLower(strings.TrimSpace(strings.SplitN(v, ";", 2)[0]))
		params = map[string]string{}
		if m := charsetParam.FindStringSubmatch(v); m != nil {
			params["charset"] = m[1]
		}
		if m := boundaryParam.FindStringSubmatch(v); m != nil {
			params["boundary"] = m[1]
		}
		if !strings.Contains(t, "/") {
			t = "text/plain"
		}
	}
	t = strings.ToLower(t)
	if !strings.Contains(t, "/") {
		// RFC 2045 §5.2: a syntactically invalid Content-Type ("text",
		// "application-x-gzip") means text/plain.
		t = "text/plain"
	}
	return t, params
}

var (
	charsetParam  = regexp.MustCompile(`(?i)charset\s*=\s*"?([^";\s]+)`)
	boundaryParam = regexp.MustCompile(`(?i)boundary\s*=\s*"?([^";]+)`)
)

func isAttachment(h message.Header, mediaType string) bool {
	disp, _, err := h.ContentDisposition()
	if err == nil && strings.EqualFold(disp, "attachment") {
		return true
	}
	if !strings.HasPrefix(mediaType, "text/") && !strings.HasPrefix(mediaType, "multipart/") && mediaType != "" {
		return true
	}
	return false
}

func partFilename(h message.Header, ctParams map[string]string) string {
	if _, p, err := h.ContentDisposition(); err == nil && p["filename"] != "" {
		return cleanFilename(p["filename"])
	}
	if ctParams["name"] != "" {
		return cleanFilename(ctParams["name"])
	}
	// Malformed Content-Disposition: salvage filename="…" by hand.
	if m := filenameParam.FindStringSubmatch(h.Get("Content-Disposition")); m != nil {
		return cleanFilename(m[1])
	}
	return ""
}

var filenameParam = regexp.MustCompile(`(?i)filename\*?\s*=\s*"?([^";]+)`)

func cleanFilename(name string) string {
	name = decodeHeader(name, "")
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	// Never keep a path, only its last element.
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	return strings.TrimSpace(name)
}

var wordDecoder = &stdmime.WordDecoder{CharsetReader: charsetReader}

// decodeHeader decodes RFC 2047 encoded words and repairs raw 8-bit text.
func decodeHeader(v, fallbackCharset string) string {
	if v == "" {
		return ""
	}
	if !utf8.ValidString(v) {
		v = decode8bit([]byte(v), fallbackCharset)
	}
	if !strings.Contains(v, "=?") {
		return v
	}
	if out, err := wordDecoder.DecodeHeader(v); err == nil {
		if !encodedWord.MatchString(out) {
			return out
		}
		// The standard decoder leaves words it cannot decode (bad padding,
		// unknown charset) untouched; retry those below.
		v = out
	}
	// Some senders split one multi-byte character across encoded words or
	// put encoded words inside quotes; decode word by word.
	return encodedWord.ReplaceAllStringFunc(v, func(word string) string {
		if out, err := wordDecoder.Decode(word); err == nil {
			return out
		}
		return decodeWordLoosely(word)
	})
}

var encodedWord = regexp.MustCompile(`=\?[^?\s]+\?[bBqQ]\?[^?\s]*\?=`)

func decode8bit(b []byte, cs string) string {
	if cs != "" {
		if r, err := charsetReader(cs, bytes.NewReader(b)); err == nil {
			if out, err := io.ReadAll(r); err == nil && utf8.Valid(out) {
				return string(out)
			}
		}
	}
	return decodeWindows1252(b)
}

// headerCharset is the charset to assume for raw 8-bit header text: the one
// the body declares, which is what the sending client used.
func headerCharset(h message.Header) string {
	_, params := contentType(h)
	return params["charset"]
}

func decodeWindows1252(b []byte) string {
	out, _, err := transform.Bytes(charmap.Windows1252.NewDecoder(), b)
	if err != nil {
		return toValidUTF8(string(b))
	}
	return string(out)
}

func toValidUTF8(s string) string { return strings.ToValidUTF8(s, "�") }

func joinValues(h message.Header, key string) string {
	fields := h.Values(key)
	return strings.Join(fields, ", ")
}

func parseAddresses(v, cs string) []Address {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	if !utf8.ValidString(v) {
		v = decode8bit([]byte(v), cs)
	}
	parser := mail.AddressParser{WordDecoder: wordDecoder}
	if list, err := parser.ParseList(v); err == nil {
		out := make([]Address, 0, len(list))
		for _, a := range list {
			out = append(out, Address{Name: a.Name, Email: strings.ToLower(a.Address)})
		}
		return out
	}
	// Lenient fallback: parse each comma-separated item on its own, then
	// fall back to whatever looks like an address.
	var out []Address
	for _, item := range splitAddressList(v) {
		if a, err := parser.Parse(item); err == nil {
			out = append(out, Address{Name: a.Name, Email: strings.ToLower(a.Address)})
			continue
		}
		if m := looseAddress.FindString(item); m != "" {
			name := strings.TrimSpace(strings.Trim(strings.Replace(item, m, "", 1), ` "<>'`))
			out = append(out, Address{Name: decodeHeader(name, cs), Email: strings.ToLower(m)})
		}
	}
	return out
}

var looseAddress = regexp.MustCompile(`[^\s<>"',;:()\[\]]+@[^\s<>"',;:()\[\]]+`)

// splitAddressList splits on commas outside quotes and angle brackets.
func splitAddressList(v string) []string {
	var out []string
	var cur strings.Builder
	quoted, angle := false, 0
	for _, r := range v {
		switch {
		case r == '"':
			quoted = !quoted
		case r == '<' && !quoted:
			angle++
		case r == '>' && !quoted && angle > 0:
			angle--
		case (r == ',' || r == ';') && !quoted && angle == 0:
			out = append(out, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteRune(r)
	}
	return append(out, cur.String())
}

var dateLayouts = []string{
	"Mon, 2 Jan 2006 15:04:05 -0700",
	"Mon, 2 Jan 2006 15:04 -0700",
	"2 Jan 2006 15:04:05 -0700",
	"Mon, 2 Jan 2006 15:04:05 MST",
	"Mon, 2 Jan 06 15:04:05 -0700",
	"Mon, 2 Jan 2006 15:04:05",
	"Mon Jan 2 15:04:05 2006",
	"Mon Jan 2 15:04:05 MST 2006",
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02 15:04:05 -0700",
}

func parseDate(v string) (time.Time, error) {
	if t, err := mail.ParseDate(v); err == nil {
		return t, nil
	}
	// Strip comments such as "(PST)" and repeated spaces, then try more layouts.
	v = collapseSpace(dateComment.ReplaceAllString(v, ""))
	v = strings.TrimSuffix(strings.TrimSpace(v), ",")
	for _, layout := range dateLayouts {
		if t, err := time.Parse(layout, v); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New("unparsable date")
}

var dateComment = regexp.MustCompile(`\([^)]*\)`)

// msgIDs extracts message IDs from a Message-ID / References / In-Reply-To
// value, tolerating missing brackets and comments.
func msgIDs(v string) []string {
	if v == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || len(id) > 998 || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	if matches := bracketed.FindAllStringSubmatch(v, -1); matches != nil {
		for _, m := range matches {
			add(m[1])
		}
		return out
	}
	for _, f := range strings.Fields(v) {
		if strings.Contains(f, "@") {
			add(strings.Trim(f, "<>,;"))
		}
	}
	return out
}

var bracketed = regexp.MustCompile(`<([^<>\s]+)>`)

func collapseSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// normalizeLineEndings turns bare LF into CRLF-free LF consistently; the
// parser accepts LF and CRLF but mixed bare CR confuses boundary matching.
func normalizeLineEndings(raw []byte) []byte {
	if !bytes.Contains(raw, []byte("\r")) {
		return raw
	}
	var out bytes.Buffer
	out.Grow(len(raw))
	sc := bufio.NewReader(bytes.NewReader(raw))
	for {
		b, err := sc.ReadByte()
		if err != nil {
			break
		}
		if b == '\r' {
			if next, err := sc.Peek(1); err == nil && next[0] == '\n' {
				continue // CRLF → LF
			}
			b = '\n' // bare CR → LF
		}
		out.WriteByte(b)
	}
	return out.Bytes()
}

var headerField = regexp.MustCompile(`^([\x21-\x39\x3b-\x7e]+)[ \t]*:`)

// repairHeader makes the top-level header block parseable without losing
// fields: it drops an mbox "From " envelope line and a byte-order mark,
// removes stray spaces before colons, and when a line that is neither a
// field nor a continuation appears, treats it as the start of the body
// (inserting the missing blank line). Input uses LF line endings.
func repairHeader(raw []byte, topLevel bool) ([]byte, []string) {
	var fixes []string
	if !topLevel {
		if len(raw) == 0 || raw[0] == '\n' {
			return raw, nil // a part with no header fields
		}
		if headerField.Find(firstLine(raw)) == nil && raw[0] != ' ' && raw[0] != '\t' {
			return append([]byte("\n"), raw...), []string{"part without a header"}
		}
	}
	for {
		raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
		if !topLevel || !(bytes.HasPrefix(raw, []byte("From ")) || bytes.HasPrefix(raw, []byte(">From "))) {
			break
		}
		i := bytes.IndexByte(raw, '\n')
		if i < 0 {
			return raw, fixes
		}
		raw = raw[i+1:]
		fixes = append(fixes, "removed mbox From_ line")
	}
	// Leading blank lines would end the header before it starts.
	for topLevel && len(raw) > 0 && raw[0] == '\n' {
		raw = raw[1:]
	}

	var out bytes.Buffer
	out.Grow(len(raw) + 2)
	rest := raw
	fields := 0
	for len(rest) > 0 {
		i := bytes.IndexByte(rest, '\n')
		line := rest
		next := []byte(nil)
		if i >= 0 {
			line, next = rest[:i], rest[i+1:]
		}
		switch {
		case len(line) == 0 || (line[0] != ' ' && line[0] != '\t' && len(bytes.TrimSpace(line)) == 0):
			// End of header. (A whitespace-only line that starts with a
			// space is obsolete folding, handled below.)
			out.WriteString("\n")
			out.Write(next)
			return out.Bytes(), fixes
		case line[0] == ' ' || line[0] == '\t':
			if fields == 0 {
				line = bytes.TrimLeft(line, " \t") // nothing to continue
			}
			out.Write(line)
			out.WriteByte('\n')
		default:
			m := headerField.FindSubmatchIndex(line)
			if m == nil && fields > 0 && len(next) > 0 && (next[0] == ' ' || next[0] == '\t') && moreFieldsFollow(next) {
				// A broken fold inside the header ("To: Mary\n__\n  <m@x>"):
				// keep it as a continuation of the previous field.
				fixes = append(fixes, "repaired a broken header fold")
				out.WriteByte(' ')
				out.Write(line)
				out.WriteByte('\n')
				break
			}
			if m == nil {
				// Not a header field: the body started without a blank line.
				fixes = append(fixes, "header ended without a blank line")
				out.WriteString("\n")
				out.Write(rest)
				return out.Bytes(), fixes
			}
			fields++
			if m[3] != m[1]-1 {
				// "Subject : x" → "Subject: x"
				out.Write(line[:m[3]])
				out.Write(line[m[1]-1:])
			} else {
				out.Write(line)
			}
			out.WriteByte('\n')
		}
		if i < 0 {
			break
		}
		rest = next
	}
	return out.Bytes(), fixes
}

func firstLine(b []byte) []byte {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return b[:i]
	}
	return b
}

// moreFieldsFollow reports whether a well-formed header field appears in the
// next few lines before a blank line, i.e. the header has not ended yet.
func moreFieldsFollow(rest []byte) bool {
	for i := 0; i < 5 && len(rest) > 0; i++ {
		line := firstLine(rest)
		if len(bytes.TrimSpace(line)) == 0 {
			return false
		}
		if headerField.Match(line) {
			return true
		}
		if len(line) == len(rest) {
			return false
		}
		rest = rest[len(line)+1:]
	}
	return false
}

// decodeWordLoosely decodes an encoded word whose charset is unknown or
// bogus ("=?NONE?B?...?="): the payload is decoded and read as UTF-8, or
// Windows-1252 when it is not valid UTF-8.
func decodeWordLoosely(word string) string {
	parts := strings.SplitN(strings.TrimSuffix(strings.TrimPrefix(word, "=?"), "?="), "?", 3)
	if len(parts) != 3 {
		return word
	}
	var data []byte
	switch strings.ToUpper(parts[1]) {
	case "B":
		text := strings.TrimRight(parts[2], "=")
		d, err := base64.RawStdEncoding.DecodeString(text)
		if err != nil {
			return word
		}
		data = d
	case "Q":
		var b bytes.Buffer
		q := parts[2]
		for i := 0; i < len(q); i++ {
			switch {
			case q[i] == '_':
				b.WriteByte(' ')
			case q[i] == '=' && i+2 < len(q):
				if n, err := strconv.ParseUint(q[i+1:i+3], 16, 8); err == nil {
					b.WriteByte(byte(n))
					i += 2
					continue
				}
				b.WriteByte(q[i])
			default:
				b.WriteByte(q[i])
			}
		}
		data = b.Bytes()
	default:
		return word
	}
	if utf8.Valid(data) {
		return string(data)
	}
	return decodeWindows1252(data)
}
