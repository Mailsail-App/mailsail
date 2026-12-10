package jmap

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/microcosm-cc/bluemonday"
	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
)

// HTML mail is shown in a sandboxed frame (no scripts, no forms) loaded
// from /jmap/render. The server strips scripts and event handlers, the
// frame's CSP forbids scripts and every remote load, and remote images
// are replaced until the reader asks for them; they are then fetched
// through /jmap/image, so the sender learns nothing about the reader.

var emailPolicy = func() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowElements("style", "center", "font", "span", "div", "u", "s", "small", "big", "hr", "section", "header", "footer")
	p.AllowAttrs("style", "class", "dir", "align", "valign", "width", "height", "bgcolor", "color", "title", "lang").Globally()
	p.AllowAttrs("face", "size").OnElements("font")
	p.AllowAttrs("border", "cellpadding", "cellspacing", "colspan", "rowspan", "nowrap").Globally()
	p.AllowDataURIImages()
	p.AllowURLSchemeWithCustomPolicy("cid", func(*url.URL) bool { return true })
	p.AllowURLSchemes("mailto", "http", "https", "tel")
	p.RequireNoReferrerOnLinks(true)
	p.AddTargetBlankToFullyQualifiedLinks(true)
	// <style> content is kept: the frame's CSP stops what CSS could load.
	p.AllowUnsafe(true)
	return p
}()

// blankImage replaces a blocked remote image.
const blankImage = "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7"

// renderOptions say how to rewrite images.
type renderOptions struct {
	showImages bool
	// cid maps Content-IDs to download URLs.
	cid map[string]string
	// proxy returns the proxied URL of a remote image.
	proxy func(string) string
}

