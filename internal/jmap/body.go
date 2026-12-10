package jmap

import (
	"bytes"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-message"
	"github.com/google/uuid"

	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
)

// Blob ids. A stored blob (a raw message, an attachment, an upload) is
// named by its blobs row id. A part of a stored message that is not kept
// on its own (a text body) is "P<email id>_<part id with - for .>".

func partBlobID(emailID uuid.UUID, partID string) string {
	return "P" + emailID.String() + "_" + strings.ReplaceAll(partID, ".", "-")
}

func parsePartBlobID(id string) (uuid.UUID, string, bool) {
	if !strings.HasPrefix(id, "P") {
		return uuid.Nil, "", false
	}
	emailID, part, ok := strings.Cut(id[1:], "_")
	if !ok {
		return uuid.Nil, "", false
	}
	u, err := uuid.Parse(emailID)
	if err != nil || part == "" {
		return uuid.Nil, "", false
	}
	return u, strings.ReplaceAll(part, "-", "."), true
}

var bodyPartProps = []string{"partId", "blobId", "size", "headers", "name", "type", "charset", "disposition",
	"cid", "language", "location", "subParts"}

var defaultBodyProps = []string{"partId", "blobId", "size", "name", "type", "charset", "disposition", "cid",
	"language", "location"}

// partJSON renders an EmailBodyPart. stored maps part ids to blob ids of
// parts kept on their own (attachments).
func partJSON(p *mailmime.Part, emailID uuid.UUID, stored map[string]uuid.UUID, props map[string]bool) map[string]any {
	out := map[string]any{}
	isMulti := strings.HasPrefix(p.Type, "multipart/")
	if props["partId"] {
		if isMulti {
			out["partId"] = nil
		} else {
			out["partId"] = p.PartID
		}
	}
	if props["blobId"] {
		switch {
		case isMulti:
			out["blobId"] = nil
		case stored[p.PartID] != uuid.Nil:
			out["blobId"] = stored[p.PartID].String()
		default:
			out["blobId"] = partBlobID(emailID, p.PartID)
		}
	}
	if props["size"] {
		out["size"] = len(p.Body)
	}
	if props["headers"] {
		out["headers"] = rawHeaders(p.Header)
	}
	if props["name"] {
		out["name"] = nullable(p.Name)
	}
	if props["type"] {
		out["type"] = p.Type
	}
	if props["charset"] {
		if strings.HasPrefix(p.Type, "text/") {
			out["charset"] = p.Charset()
		} else {
			out["charset"] = nullable(p.Params["charset"])
		}
	}
	if props["disposition"] {
		out["disposition"] = nullable(p.Disposition)
	}
	if props["cid"] {
		out["cid"] = nullable(p.ContentID)
	}
	if props["language"] {
		if len(p.Language) == 0 {
			out["language"] = nil
		} else {
			out["language"] = p.Language
		}
	}
	if props["location"] {
		out["location"] = nullable(p.Location)
	}
	if props["subParts"] {
		if isMulti {
			subs := []any{}
			for _, c := range p.SubParts {
				subs = append(subs, partJSON(c, emailID, stored, props))
			}
			out["subParts"] = subs
		} else {
			out["subParts"] = nil
		}
	}
	for k := range props {
		if strings.HasPrefix(k, "header:") {
			out[k] = headerValue(p.Header, k)
		}
	}
	return out
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func isInlineMediaType(t string) bool {
	return strings.HasPrefix(t, "image/") || strings.HasPrefix(t, "audio/") || strings.HasPrefix(t, "video/")
}

// bodyLists sorts the leaves into textBody, htmlBody and attachments
// (RFC 8621 §4.1.4).
func bodyLists(root *mailmime.Part) (text, html, atts []*mailmime.Part) {
	text, html, atts = []*mailmime.Part{}, []*mailmime.Part{}, []*mailmime.Part{}
	parts := []*mailmime.Part{root}
	multiType := "mixed"
	if strings.HasPrefix(root.Type, "multipart/") {
		parts = root.SubParts
		multiType = strings.TrimPrefix(root.Type, "multipart/")
	}
	parseStructure(parts, multiType, multiType == "alternative", &html, &text, &atts)
	return text, html, atts
}

func parseStructure(parts []*mailmime.Part, multiType string, inAlternative bool, htmlBody, textBody, atts *[]*mailmime.Part) {
	textLength, htmlLength := -1, -1
	if textBody != nil {
		textLength = len(*textBody)
	}
	if htmlBody != nil {
		htmlLength = len(*htmlBody)
	}
	for i, p := range parts {
		isMulti := strings.HasPrefix(p.Type, "multipart/")
		isInline := p.Disposition != "attachment" &&
			(p.Type == "text/plain" || p.Type == "text/html" || isInlineMediaType(p.Type)) &&
			(i == 0 || (multiType != "related" && (isInlineMediaType(p.Type) || p.Name == "")))
		switch {
		case isMulti:
			sub := strings.TrimPrefix(p.Type, "multipart/")
			parseStructure(p.SubParts, sub, inAlternative || sub == "alternative", htmlBody, textBody, atts)
		case isInline:
			if multiType == "alternative" {
				switch p.Type {
				case "text/plain":
					if textBody != nil {
						*textBody = append(*textBody, p)
					}
				case "text/html":
					if htmlBody != nil {
						*htmlBody = append(*htmlBody, p)
					}
				default:
					*atts = append(*atts, p)
				}
				continue
			}
			tb, hb := textBody, htmlBody
			if inAlternative {
				if p.Type == "text/plain" {
					hb = nil
				}
				if p.Type == "text/html" {
					tb = nil
				}
			}
			if tb != nil {
				*tb = append(*tb, p)
			}
			if hb != nil {
				*hb = append(*hb, p)
			}
			if (tb == nil || hb == nil) && isInlineMediaType(p.Type) {
				*atts = append(*atts, p)
			}
		default:
			*atts = append(*atts, p)
		}
	}
	if multiType == "alternative" && textBody != nil && htmlBody != nil {
		if textLength == len(*textBody) && htmlLength != len(*htmlBody) {
			*textBody = append(*textBody, (*htmlBody)[htmlLength:]...)
		}
		if htmlLength == len(*htmlBody) && textLength != len(*textBody) {
			*htmlBody = append(*htmlBody, (*textBody)[textLength:]...)
		}
	}
}

// bodyValue is an EmailBodyValue.
type bodyValue struct {
	Value             string `json:"value"`
	IsEncodingProblem bool   `json:"isEncodingProblem"`
	IsTruncated       bool   `json:"isTruncated"`
}

func makeBodyValue(p *mailmime.Part, maxBytes int) bodyValue {
	v := bodyValue{Value: string(p.Body), IsEncodingProblem: p.EncodingProblem}
	if !utf8.ValidString(v.Value) {
		v.Value = strings.ToValidUTF8(v.Value, "�")
		v.IsEncodingProblem = true
	}
	v.Value = strings.ReplaceAll(v.Value, "\r\n", "\n")
	if maxBytes > 0 && len(v.Value) > maxBytes {
		cut := maxBytes
		for cut > 0 && !utf8.RuneStart(v.Value[cut]) {
			cut--
		}
		v.Value = v.Value[:cut]
		v.IsTruncated = true
	}
	return v
}

// rawHeaders lists header fields as {name, value} with raw values.
func rawHeaders(h message.Header) []map[string]string {
	out := []map[string]string{}
	fs := h.Fields()
	for fs.Next() {
		name, value := splitRawField(fs)
		out = append(out, map[string]string{"name": name, "value": value})
	}
	return out
}

func splitRawField(fs interface {
	Key() string
	Raw() ([]byte, error)
}) (string, string) {
	raw, err := fs.Raw()
	if err != nil {
		return fs.Key(), ""
	}
	name, value, ok := bytes.Cut(raw, []byte(":"))
	if !ok {
		return fs.Key(), ""
	}
	return string(name), strings.TrimRight(string(value), "\r\n")
}

// rawValues returns the raw values of one header field, in order.
func rawValues(h message.Header, name string) []string {
	var out []string
	fs := h.FieldsByKey(name)
	for fs.Next() {
		_, v := splitRawField(fs)
		out = append(out, v)
	}
	return out
}

// headerValue evaluates a "header:Name[:asForm][:all]" property.
func headerValue(h message.Header, prop string) any {
	parts := strings.Split(prop, ":")
	if len(parts) < 2 {
		return nil
	}
	name := parts[1]
	form, all := "Raw", false
	for _, p := range parts[2:] {
		switch {
		case p == "all":
			all = true
		case strings.HasPrefix(p, "as"):
			form = strings.TrimPrefix(p, "as")
		}
	}
	values := rawValues(h, name)
	conv := func(v string) any { return headerForm(v, form) }
	if all {
		out := []any{}
		for _, v := range values {
			out = append(out, conv(v))
		}
		return out
	}
	if len(values) == 0 {
		return nil
	}
	return conv(values[len(values)-1])
}

func unfold(v string) string {
	return strings.NewReplacer("\r\n", "", "\n", "").Replace(v)
}

var urlInBrackets = regexp.MustCompile(`<([^>]*)>`)

// headerForm converts a raw header value to one of the parsed forms of
// RFC 8621 §4.1.2.
func headerForm(raw, form string) any {
	switch form {
	case "Raw":
		return raw
	case "Text":
		return mailmime.DecodeHeader(strings.TrimSpace(unfold(raw)))
	case "Addresses":
		return addressesJSON(mailmime.ParseAddressList(unfold(raw)))
	case "GroupedAddresses":
		return []any{map[string]any{"name": nil, "addresses": addressesJSON(mailmime.ParseAddressList(unfold(raw)))}}
	case "MessageIds":
		ids := mailmime.ParseMessageIDs(unfold(raw))
		if len(ids) == 0 {
			return nil
		}
		return ids
	case "Date":
		t, err := mailmime.ParseDate(strings.TrimSpace(unfold(raw)))
		if err != nil {
			return nil
		}
		return jmapDate(t)
	case "URLs":
		ms := urlInBrackets.FindAllStringSubmatch(unfold(raw), -1)
		if ms == nil {
			return nil
		}
		out := []string{}
		for _, m := range ms {
			out = append(out, strings.TrimSpace(m[1]))
		}
		return out
	}
	return nil
}

type emailAddress struct {
	Name  *string `json:"name"`
	Email string  `json:"email"`
}

func addressesJSON(list []mailmime.Address) []emailAddress {
	out := make([]emailAddress, 0, len(list))
	for _, a := range list {
		var name *string
		if a.Name != "" {
			n := a.Name
			name = &n
		}
		out = append(out, emailAddress{Name: name, Email: a.Email})
	}
	return out
}

// utcDate formats a UTCDate.
func utcDate(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// jmapDate formats a Date, keeping the offset.
func jmapDate(t time.Time) string {
	if _, off := t.Zone(); off == 0 {
		return t.UTC().Format("2006-01-02T15:04:05Z")
	}
	return t.Format("2006-01-02T15:04:05-07:00")
}

// parseUTCDate reads a Date or UTCDate argument.
func parseUTCDate(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil
}

// validEmail checks the address of an EmailAddress given by a client.
func validEmail(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && strings.Contains(s, "@")
}
