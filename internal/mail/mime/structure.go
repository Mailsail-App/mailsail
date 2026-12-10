package mime

import (
	"bytes"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/emersion/go-message"
)

// Part is one node of a message's MIME tree.
type Part struct {
	// PartID numbers leaves like Parse does ("1", "2.1"); it is empty for
	// multipart containers.
	PartID      string
	Header      message.Header
	Type        string // lower case, e.g. "text/plain"
	Params      map[string]string
	Disposition string // lower case; empty when absent
	Name        string // filename, cleaned
	ContentID   string // without angle brackets
	Language    []string
	Location    string
	// Body is the content with its transfer encoding removed (text is
	// converted to UTF-8). Empty for containers.
	Body []byte
	// EncodingProblem is set when text was not valid in its charset.
	EncodingProblem bool
	SubParts        []*Part
}

// Charset is the declared charset of a text part ("us-ascii" by default).
func (p *Part) Charset() string {
	if cs := p.Params["charset"]; cs != "" {
		return strings.ToLower(cs)
	}
	if strings.HasPrefix(p.Type, "text/") {
		return "us-ascii"
	}
	return ""
}

// Structure parses a message into its MIME tree, with the same repairs and
// limits as Parse. It returns the top-level header and the tree.
func Structure(raw []byte) (root *Part) {
	defer func() {
		if p := recover(); p != nil {
			root = &Part{PartID: "1", Type: "text/plain", Params: map[string]string{}, Body: raw}
		}
	}()
	raw = normalizeLineEndings(raw)
	raw, _ = repairHeader(raw, true)
	e, _ := message.Read(bytes.NewReader(raw))
	if e == nil {
		return &Part{PartID: "1", Type: "text/plain", Params: map[string]string{}, Body: raw}
	}
	s := &structWalker{}
	return s.walk(e, "", 0)
}

type structWalker struct {
	parts int
}

func (s *structWalker) walk(e *message.Entity, partID string, depth int) *Part {
	s.parts++
	mediaType, params := contentType(e.Header)
	p := &Part{Header: e.Header, Type: mediaType, Params: params}
	disp, _, _ := e.Header.ContentDisposition()
	p.Disposition = strings.ToLower(disp)
	p.Name = partFilename(e.Header, params)
	p.ContentID = strings.Trim(strings.TrimSpace(e.Header.Get("Content-Id")), "<>")
	p.Location = strings.TrimSpace(e.Header.Get("Content-Location"))
	if l := e.Header.Get("Content-Language"); l != "" {
		for _, x := range strings.Split(l, ",") {
			if x = strings.TrimSpace(x); x != "" {
				p.Language = append(p.Language, x)
			}
		}
	}
	if strings.HasPrefix(mediaType, "multipart/") && depth < maxDepth && s.parts <= maxParts {
		body, _ := io.ReadAll(e.Body)
		raws, _ := splitMultipart(body, params["boundary"])
		if raws != nil {
			for i, r := range raws {
				if s.parts >= maxParts {
					break
				}
				id := childID(partID, i+1)
				r, _ = repairHeader(r, false)
				child, _ := message.Read(bytes.NewReader(r))
				if child == nil {
					continue
				}
				p.SubParts = append(p.SubParts, s.walk(child, id, depth+1))
			}
			return p
		}
		// No usable boundary: the content is shown as text.
		p.Type = "text/plain"
		p.Body = body
	} else {
		p.Body, _ = io.ReadAll(e.Body)
	}
	p.PartID = partIDOrRoot(partID)
	if strings.HasPrefix(p.Type, "text/") && !utf8.Valid(p.Body) {
		w := &walker{msg: &Message{}}
		p.Body = []byte(w.decodeText(p.Body, params, p.PartID))
		p.EncodingProblem = true
	}
	return p
}

// Leaves returns every non-multipart part, depth first.
func (p *Part) Leaves() []*Part {
	if len(p.SubParts) == 0 && !strings.HasPrefix(p.Type, "multipart/") {
		return []*Part{p}
	}
	var out []*Part
	for _, c := range p.SubParts {
		out = append(out, c.Leaves()...)
	}
	return out
}

// Find returns the leaf with the given part id.
func (p *Part) Find(partID string) *Part {
	for _, l := range p.Leaves() {
		if l.PartID == partID {
			return l
		}
	}
	return nil
}

// DecodeHeader decodes RFC 2047 encoded words in a header value.
func DecodeHeader(v string) string { return collapseSpace(decodeHeader(v, "")) }

// ParseAddressList parses an address header value.
func ParseAddressList(v string) []Address { return parseAddresses(v, "") }

// ParseMessageIDs parses a list of message ids (without brackets).
func ParseMessageIDs(v string) []string { return msgIDs(v) }

// ParseDate parses a Date header value.
var ParseDate = parseDate