// sanitizeEmailHTML cleans an HTML body and rewrites its images. It
// returns the HTML and how many remote images were blocked.
func sanitizeEmailHTML(src string, o renderOptions) (string, int) {
	clean := emailPolicy.Sanitize(src)
	doc, err := nethtml.Parse(strings.NewReader(clean))
	if err != nil {
		return html.EscapeString(src), 0
	}
	blocked := 0
	var walk func(n *nethtml.Node)
	walk = func(n *nethtml.Node) {
		if n.Type == nethtml.ElementNode {
			for i, a := range n.Attr {
				if n.DataAtom == atom.Img && a.Key == "src" {
					n.Attr[i].Val = rewriteImage(a.Val, o, &blocked)
				}
				if a.Key == "srcset" {
					n.Attr[i].Val = ""
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	var buf bytes.Buffer
	// Render the body's children only: the frame supplies its own page.
	body := findBody(doc)
	if body == nil {
		body = doc
	}
	for c := body.FirstChild; c != nil; c = c.NextSibling {
		_ = nethtml.Render(&buf, c)
	}
	// Styles bluemonday kept in <head> come back too.
	if head := findAtom(doc, atom.Head); head != nil {
		var hb bytes.Buffer
		for c := head.FirstChild; c != nil; c = c.NextSibling {
			if c.DataAtom == atom.Style {
				_ = nethtml.Render(&hb, c)
			}
		}
		return hb.String() + buf.String(), blocked
	}
	return buf.String(), blocked
}

func findAtom(n *nethtml.Node, a atom.Atom) *nethtml.Node {
	if n.Type == nethtml.ElementNode && n.DataAtom == a {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if f := findAtom(c, a); f != nil {
			return f
		}
	}
	return nil
}

func findBody(n *nethtml.Node) *nethtml.Node { return findAtom(n, atom.Body) }

func rewriteImage(src string, o renderOptions, blocked *int) string {
	src = strings.TrimSpace(src)
	lower := strings.ToLower(src)
	switch {
	case strings.HasPrefix(lower, "cid:"):
		id := strings.Trim(src[4:], "<>")
		if u, err := url.PathUnescape(id); err == nil {
			id = u
		}
		if dl, ok := o.cid[id]; ok {
			return dl
		}
		return blankImage
	case strings.HasPrefix(lower, "data:image/"):
		return src
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"), strings.HasPrefix(lower, "//"):
		if strings.HasPrefix(lower, "//") {
			src = "https:" + src
		}
		if o.showImages && o.proxy != nil {
			return o.proxy(src)
		}
		*blocked++
		return blankImage
	}
	return blankImage
}

var urlRe = regexp.MustCompile(`https?://[^\s<>"'()]+[^\s<>"'().,;:!?]`)

// textToHTML shows a plain-text body, with links.
func textToHTML(text string) string {
	var b strings.Builder
	last := 0
	for _, m := range urlRe.FindAllStringIndex(text, -1) {
		b.WriteString(html.EscapeString(text[last:m[0]]))
		u := text[m[0]:m[1]]
		fmt.Fprintf(&b, `<a href="%s" target="_blank" rel="noopener noreferrer">%s</a>`, html.EscapeString(u), html.EscapeString(u))
		last = m[1]
	}
	b.WriteString(html.EscapeString(text[last:]))
	return `<div class="ms-text">` + b.String() + `</div>`
}

const renderCSP = "default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; font-src data:; " +
	"frame-ancestors 'self'; base-uri 'none'; form-action 'none'; sandbox allow-same-origin allow-popups allow-popups-to-escape-sandbox"

const renderPage = `<!DOCTYPE html><html><head><meta charset="utf-8"><base target="_blank">
<meta name="mailsail-blocked-images" content="%d">
<style>html{color-scheme:light}body{margin:0;padding:16px;font:14px/1.5 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"Helvetica Neue",Arial,"PingFang SC","Microsoft YaHei",sans-serif;color:#1f2328;background:#fff;overflow-wrap:anywhere}
img{max-width:100%%;height:auto}table{max-width:100%%}pre{white-space:pre-wrap}.ms-text{white-space:pre-wrap;font-family:inherit}blockquote{margin:0 0 0 .8ex;border-left:2px solid #d0d7de;padding-left:1ex;color:#59636e}</style>
</head><body>%s</body></html>`

// render serves an email's body as a page for the reading-pane frame.
func (h *handler) render(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	accts, err := h.s.accountsFor(r.Context(), id)
	if err != nil {
		http.Error(w, "server error", 500)
		return
	}
	acctID, _ := uuid.Parse(chi.URLParam(r, "accountId"))
	a, ok := accts[acctID]
	emailID, err := uuid.Parse(chi.URLParam(r, "emailId"))
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	var rows map[uuid.UUID]emailRow
	var stored map[uuid.UUID]map[string]uuid.UUID
	err = h.s.store.TenantTx(r.Context(), a.TenantID, func(tx pgx.Tx) error {
		var err error
		if rows, err = loadEmails(r.Context(), tx, a.ID, []uuid.UUID{emailID}); err != nil {
			return err
		}
		stored, err = attachmentBlobs(r.Context(), tx, []uuid.UUID{emailID})
		return err
	})
	row, found := rows[emailID]
	if err != nil || !found {
		http.NotFound(w, r)
		return
	}
	raw, err := h.s.readStored(r.Context(), a.TenantID, row.BlobID)
	if err != nil {
		h.s.logger.ErrorContext(r.Context(), "jmap: render", "error", err)
		http.Error(w, "server error", 500)
		return
	}
	root := mailmime.Structure(raw)
	text, htmlParts, _ := bodyLists(root)
	cid := map[string]string{}
	for _, p := range root.Leaves() {
		if p.ContentID == "" {
			continue
		}
		blob := partBlobID(emailID, p.PartID)
		if b, ok := stored[emailID][p.PartID]; ok {
			blob = b.String()
		}
		name := p.Name
		if name == "" {
			name = "image"
		}
		cid[p.ContentID] = fmt.Sprintf("/jmap/download/%s/%s/%s?accept=%s&inline=1", a.ID, blob, url.PathEscape(name), url.QueryEscape(p.Type))
	}
	o := renderOptions{showImages: r.URL.Query().Get("images") == "1", cid: cid, proxy: func(u string) string {
		return "/jmap/image?u=" + url.QueryEscape(u) + "&s=" + h.s.signImage(id.UserID, u)
	}}
	var body strings.Builder
	blocked := 0
	usedHTML := false
	for _, p := range htmlParts {
		switch p.Type {
		case "text/html":
			out, n := sanitizeEmailHTML(string(p.Body), o)
			body.WriteString(out)
			blocked += n
			usedHTML = true
		case "text/plain":
			body.WriteString(textToHTML(string(p.Body)))
		default:
			if isInlineMediaType(p.Type) && strings.HasPrefix(p.Type, "image/") {
				if dl, ok := cid[p.ContentID]; ok && p.ContentID != "" {
					fmt.Fprintf(&body, `<p><img src="%s" alt=""></p>`, html.EscapeString(dl))
				}
			}
		}
	}
	if !usedHTML {
		body.Reset()
		for _, p := range text {
			if p.Type == "text/plain" {
				body.WriteString(textToHTML(string(p.Body)))
			}
		}
	}
	hd := w.Header()
	hd.Set("Content-Type", "text/html; charset=utf-8")
	hd.Set("Content-Security-Policy", renderCSP)
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Referrer-Policy", "no-referrer")
	hd.Set("Cache-Control", "private, no-cache")
	fmt.Fprintf(w, renderPage, blocked, body.String())
}

func (s *Server) imageSecret() []byte {
	if len(s.imageKey) == 0 {
		k := make([]byte, 32)
		_, _ = rand.Read(k)
		s.imageKey = k
	}
	return s.imageKey
}

func (s *Server) signImage(user uuid.UUID, u string) string {
	m := hmac.New(sha256.New, s.imageSecret())
	m.Write([]byte(user.String() + "\x00" + u))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:18])
}

const maxImageBytes = 10 << 20

// imageClient fetches remote images and refuses to connect to private
// addresses, also after redirects.
var imageClient = &http.Client{
	Timeout: 15 * time.Second,
	Transport: &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout: 5 * time.Second,
			Control: func(_, address string, _ syscall.RawConn) error {
				host, _, err := net.SplitHostPort(address)
				if err != nil {
					return err
				}
				ip, err := netip.ParseAddr(host)
				if err != nil || !publicAddr(ip) {
					return errors.New("image proxy: address not allowed")
				}
				return nil
			},
		}).DialContext,
		MaxResponseHeaderBytes: 64 << 10,
		TLSHandshakeTimeout:    5 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
			return errors.New("too many redirects")
		}
		return nil
	},
}

