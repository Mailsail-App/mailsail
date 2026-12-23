package jmap

// Sender pictures. Email/get's non-standard "avatar" property gives the
// picture to show next to a message's sender, or null for the client to
// draw initials. It is, in order:
//
//  1. the photo on one of the reader's own contacts with the From address;
//  2. the sender's brand logo from BIMI, when the message passed DMARC and
//     the sender's domain enforces DMARC (quarantine or reject). The mark
//     certificate (VMC/CMC) a record may point to is not checked.
//
// Both are served from this server, never by the client fetching the
// sender's URL, so senders learn nothing about who reads their mail. BIMI
// logos are SVG; they are rasterised here to PNG, so no sender SVG reaches
// a client and the apps need no SVG support.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // contact photos
	_ "image/jpeg"
	"image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-vcard"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
	"golang.org/x/sync/singleflight"

	"github.com/mailsail-app/mailsail/internal/mail/msgauth"
)

const (
	// avatarSize is the edge, in pixels, of a rasterised BIMI logo.
	avatarSize = 128
	// maxBIMISVG bounds a logo's size; BIMI asks for 32 KB at most.
	maxBIMISVG = 64 << 10
	// maxContactPhoto bounds the pixels of a contact photo we serve.
	maxContactPhoto = 4096 * 4096
	// bimiCacheSize bounds the cached domains.
	bimiCacheSize = 2000
)

// How long a BIMI lookup is kept: a logo, a domain without one, and a
// lookup that failed for reasons that may pass (DNS, the logo's server).
var (
	bimiFound   = 24 * time.Hour
	bimiMissing = 6 * time.Hour
	bimiFailed  = 15 * time.Minute
)

// TXTResolver is the DNS access BIMI needs; *net.Resolver satisfies it.
type TXTResolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// SetResolver replaces the resolver BIMI lookups use. For tests.
func (s *Server) SetResolver(r TXTResolver) { s.bimi.resolver = r }

// bimiCache holds rasterised logos by domain.
type bimiCache struct {
	resolver TXTResolver
	mu       sync.Mutex
	entries  map[string]bimiEntry
	group    singleflight.Group
}

type bimiEntry struct {
	png   []byte // nil: the domain has no usable logo
	until time.Time
}

func (c *bimiCache) get(domain string, now time.Time) (bimiEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[domain]
	if !ok || now.After(e.until) {
		return bimiEntry{}, false
	}
	return e, true
}

func (c *bimiCache) put(domain string, e bimiEntry, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]bimiEntry{}
	}
	if len(c.entries) >= bimiCacheSize {
		for d, old := range c.entries {
			if now.After(old.until) {
				delete(c.entries, d)
			}
		}
		// Still full: drop arbitrary entries (map order is random).
		for d := range c.entries {
			if len(c.entries) < bimiCacheSize {
				break
			}
			delete(c.entries, d)
		}
	}
	c.entries[domain] = e
}

// avatarInput is what picks a message's avatar.
type avatarInput struct {
	from        string
	dmarc       string
	dmarcPolicy string
}

// loadAvatars sets the avatar of each message for the reading user.
func (s *Server) loadAvatars(ctx context.Context, tx pgx.Tx, user uuid.UUID, rows map[uuid.UUID]emailRow) error {
	if len(rows) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(rows))
	senders := map[string]bool{}
	for id, r := range rows {
		ids = append(ids, id)
		if r.FromAddr != "" {
			senders[strings.ToLower(r.FromAddr)] = true
		}
	}
	in := map[uuid.UUID]avatarInput{}
	res, err := tx.Query(ctx, `SELECT id, dmarc, dmarc_policy FROM messages WHERE id = ANY ($1)`, ids)
	if err != nil {
		return err
	}
	for res.Next() {
		var id uuid.UUID
		var a avatarInput
		if err := res.Scan(&id, &a.dmarc, &a.dmarcPolicy); err != nil {
			res.Close()
			return err
		}
		in[id] = a
	}
	res.Close()
	if err := res.Err(); err != nil {
		return err
	}
	photos, err := contactPhotos(ctx, tx, user, senders)
	if err != nil {
		return err
	}
	for id, r := range rows {
		a := in[id]
		a.from = strings.ToLower(r.FromAddr)
		if u := s.avatarURL(user, a, photos); u != "" {
			r.Avatar = &u
			rows[id] = r
		}
	}
	return nil
}

