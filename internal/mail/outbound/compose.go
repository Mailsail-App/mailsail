package outbound

import (
	"bytes"
	"crypto"
	"crypto/x509"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"strings"
	"time"

	gomail "github.com/emersion/go-message/mail"
	"github.com/emersion/go-msgauth/dkim"
)

// draft is a message ready to be turned into MIME.
type draft struct {
	From        *mail.Address
	To, Cc      []*mail.Address
	Subject     string
	Text, HTML  string
	MessageID   string // without brackets
	InReplyTo   string // without brackets
	References  []string
	Date        time.Time
	Attachments []AttachmentInput
	// Extra header fields, e.g. Auto-Submitted.
	Extra [][2]string
}

// build renders the draft as MIME with CRLF line endings: text only, text
// and HTML as alternatives, and attachments in a multipart/mixed.
func (d *draft) build() ([]byte, error) {
	var h gomail.Header
	h.SetDate(d.Date)
	h.SetAddressList("From", []*gomail.Address{{Name: d.From.Name, Address: d.From.Address}})
	if len(d.To) > 0 {
		h.SetAddressList("To", toGomail(d.To))
	}
	if len(d.Cc) > 0 {
		h.SetAddressList("Cc", toGomail(d.Cc))
	}
	h.SetSubject(d.Subject)
	h.SetMessageID(d.MessageID)
	if d.InReplyTo != "" {
		h.SetMsgIDList("In-Reply-To", []string{d.InReplyTo})
	}
	if len(d.References) > 0 {
		h.SetMsgIDList("References", d.References)
	}
	h.Set("MIME-Version", "1.0")
	for _, f := range d.Extra {
		h.Set(f[0], f[1])
	}

	text := normalizeNewlines(d.Text)
	html := normalizeNewlines(d.HTML)
	var buf bytes.Buffer
	switch {
	case len(d.Attachments) == 0 && html == "":
		h.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
		h.Set("Content-Transfer-Encoding", "quoted-printable")
		w, err := gomail.CreateSingleInlineWriter(&buf, h)
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(w, text); err != nil {
			return nil, err
		}
		if err := w.Close(); err != nil {
			return nil, err
		}
	case len(d.Attachments) == 0:
		w, err := gomail.CreateInlineWriter(&buf, h)
		if err != nil {
			return nil, err
		}
		if err := writeAlternatives(w, text, html); err != nil {
			return nil, err
		}
		if err := w.Close(); err != nil {
			return nil, err
		}
	default:
		mw, err := gomail.CreateWriter(&buf, h)
		if err != nil {
			return nil, err
		}
		iw, err := mw.CreateInline()
		if err != nil {
			return nil, err
		}
		if err := writeAlternatives(iw, text, html); err != nil {
			return nil, err
		}
		if err := iw.Close(); err != nil {
			return nil, err
		}
		for _, a := range d.Attachments {
			var ah gomail.AttachmentHeader
			ct := a.ContentType
			if _, _, err := mime.ParseMediaType(ct); err != nil || ct == "" {
				ct = "application/octet-stream"
			}
			ah.SetContentType(ct, nil)
			ah.SetFilename(a.Filename)
			ah.Set("Content-Transfer-Encoding", "base64")
			w, err := mw.CreateAttachment(ah)
			if err != nil {
				return nil, err
			}
			if _, err := w.Write(a.Content); err != nil {
				return nil, err
			}
			if err := w.Close(); err != nil {
				return nil, err
			}
		}
		if err := mw.Close(); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

// writeAlternatives writes the text part, and the HTML part when there is
// one, into an inline (multipart/alternative) writer.
func writeAlternatives(w *gomail.InlineWriter, text, html string) error {
	parts := [][2]string{{"text/plain", text}}
	if html != "" {
		parts = append(parts, [2]string{"text/html", html})
	}
	for _, p := range parts {
		var ih gomail.InlineHeader
		ih.SetContentType(p[0], map[string]string{"charset": "utf-8"})
		ih.Set("Content-Transfer-Encoding", "quoted-printable")
		pw, err := w.CreatePart(ih)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(pw, p[1]); err != nil {
			return err
		}
		if err := pw.Close(); err != nil {
			return err
		}
	}
	return nil
}

func toGomail(list []*mail.Address) []*gomail.Address {
	out := make([]*gomail.Address, len(list))
	for i, a := range list {
		out[i] = &gomail.Address{Name: a.Name, Address: a.Address}
	}
	return out
}

// normalizeNewlines makes every line end in CRLF on the wire: the
// quoted-printable encoder turns \n into CRLF.
func normalizeNewlines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// signedHeaders are the header fields covered by Mailsail's DKIM
// signature. From is listed twice so that a second From cannot be added
// without breaking the signature.
var signedHeaders = []string{
	"From", "From", "To", "Cc", "Subject", "Date", "Message-ID", "In-Reply-To", "References",
	"MIME-Version", "Content-Type", "Content-Transfer-Encoding",
}

// signDKIM signs raw with the domain's key (PKCS #8 DER).
func signDKIM(raw []byte, domain, selector string, pkcs8 []byte) ([]byte, error) {
	key, err := x509.ParsePKCS8PrivateKey(pkcs8)
	if err != nil {
		return nil, fmt.Errorf("dkim key: %w", err)
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("dkim key: unsupported type %T", key)
	}
	var out bytes.Buffer
	err = dkim.Sign(&out, bytes.NewReader(raw), &dkim.SignOptions{
		Domain: domain, Selector: selector, Signer: signer, HeaderKeys: signedHeaders,
		HeaderCanonicalization: dkim.CanonicalizationRelaxed, BodyCanonicalization: dkim.CanonicalizationRelaxed,
	})
	if err != nil {
		return nil, fmt.Errorf("dkim sign: %w", err)
	}
	return out.Bytes(), nil
}