// publicAddr is true for addresses on the public internet.
func publicAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),  // IETF protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"), // benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),   // reserved
	netip.MustParsePrefix("64:ff9b::/96"),  // NAT64
	netip.MustParsePrefix("2001:db8::/32"), // documentation
	netip.MustParsePrefix("fc00::/7"),      // unique local
}

func (h *handler) image(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	u := r.URL.Query().Get("u")
	sig := r.URL.Query().Get("s")
	if !hmac.Equal([]byte(sig), []byte(h.s.signImage(id.UserID, u))) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	target, err := url.Parse(u)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	if p := target.Port(); p != "" && p != "80" && p != "443" && h.s.images == nil {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; MailsailImageProxy/1.0)")
	req.Header.Set("Accept", "image/avif,image/webp,image/png,image/jpeg,image/gif,image/*;q=0.8")
	client := imageClient
	if h.s.images != nil {
		client = h.s.images
	}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "Bad gateway", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		http.Error(w, "Bad gateway", http.StatusBadGateway)
		return
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if !strings.HasPrefix(mt, "image/") || strings.Contains(mt, "svg") {
		http.Error(w, "Not an image", http.StatusUnsupportedMediaType)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil || len(data) > maxImageBytes {
		http.Error(w, "Bad gateway", http.StatusBadGateway)
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", mt)
	hd.Set("Content-Length", strconv.Itoa(len(data)))
	hd.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(data)
}