// MessageAvatar is the avatar of one message for the given reader, for push
// previews; "" when there is none.
func (s *Server) MessageAvatar(ctx context.Context, tx pgx.Tx, user, message uuid.UUID) (string, error) {
	var a avatarInput
	err := tx.QueryRow(ctx, `SELECT lower(from_addr), dmarc, dmarc_policy FROM messages WHERE id = $1`, message).Scan(&a.from, &a.dmarc, &a.dmarcPolicy)
	if err != nil || a.from == "" {
		return "", err
	}
	photos, err := contactPhotos(ctx, tx, user, map[string]bool{a.from: true})
	if err != nil {
		return "", err
	}
	return s.avatarURL(user, a, photos), nil
}

func (s *Server) avatarURL(user uuid.UUID, a avatarInput, photos map[string]string) string {
	if a.from == "" {
		return ""
	}
	if u, ok := photos[a.from]; ok {
		return u
	}
	if d := bimiDomain(a); d != "" {
		return "/jmap/avatar/bimi/" + d + "?s=" + s.signImage(user, "bimi\x00"+d)
	}
	return ""
}

// bimiDomain is the domain whose logo may be shown for a message: the From
// domain, when the message passed DMARC under an enforcing policy.
func bimiDomain(a avatarInput) string {
	if a.dmarc != msgauth.Pass || (a.dmarcPolicy != "quarantine" && a.dmarcPolicy != "reject") {
		return ""
	}
	d := msgauth.DomainOf(a.from)
	if !validDomain(d) {
		return ""
	}
	return d
}

func validDomain(d string) bool {
	if len(d) == 0 || len(d) > 253 || !strings.Contains(d, ".") {
		return false
	}
	for _, label := range strings.Split(d, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') {
				return false
			}
		}
	}
	return true
}

// contactPhotos finds, among the user's own contacts, a photo for each of
// the given addresses, as the URL that serves it.
func contactPhotos(ctx context.Context, tx pgx.Tx, user uuid.UUID, senders map[string]bool) (map[string]string, error) {
	out := map[string]string{}
	if len(senders) == 0 {
		return out, nil
	}
	list := make([]string, 0, len(senders))
	for a := range senders {
		list = append(list, a)
	}
	// Only cards that mention a photo are read; the newest card wins.
	rows, err := tx.Query(ctx, `
		SELECT c.id, c.etag, c.vcard, c.emails FROM contacts c JOIN addressbooks b ON b.id = c.addressbook_id
		WHERE b.owner_id = $1 AND c.emails && $2 AND strpos(upper(c.vcard), 'PHOTO') > 0
		ORDER BY c.updated_at DESC`, user, list)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var etag, card string
		var emails []string
		if err := rows.Scan(&id, &etag, &card, &emails); err != nil {
			return nil, err
		}
		if _, _, err := cardPhoto(card); err != nil {
			continue
		}
		for _, e := range emails {
			if _, done := out[e]; senders[e] && !done {
				out[e] = "/jmap/avatar/contact/" + id.String() + "?v=" + url.QueryEscape(etag)
			}
		}
	}
	return out, rows.Err()
}

var errNoPhoto = errors.New("no usable photo")

