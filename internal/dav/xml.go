package dav

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
)

// Namespaces.
const (
	nsDAV   = "DAV:"
	nsCal   = "urn:ietf:params:xml:ns:caldav"
	nsCard  = "urn:ietf:params:xml:ns:carddav"
	nsCS    = "http://calendarserver.org/ns/"
	nsApple = "http://apple.com/ns/ical/"
)

var prefixes = map[string]string{nsDAV: "d", nsCal: "cal", nsCard: "card", nsCS: "cs", nsApple: "ical"}

func dn(local string) xml.Name    { return xml.Name{Space: nsDAV, Local: local} }
func caln(local string) xml.Name  { return xml.Name{Space: nsCal, Local: local} }
func cardn(local string) xml.Name { return xml.Name{Space: nsCard, Local: local} }
func csn(local string) xml.Name   { return xml.Name{Space: nsCS, Local: local} }
func appn(local string) xml.Name  { return xml.Name{Space: nsApple, Local: local} }

// key writes a name as "{namespace}local", the form dead properties are
// stored under.
func key(n xml.Name) string { return "{" + n.Space + "}" + n.Local }

func parseKey(k string) xml.Name {
	if i := strings.IndexByte(k, '}'); strings.HasPrefix(k, "{") && i > 0 {
		return xml.Name{Space: k[1:i], Local: k[i+1:]}
	}
	return xml.Name{Local: k}
}

// node is a parsed request element.
type node struct {
	XMLName  xml.Name
	Attrs    []xml.Attr `xml:",any,attr"`
	Children []node     `xml:",any"`
	Text     string     `xml:",chardata"`
	// Inner is the element's content as sent, for dead properties.
	Inner string `xml:",innerxml"`
}

func (n *node) child(name xml.Name) *node {
	for i := range n.Children {
		if n.Children[i].XMLName == name {
			return &n.Children[i]
		}
	}
	return nil
}

func (n *node) attr(local string) string {
	for _, a := range n.Attrs {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// maxRequestBody bounds request XML.
const maxRequestBody = 1 << 20

var errBadXML = errors.New("bad XML")

// readXML reads a request body; an empty body gives nil.
func readXML(r *http.Request) (*node, error) {
	data, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBody+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxRequestBody {
		return nil, errBadXML
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	var n node
	if err := dec.Decode(&n); err != nil {
		return nil, fmt.Errorf("%w: %v", errBadXML, err)
	}
	return &n, nil
}

// out builds an XML response with fixed prefixes for known namespaces.
type out struct {
	bytes.Buffer
	extra map[string]string
}

func (o *out) prefix(ns string) (string, string) {
	if p, ok := prefixes[ns]; ok {
		return p, ""
	}
	if o.extra == nil {
		o.extra = map[string]string{}
	}
	p, ok := o.extra[ns]
	if !ok {
		p = fmt.Sprintf("x%d", len(o.extra))
		o.extra[ns] = p
	}
	return p, ns
}

// open writes a start tag; decl is set for namespaces without a fixed
// prefix, declared on the element itself.
func (o *out) open(n xml.Name) {
	if n.Space == "" {
		o.WriteString("<" + n.Local + ">")
		return
	}
	p, decl := o.prefix(n.Space)
	o.WriteString("<" + p + ":" + n.Local)
	if decl != "" {
		o.WriteString(` xmlns:` + p + `="`)
		_ = xml.EscapeText(o, []byte(decl))
		o.WriteString(`"`)
	}
	o.WriteString(">")
}

func (o *out) close(n xml.Name) {
	if n.Space == "" {
		o.WriteString("</" + n.Local + ">")
		return
	}
	p, _ := o.prefix(n.Space)
	o.WriteString("</" + p + ":" + n.Local + ">")
}

// empty writes <n/>.
func (o *out) empty(n xml.Name) {
	if n.Space == "" {
		o.WriteString("<" + n.Local + "/>")
		return
	}
	p, decl := o.prefix(n.Space)
	o.WriteString("<" + p + ":" + n.Local)
	if decl != "" {
		o.WriteString(` xmlns:` + p + `="`)
		_ = xml.EscapeText(o, []byte(decl))
		o.WriteString(`"`)
	}
	o.WriteString("/>")
}

func (o *out) text(s string) { _ = xml.EscapeText(o, []byte(s)) }

func (o *out) elem(n xml.Name, text string) {
	o.open(n)
	o.text(text)
	o.close(n)
}

// document wraps body (written with o) in the XML declaration and the
// fixed namespace declarations on the root element.
func document(root xml.Name, body func(o *out)) []byte {
	var o out
	body(&o)
	var doc bytes.Buffer
	doc.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	p := prefixes[root.Space]
	doc.WriteString("<" + p + ":" + root.Local)
	nss := make([]string, 0, len(prefixes))
	for ns := range prefixes {
		nss = append(nss, ns)
	}
	sort.Strings(nss)
	for _, ns := range nss {
		doc.WriteString(` xmlns:` + prefixes[ns] + `="` + ns + `"`)
	}
	doc.WriteString(">")
	doc.Write(o.Bytes())
	doc.WriteString("</" + p + ":" + root.Local + ">")
	return doc.Bytes()
}

func writeXML(w http.ResponseWriter, status int, data []byte) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// prop is one property value: its name and inner XML, written by fn.
type prop struct {
	name xml.Name
	fn   func(o *out)
}

// propstat groups properties with one status.
type propstat struct {
	status int
	props  []prop
}

// response is one <d:response> of a multistatus.
type response struct {
	href   string
	status int // for responses without properties (e.g. deleted in sync)
	stats  []propstat
	err    func(o *out)
}

func (o *out) response(r response) {
	o.open(dn("response"))
	o.elem(dn("href"), r.href)
	if r.status != 0 {
		o.elem(dn("status"), statusLine(r.status))
	}
	for _, ps := range r.stats {
		if len(ps.props) == 0 {
			continue
		}
		o.open(dn("propstat"))
		o.open(dn("prop"))
		for _, p := range ps.props {
			if p.fn == nil {
				o.empty(p.name)
				continue
			}
			o.open(p.name)
			p.fn(o)
			o.close(p.name)
		}
		o.close(dn("prop"))
		o.elem(dn("status"), statusLine(ps.status))
		o.close(dn("propstat"))
	}
	if r.err != nil {
		o.open(dn("error"))
		r.err(o)
		o.close(dn("error"))
	}
	o.close(dn("response"))
}

func statusLine(code int) string { return fmt.Sprintf("HTTP/1.1 %d %s", code, http.StatusText(code)) }

// multistatus writes a 207 response.
func multistatus(w http.ResponseWriter, list []response, after func(o *out)) {
	writeXML(w, http.StatusMultiStatus, document(dn("multistatus"), func(o *out) {
		for _, r := range list {
			o.response(r)
		}
		if after != nil {
			after(o)
		}
	}))
}

// errorBody writes a WebDAV <d:error> with one precondition element.
func errorBody(w http.ResponseWriter, status int, cond xml.Name) {
	writeXML(w, status, document(dn("error"), func(o *out) { o.empty(cond) }))
}
