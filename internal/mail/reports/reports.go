// Package reports reads the deliverability reports other mail systems send
// about a domain: DMARC aggregate reports (RFC 7489 §7.2, XML) and SMTP
// TLS reports (RFC 8460, JSON). Both usually arrive compressed (zip or
// gzip) as an attachment. Everything here distrusts its input: sizes are
// capped before and after decompression, and a report that does not parse
// is dropped, never shown as mail.
package reports

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
)

// Limits on a report's size. Real aggregate reports are a few KB to a few
// MB uncompressed; anything far beyond that is a mistake or an attack.
const (
	// MaxCompressed bounds one attachment as received.
	MaxCompressed = 10 << 20
	// MaxDecompressed bounds one report once decompressed.
	MaxDecompressed = 16 << 20
	// MaxTotal bounds all the reports of one message together.
	MaxTotal = 32 << 20
	// MaxRatio bounds how much a payload may expand: real XML compresses
	// about 10–30×; a zip bomb compresses millions of times.
	MaxRatio = 200
	// MaxPayloads bounds the reports read from one message.
	MaxPayloads = 5
	// MaxZipEntries bounds the files a zip may list before it is refused.
	MaxZipEntries = 10
)

// ErrTooLarge means a payload exceeded a size or ratio limit.
var ErrTooLarge = errors.New("reports: payload too large")

// Kind says which report a payload holds.
type Kind int

// Report kinds.
const (
	KindUnknown Kind = iota
	KindDMARC
	KindTLS
)

// Payload is one decompressed report document.
type Payload struct {
	Name string
	Data []byte
}

// Payloads finds the report documents in a raw message: zip, gzip, XML or
// JSON parts, decompressed. Parts that are not reports are skipped; a
// part that breaks a limit is an error.
func Payloads(raw []byte) ([]Payload, error) {
	var out []Payload
	total := 0
	for _, p := range mailmime.Structure(raw).Leaves() {
		if len(out) >= MaxPayloads {
			break
		}
		if !candidate(p.Type, p.Name) {
			continue
		}
		docs, err := Decompress(p.Name, p.Type, p.Body)
		if err != nil {
			return out, fmt.Errorf("part %s (%s): %w", p.PartID, p.Name, err)
		}
		for _, d := range docs {
			if total += len(d.Data); total > MaxTotal {
				return out, ErrTooLarge
			}
		}
		out = append(out, docs...)
	}
	if len(out) > MaxPayloads {
		out = out[:MaxPayloads]
	}
	return out, nil
}

func candidate(ctype, name string) bool {
	switch ctype {
	case "application/zip", "application/x-zip-compressed", "application/x-zip",
		"application/gzip", "application/x-gzip", "application/tlsrpt+gzip",
		"application/xml", "text/xml", "application/json", "application/tlsrpt+json":
		return true
	}
	n := strings.ToLower(name)
	for _, ext := range []string{".zip", ".gz", ".gzip", ".xml", ".json"} {
		if strings.HasSuffix(n, ext) {
			return true
		}
	}
	return false
}

// Decompress turns one attachment into report documents: a zip yields its
// XML or JSON files, gzip its content, and plain XML or JSON itself. The
// format is sniffed from the bytes, since senders mislabel it.
func Decompress(name, ctype string, data []byte) ([]Payload, error) {
	if len(data) > MaxCompressed {
		return nil, ErrTooLarge
	}
	switch {
	case bytes.HasPrefix(data, []byte("PK\x03\x04")):
		return unzip(data)
	case bytes.HasPrefix(data, []byte{0x1f, 0x8b}):
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		doc, err := readCapped(zr, len(data))
		if err != nil {
			return nil, err
		}
		return []Payload{{Name: strings.TrimSuffix(name, path.Ext(name)), Data: doc}}, nil
	default:
		trimmed := bytes.TrimSpace(data)
		if bytes.HasPrefix(trimmed, []byte("<")) || bytes.HasPrefix(trimmed, []byte("{")) {
			return []Payload{{Name: name, Data: data}}, nil
		}
		return nil, nil // not a report
	}
}

func unzip(data []byte) ([]Payload, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	if len(zr.File) > MaxZipEntries {
		return nil, ErrTooLarge
	}
	var out []Payload
	for _, f := range zr.File {
		n := strings.ToLower(f.Name)
		if f.FileInfo().IsDir() || !(strings.HasSuffix(n, ".xml") || strings.HasSuffix(n, ".json")) {
			continue
		}
		// The declared size can lie; readCapped enforces the real one.
		if f.UncompressedSize64 > MaxDecompressed {
			return nil, ErrTooLarge
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		doc, err := readCapped(rc, int(f.CompressedSize64)+1)
		rc.Close()
		if err != nil {
			return nil, err
		}
		out = append(out, Payload{Name: path.Base(f.Name), Data: doc})
		if len(out) >= MaxPayloads {
			break
		}
	}
	return out, nil
}

// readCapped reads a decompressing reader, refusing output larger than
// MaxDecompressed or more than MaxRatio times its compressed size.
func readCapped(r io.Reader, compressed int) ([]byte, error) {
	limit := min(MaxDecompressed, max(compressed, 1024)*MaxRatio)
	doc, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(doc) > limit {
		return nil, ErrTooLarge
	}
	return doc, nil
}

// Sniff says which kind of report a document is.
func Sniff(doc []byte) Kind {
	t := bytes.TrimSpace(bytes.TrimPrefix(doc, []byte("\xef\xbb\xbf")))
	switch {
	case bytes.HasPrefix(t, []byte("<")):
		return KindDMARC
	case bytes.HasPrefix(t, []byte("{")):
		return KindTLS
	}
	return KindUnknown
}

// The local parts at which every verified domain receives reports. The
// records Mailsail suggests point rua= at them; a mailbox or alias of the
// same address takes precedence.
const (
	DMARCLocal = "dmarc-reports"
	TLSLocal   = "tls-reports"
)

// Address kinds for Recipient.Report.
const (
	AddressDMARC = "dmarc"
	AddressTLS   = "tls"
)

// AddressKind says which reports a local part receives ("" for none).
func AddressKind(local string) string {
	switch strings.ToLower(local) {
	case DMARCLocal:
		return AddressDMARC
	case TLSLocal:
		return AddressTLS
	}
	return ""
}