// cardPhoto returns the image embedded in a vCard's PHOTO, in vCard 3
// (ENCODING=b) or vCard 4 (data: URI) form. Photos that are links are not
// fetched.
func cardPhoto(text string) ([]byte, string, error) {
	card, err := vcard.NewDecoder(strings.NewReader(text)).Decode()
	if err != nil {
		return nil, "", errNoPhoto
	}
	for _, f := range card[vcard.FieldPhoto] {
		var data []byte
		v := strings.TrimSpace(f.Value)
		switch {
		case strings.HasPrefix(strings.ToLower(v), "data:"):
			meta, payload, ok := strings.Cut(v[len("data:"):], ",")
			if !ok || !strings.HasSuffix(strings.ToLower(meta), ";base64") {
				continue
			}
			data, err = decodeBase64(payload)
		case strings.EqualFold(f.Params.Get("ENCODING"), "b") || strings.EqualFold(f.Params.Get("ENCODING"), "base64"):
			data, err = decodeBase64(v)
		default:
			continue
		}
		if err != nil {
			continue
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxContactPhoto {
			continue
		}
		return data, "image/" + format, nil
	}
	return nil, "", errNoPhoto
}

func decodeBase64(s string) ([]byte, error) {
	s = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, s)
	return base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
}

// avatarContact serves the photo on one of the user's contacts.
func (h *handler) avatarContact(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	cid, err := uuid.Parse(chi.URLParam(r, "contactId"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var card string
	err = h.s.store.TenantTx(r.Context(), id.TenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `SELECT c.vcard FROM contacts c JOIN addressbooks b ON b.id = c.addressbook_id
			WHERE c.id = $1 AND b.owner_id = $2`, cid, id.UserID).Scan(&card)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		avatarMissing(w)
		return
	}
	if err != nil {
		h.s.logger.ErrorContext(r.Context(), "jmap: contact photo", "error", err)
		http.Error(w, "Server error", http.StatusInternalServerError)
		return
	}
	data, typ, err := cardPhoto(card)
	if err != nil {
		avatarMissing(w)
		return
	}
	writeAvatar(w, data, typ)
}

// avatarBIMI serves a domain's BIMI logo as PNG. The URL is signed for the
// user, so only domains Email/get offered can be looked up.
func (h *handler) avatarBIMI(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	domain := chi.URLParam(r, "domain")
	sig := r.URL.Query().Get("s")
	if !validDomain(domain) || !hmac.Equal([]byte(sig), []byte(h.s.signImage(id.UserID, "bimi\x00"+domain))) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	data := h.s.bimiLogo(r.Context(), domain)
	if data == nil {
		avatarMissing(w)
		return
	}
	writeAvatar(w, data, "image/png")
}

func writeAvatar(w http.ResponseWriter, data []byte, typ string) {
	hd := w.Header()
	hd.Set("Content-Type", typ)
	hd.Set("Content-Length", strconv.Itoa(len(data)))
	hd.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(data)
}

// avatarMissing answers 404, cached for a while so clients do not ask
// again for every message from the same sender.
func avatarMissing(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.Error(w, "Not found", http.StatusNotFound)
}

// bimiLogo returns domain's logo as PNG, or nil.
func (s *Server) bimiLogo(ctx context.Context, domain string) []byte {
	if e, ok := s.bimi.get(domain, s.now()); ok {
		return e.png
	}
	v, _, _ := s.bimi.group.Do(domain, func() (any, error) {
		if e, ok := s.bimi.get(domain, s.now()); ok {
			return e.png, nil
		}
		// Detached from the request, so one reader giving up does not
		// fail the lookup for others waiting on it.
		lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		data, ttl, err := s.fetchBIMI(lctx, domain)
		if err != nil {
			s.logger.DebugContext(ctx, "jmap: bimi", "domain", domain, "error", err)
		}
		s.bimi.put(domain, bimiEntry{png: data, until: s.now().Add(ttl)}, s.now())
		return data, nil
	})
	data, _ := v.([]byte)
	return data
}

// fetchBIMI looks up and rasterises a domain's logo. It returns how long
// the answer may be kept.
func (s *Server) fetchBIMI(ctx context.Context, domain string) ([]byte, time.Duration, error) {
	logo, err := s.lookupBIMI(ctx, domain)
	if err != nil {
		return nil, bimiFailed, err
	}
	if logo == "" {
		return nil, bimiMissing, nil
	}
	svg, err := s.fetchSVG(ctx, logo)
	if err != nil {
		return nil, bimiFailed, err
	}
	data, err := rasterSVG(svg, avatarSize)
	if err != nil {
		return nil, bimiMissing, err
	}
	return data, bimiFound, nil
}

// lookupBIMI finds the logo URL of a domain's default BIMI record, falling
// back to its organisational domain. "" means there is none (or the
// domain declines to show one).
func (s *Server) lookupBIMI(ctx context.Context, domain string) (string, error) {
	r := s.bimi.resolver
	if r == nil {
		r = net.DefaultResolver
	}
	names := []string{domain}
	if org := msgauth.OrgDomain(domain); org != "" && org != domain {
		names = append(names, org)
	}
	for _, d := range names {
		txts, err := r.LookupTXT(ctx, "default._bimi."+d)
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			continue
		}
		if err != nil {
			return "", err
		}
		if rec, ok := parseBIMI(txts); ok {
			return rec, nil
		}
	}
	return "", nil
}

