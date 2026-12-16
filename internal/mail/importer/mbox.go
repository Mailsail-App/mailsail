package importer

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/mailsail-app/mailsail/internal/storage"
)

// part is one uploaded piece of an mbox file.
type part struct {
	Key  string
	Size int64
}

// partsReader reads the parts as one stream, from offset on. Parts are
// opened one at a time, when reading reaches them.
type partsReader struct {
	ctx   context.Context
	blobs storage.Store
	parts []part
	cur   io.ReadCloser
	skip  int64 // bytes still to discard from the first opened part
}

func newPartsReader(ctx context.Context, blobs storage.Store, parts []part, offset int64) *partsReader {
	r := &partsReader{ctx: ctx, blobs: blobs}
	for i, p := range parts {
		if offset < p.Size {
			r.parts, r.skip = parts[i:], offset
			return r
		}
		offset -= p.Size
	}
	return r
}

func (r *partsReader) Read(b []byte) (int, error) {
	for {
		if r.cur == nil {
			if len(r.parts) == 0 {
				return 0, io.EOF
			}
			rc, err := r.blobs.Get(r.ctx, r.parts[0].Key)
			if err != nil {
				return 0, err
			}
			r.parts = r.parts[1:]
			if r.skip > 0 {
				if _, err := io.CopyN(io.Discard, rc, r.skip); err != nil {
					rc.Close()
					return 0, err
				}
				r.skip = 0
			}
			r.cur = rc
		}
		n, err := r.cur.Read(b)
		if errors.Is(err, io.EOF) {
			r.cur.Close()
			r.cur = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (r *partsReader) Close() error {
	if r.cur != nil {
		return r.cur.Close()
	}
	return nil
}

// errNotMbox means the file does not start like an mbox file.
var errNotMbox = errors.New("not an mbox file")

// mboxMessage is one message read from an mbox stream.
type mboxMessage struct {
	Raw []byte
	// From is the separator line's date, if it has one.
	From time.Time
	// TooLarge: the message was longer than the limit; Raw is empty.
	TooLarge bool
	// End is the stream offset just after the message: where the next
	// separator line starts.
	End int64
	// Pieces is what releases up to 0.0.22 made of the message, which took
	// every line starting with "From " for a separator: its cut-off start,
	// then the rest as messages of their own. Empty when it has no such line.
	Pieces [][]byte
}

// maxCuts is the most such lines looked at in one message.
const maxCuts = 10_000

// trimEnd drops the blank line before the next separator, which belongs
// to the mbox.
func trimEnd(raw []byte) []byte {
	switch {
	case bytes.HasSuffix(raw, []byte("\r\n\r\n")):
		return raw[:len(raw)-2]
	case bytes.HasSuffix(raw, []byte("\n\n")):
		return raw[:len(raw)-1]
	}
	return raw
}

// mboxScanner splits an mbox stream (mboxo or mboxrd, as Google Takeout
// writes it) into messages.
type mboxScanner struct {
	r   *bufio.Reader
	pos int64 // stream offset of the next unread byte
	// pending is the separator line read ahead, starting the next message.
	pending []byte
	// undated: the file's first separator line has no date, so the others
	// may have none either.
	undated bool
	max     int64
}

func newMboxScanner(r io.Reader, offset int64, max int64) *mboxScanner {
	return &mboxScanner{r: bufio.NewReaderSize(r, 256<<10), pos: offset, max: max}
}

// line reads one line, with its line ending. A line longer than the
// message limit is cut short (its message is too large anyway), so a
// file without line breaks cannot fill the memory.
func (m *mboxScanner) line() ([]byte, error) {
	var buf []byte
	for {
		chunk, err := m.r.ReadSlice('\n')
		m.pos += int64(len(chunk))
		if errors.Is(err, bufio.ErrBufferFull) {
			if int64(len(buf)) <= m.max {
				buf = append(buf, chunk...)
			}
			continue
		}
		if buf != nil {
			chunk = append(buf, chunk...)
		} else {
			chunk = bytes.Clone(chunk)
		}
		return chunk, err
	}
}

func isSeparator(l []byte) bool { return bytes.HasPrefix(l, []byte("From ")) }

// startsMessage reports whether l, read after the line before it, starts
// the next message. Many apps leave a "From " that starts a line of text
// as it is, so only a line ending in a date counts. In a file whose
// separators have no date, it must follow a blank line and come before a
// header field.
func (m *mboxScanner) startsMessage(l []byte, afterBlank bool) bool {
	if !isSeparator(l) {
		return false
	}
	if !separatorDate(l).IsZero() {
		return true
	}
	if !m.undated || !afterBlank {
		return false
	}
	next, _ := m.r.Peek(80) // fewer at the end of the file
	i := bytes.IndexByte(next, ':')
	return looksLikeHeader(next) && !bytes.HasPrefix(next[i:], []byte("://"))
}

// Next returns the next message, or io.EOF after the last.
func (m *mboxScanner) Next() (*mboxMessage, error) {
	sep := m.pending
	m.pending = nil
	if sep == nil {
		// Skip blank lines before the first separator.
		for {
			l, err := m.line()
			if len(l) > 0 && len(bytes.TrimSpace(l)) > 0 {
				sep = l
				break
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					return nil, io.EOF
				}
				return nil, err
			}
		}
		if !isSeparator(sep) {
			return nil, errNotMbox
		}
	}
	msg := &mboxMessage{From: separatorDate(sep)}
	if msg.From.IsZero() {
		m.undated = true
	}
	var body bytes.Buffer
	blank := false    // whether the line before was blank
	var cuts [][2]int // where in body its lines starting with "From " are
	for {
		start := m.pos
		l, err := m.line()
		if m.startsMessage(l, blank) {
			m.pending = l
			msg.End = start
			break
		}
		blank = len(bytes.TrimRight(l, "\r\n")) == 0
		if len(l) > 0 && !msg.TooLarge {
			if isSeparator(l) && len(cuts) <= maxCuts {
				cuts = append(cuts, [2]int{body.Len(), body.Len() + len(l)})
			}
			// mboxrd: ">From " (with any number of >) lost one >.
			if t := bytes.TrimLeft(l, ">"); len(t) < len(l) && bytes.HasPrefix(t, []byte("From ")) {
				l = l[1:]
			}
			if int64(body.Len()+len(l)) > m.max {
				msg.TooLarge = true
				body = bytes.Buffer{}
			} else {
				body.Write(l)
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return nil, err
			}
			msg.End = m.pos
			break
		}
	}
	if !msg.TooLarge {
		raw := body.Bytes()
		msg.Raw = trimEnd(raw)
		if len(cuts) > 0 && len(cuts) <= maxCuts {
			start := 0
			for _, c := range cuts {
				msg.Pieces = append(msg.Pieces, trimEnd(raw[start:c[0]]))
				start = c[1]
			}
			msg.Pieces = append(msg.Pieces, trimEnd(raw[start:]))
		}
	}
	return msg, nil
}

// separatorLayouts are the dates separator lines end in: asctime, with or
// without a zone, its fields separated by single spaces.
var separatorLayouts = []string{
	"Mon Jan 2 15:04:05 2006",
	"Mon Jan 2 15:04 2006",
	"Mon Jan 2 15:04:05 -0700 2006",
	"Mon Jan 2 15:04:05 MST 2006",
	"Mon Jan 2 15:04:05 2006 -0700",
}

// separatorDate reads the date at the end of a "From sender date" line.
// The sender may be missing or have spaces in it.
func separatorDate(l []byte) time.Time {
	if len(l) > 1000 {
		return time.Time{} // a long line of text
	}
	f := strings.Fields(string(l))
	for _, n := range []int{5, 6} {
		if len(f) <= n {
			break
		}
		s := strings.Join(f[len(f)-n:], " ")
		for _, layout := range separatorLayouts {
			if t, err := time.Parse(layout, s); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}