// parseBIMI picks the one BIMI record among TXT strings and returns its
// logo URL ("" when the record declines). ok is false when there is no
// record, or more than one.
func parseBIMI(txts []string) (logo string, ok bool) {
	var recs []string
	for _, t := range txts {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(t)), "v=bimi1") {
			recs = append(recs, t)
		}
	}
	if len(recs) != 1 {
		return "", false
	}
	tags := strings.Split(recs[0], ";")
	if v := strings.TrimSpace(tags[0]); !strings.EqualFold(strings.ReplaceAll(v, " ", ""), "v=BIMI1") {
		return "", false
	}
	for _, t := range tags[1:] {
		k, v, found := strings.Cut(t, "=")
		if !found || !strings.EqualFold(strings.TrimSpace(k), "l") {
			continue
		}
		// l= may list several URLs; the first HTTPS one is used.
		for _, u := range strings.Split(v, ",") {
			u = strings.TrimSpace(u)
			if p, err := url.Parse(u); err == nil && p.Scheme == "https" && p.Host != "" {
				return p.String(), true
			}
		}
		return "", true
	}
	return "", true
}

// fetchSVG downloads a logo through the guarded image client.
func (s *Server) fetchSVG(ctx context.Context, u string) ([]byte, error) {
	target, err := url.Parse(u)
	if err != nil || target.Scheme != "https" {
		return nil, errors.New("logo URL is not HTTPS")
	}
	if p := target.Port(); p != "" && p != "443" && s.images == nil {
		return nil, errors.New("logo URL uses another port")
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; MailsailImageProxy/1.0)")
	req.Header.Set("Accept", "image/svg+xml")
	client := imageClient
	if s.images != nil {
		client = s.images
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("logo server answered %d", resp.StatusCode)
	}
	if mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mt != "" && !strings.Contains(mt, "svg") && !strings.Contains(mt, "xml") && mt != "application/octet-stream" && mt != "text/plain" {
		return nil, fmt.Errorf("logo is %s", mt)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBIMISVG+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBIMISVG {
		return nil, errors.New("logo too large")
	}
	return data, nil
}

// rasterSVG draws an SVG into a size×size PNG, fitted and centred.
func rasterSVG(svg []byte, size int) (out []byte, err error) {
	defer func() {
		if p := recover(); p != nil {
			out, err = nil, fmt.Errorf("svg: %v", p)
		}
	}()
	if !bytes.Contains(bytes.ToLower(svg), []byte("<svg")) {
		return nil, errors.New("not an SVG")
	}
	icon, err := oksvg.ReadIconStream(bytes.NewReader(svg), oksvg.IgnoreErrorMode)
	if err != nil {
		return nil, err
	}
	vb := icon.ViewBox
	if vb.W <= 0 || vb.H <= 0 {
		return nil, errors.New("svg has no size")
	}
	scale := float64(size) / max(vb.W, vb.H)
	w, h := vb.W*scale, vb.H*scale
	icon.SetTarget((float64(size)-w)/2, (float64(size)-h)/2, w, h)
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	icon.Draw(rasterx.NewDasher(size, size, rasterx.NewScannerGV(size, size, img, img.Bounds())), 1)
	if blank(img) {
		return nil, errors.New("svg drew nothing")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func blank(img *image.RGBA) bool {
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0 {
			return false
		}
	}
	return true
}
