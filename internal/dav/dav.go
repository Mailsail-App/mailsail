// Package dav serves CalDAV (RFC 4791) and CardDAV (RFC 6352) with WebDAV
// sync (RFC 6578), extended MKCOL (RFC 5689), service discovery (RFC 6764)
// and the scheduling properties of RFC 6638. Calendars and address books
// come from the calendar and contacts packages.
package dav

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/contacts"
	"github.com/mailsail-app/mailsail/internal/db"
)

// Prefix is where the DAV tree is served.
const Prefix = "/dav/"

var methods = []string{"PROPFIND", "PROPPATCH", "REPORT", "MKCALENDAR", "MKCOL", "MOVE", "COPY"}

func init() {
	for _, m := range methods {
		chi.RegisterMethod(m)
	}
}

// Options are what the handler needs from the rest of the server.
type Options struct {
	Auth     *auth.Service
	ClientIP func(*http.Request) string
}

// Handler serves the DAV tree.
type Handler struct {
	store     *db.Store
	calendars *calendar.Service
	contacts  *contacts.Service
	logger    *slog.Logger
	o         Options
	// Outbox answers scheduling POSTs (free-busy); nil refuses them.
	Outbox func(ctx context.Context, id *auth.Identity, body []byte) ([]byte, error)
}

func New(store *db.Store, cals *calendar.Service, cards *contacts.Service, logger *slog.Logger) *Handler {
	return &Handler{store: store, calendars: cals, contacts: cards, logger: logger}
}

// Mount adds the DAV routes and discovery.
func (h *Handler) Mount(r chi.Router, o Options) {
	h.o = o
	r.Handle("/dav", http.RedirectHandler(Prefix, http.StatusMovedPermanently))
	r.Handle("/dav/*", h)
	// Service discovery (RFC 6764): clients given only the host look here.
	for _, p := range []string{"/.well-known/caldav", "/.well-known/carddav"} {
		r.Handle(p, http.RedirectHandler(Prefix, http.StatusMovedPermanently))
	}
	// Some clients probe the site root for the principal and capabilities.
	r.Options("/", func(w http.ResponseWriter, _ *http.Request) { h.options(w) })
	// With methods on "/" registered, the router would answer the others
	// with 405; pages go on to the site as before.
	site := func(w http.ResponseWriter, req *http.Request) {
		if mx, ok := r.(interface{ NotFoundHandler() http.HandlerFunc }); ok {
			mx.NotFoundHandler().ServeHTTP(w, req)
			return
		}
		http.NotFound(w, req)
	}
	r.Get("/", site)
	r.Head("/", site)
	r.Post("/", site)
	r.MethodFunc("PROPFIND", "/", func(w http.ResponseWriter, req *http.Request) {
		req.URL.Path = Prefix
		h.ServeHTTP(w, req)
	})
}

type ctxKey struct{}

func identity(r *http.Request) *auth.Identity { return r.Context().Value(ctxKey{}).(*auth.Identity) }

// authenticate accepts an app password (Basic) or API key (Bearer).
func (h *Handler) authenticate(r *http.Request) (*auth.Identity, error) {
	m := auth.Meta{IP: h.o.ClientIP(r), UserAgent: r.UserAgent()}
	authz := r.Header.Get("Authorization")
	switch {
	case strings.HasPrefix(authz, "Basic "):
		user, pass, ok := r.BasicAuth()
		if !ok {
			return nil, apperr.ErrUnauthorized
		}
		return h.o.Auth.VerifyAppPassword(r.Context(), user, pass, m)
	case strings.HasPrefix(authz, "Bearer "):
		id, err := h.o.Auth.VerifyAPIKey(r.Context(), strings.TrimSpace(authz[len("Bearer "):]), m)
		if err != nil {
			return nil, err
		}
		// Mail-only keys do not reach calendars and contacts.
		if len(id.Scopes) > 0 {
			return nil, apperr.ErrForbidden
		}
		return id, nil
	}
	return nil, apperr.ErrUnauthorized
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	if r.Method == http.MethodOptions {
		h.options(w)
		return
	}
	id, err := h.authenticate(r)
	if err != nil {
		var ae *apperr.Error
		status := http.StatusUnauthorized
		if errors.As(err, &ae) && (ae.Status == http.StatusTooManyRequests || ae.Status == http.StatusForbidden) {
			status = ae.Status
		} else if !errors.As(err, &ae) {
			h.logger.ErrorContext(r.Context(), "dav: authenticate", "error", err)
			status = http.StatusInternalServerError
		}
		if status == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", `Basic realm="Mailsail", charset="UTF-8"`)
		}
		http.Error(w, http.StatusText(status), status)
		return
	}
	if id.WorkspaceReadOnly {
		switch r.Method {
		case "GET", "HEAD", "PROPFIND", "REPORT":
		default:
			http.Error(w, "This workspace is read-only.", http.StatusForbidden)
			return
		}
	}
	r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, id))
	res, err := h.resolve(r.Context(), id, r.URL.Path)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	switch r.Method {
	case "PROPFIND":
		err = h.propfind(w, r, res)
	case "PROPPATCH":
		err = h.proppatch(w, r, res)
	case "REPORT":
		err = h.report(w, r, res)
	case http.MethodGet, http.MethodHead:
		err = h.get(w, r, res)
	case http.MethodPut:
		err = h.put(w, r, res)
	case http.MethodDelete:
		err = h.delete(w, r, res)
	case "MKCALENDAR", "MKCOL":
		err = h.mkcol(w, r, res)
	case http.MethodPost:
		err = h.post(w, r, res)
	default:
		w.Header().Set("Allow", allow)
		http.Error(w, "Method not allowed.", http.StatusMethodNotAllowed)
		return
	}
	if err != nil {
		h.fail(w, r, err)
	}
}

const allow = "OPTIONS, GET, HEAD, PUT, DELETE, POST, PROPFIND, PROPPATCH, REPORT, MKCALENDAR, MKCOL"

func (h *Handler) options(w http.ResponseWriter) {
	w.Header().Set("DAV", "1, 3, access-control, calendar-access, addressbook, extended-mkcol, calendar-auto-schedule, calendar-no-timezone")
	w.Header().Set("Allow", allow)
	w.WriteHeader(http.StatusOK)
}

// fail answers an error with its WebDAV precondition where there is one.
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errBadXML) {
		http.Error(w, "The request body is not valid XML.", http.StatusBadRequest)
		return
	}
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		var mb *http.MaxBytesError
		if errors.As(err, &mb) {
			errorBody(w, http.StatusForbidden, caln("max-resource-size"))
			return
		}
		h.logger.ErrorContext(r.Context(), "dav: request failed", "method", r.Method, "error", err)
		http.Error(w, "Internal server error.", http.StatusInternalServerError)
		return
	}
	switch ae.Code {
	case "invalid_calendar_data", "uid_changed":
		errorBody(w, http.StatusForbidden, caln("valid-calendar-data"))
	case "unsupported_component":
		errorBody(w, http.StatusForbidden, caln("supported-calendar-component"))
	case "uid_conflict":
		if strings.HasPrefix(r.URL.Path, Prefix+"addressbooks/") {
			errorBody(w, http.StatusForbidden, cardn("no-uid-conflict"))
		} else {
			errorBody(w, http.StatusForbidden, caln("no-uid-conflict"))
		}
	case "object_too_large":
		errorBody(w, http.StatusForbidden, caln("max-resource-size"))
	case "contact_too_large":
		errorBody(w, http.StatusForbidden, cardn("max-resource-size"))
	case "invalid_address_data":
		errorBody(w, http.StatusForbidden, cardn("valid-address-data"))
	case "sync_token_expired":
		errorBody(w, http.StatusForbidden, dn("valid-sync-token"))
	case "calendar_read_only", "forbidden":
		errorBody(w, http.StatusForbidden, dn("need-privileges"))
	case "calendar_exists", "addressbook_exists":
		errorBody(w, http.StatusMethodNotAllowed, dn("resource-must-be-null"))
	default:
		http.Error(w, ae.Message, ae.Status)
	}
}

// Resource kinds.
type kind int

const (
	kRoot kind = iota
	kPrincipal
	kCalHome
	kCalendar
	kCalObject
	kInbox
	kOutbox
	kBookHome
	kBook
	kContact
	kNew // a name that does not exist yet, under parent
)

// resource is what a request path names.
type resource struct {
	kind  kind
	href  string
	user  principal
	cal   *calendar.Calendar
	book  *contacts.AddressBook
	name  string // object or new member name
	under kind   // for kNew: the parent's kind
	// segment is the calendar's path segment in the home.
	segment string
}

// principal is a user as the DAV tree shows them.
type principal struct {
	ID          uuid.UUID
	Email       string
	DisplayName string
	Addresses   []string
}

func principalHref(id uuid.UUID) string { return Prefix + "principals/" + id.String() + "/" }
func calHomeHref(id uuid.UUID) string   { return Prefix + "calendars/" + id.String() + "/" }
func bookHomeHref(id uuid.UUID) string  { return Prefix + "addressbooks/" + id.String() + "/" }

// calSegment is a calendar's segment in a user's home: its slug for the
// owner, "shared.<id>" for others.
func calSegment(c *calendar.Calendar, viewer uuid.UUID) string {
	if c.OwnerID == viewer {
		return c.Slug
	}
	return "shared." + c.ID.String()
}

func calHref(c *calendar.Calendar, viewer uuid.UUID) string {
	return calHomeHref(viewer) + url.PathEscape(calSegment(c, viewer)) + "/"
}

func bookHref(b *contacts.AddressBook, owner uuid.UUID) string {
	return bookHomeHref(owner) + url.PathEscape(b.Slug) + "/"
}

// lookupPrincipal loads a user of the caller's workspace.
func (h *Handler) lookupPrincipal(ctx context.Context, id *auth.Identity, userID uuid.UUID) (principal, error) {
	p := principal{ID: userID}
	err := h.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT email, display_name FROM users WHERE id = $1`, userID).Scan(&p.Email, &p.DisplayName); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return apperr.ErrNotFound
			}
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT b.address FROM mailboxes b JOIN mailbox_members m ON m.mailbox_id = b.id
			WHERE m.user_id = $1 AND b.type = 'personal' AND m.permission <> 'read' ORDER BY b.created_at`, userID)
		if err != nil {
			return err
		}
		addrs, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		p.Addresses = append([]string{p.Email}, addrs...)
		return nil
	})
	seen := map[string]bool{}
	uniq := p.Addresses[:0]
	for _, a := range p.Addresses {
		if !seen[a] {
			seen[a] = true
			uniq = append(uniq, a)
		}
	}
	p.Addresses = uniq
	return p, err
}

// resolve maps a request path to a resource the caller may see.
func (h *Handler) resolve(ctx context.Context, id *auth.Identity, p string) (*resource, error) {
	if !strings.HasPrefix(p, Prefix) {
		return nil, apperr.ErrNotFound
	}
	rest := strings.TrimPrefix(p, Prefix)
	trailing := strings.HasSuffix(rest, "/")
	segs := strings.Split(strings.Trim(rest, "/"), "/")
	if rest == "" || (len(segs) == 1 && segs[0] == "") {
		return &resource{kind: kRoot, href: Prefix}, nil
	}
	if len(segs) < 2 {
		return nil, apperr.ErrNotFound
	}
	userID, err := uuid.Parse(segs[1])
	if err != nil {
		return nil, apperr.ErrNotFound
	}
	// Principals of the caller's workspace are visible; homes only to their
	// owner.
	if segs[0] == "principals" {
		if len(segs) != 2 {
			return nil, apperr.ErrNotFound
		}
		pr, err := h.lookupPrincipal(ctx, id, userID)
		if err != nil {
			return nil, err
		}
		return &resource{kind: kPrincipal, href: principalHref(userID), user: pr}, nil
	}
	if userID != id.UserID {
		return nil, apperr.ErrNotFound
	}
	me := principal{ID: id.UserID, Email: id.Email, DisplayName: id.DisplayName}
	switch segs[0] {
	case "calendars":
		return h.resolveCalendar(ctx, id, me, segs[2:], trailing)
	case "addressbooks":
		return h.resolveBook(ctx, id, me, segs[2:], trailing)
	}
	return nil, apperr.ErrNotFound
}

func (h *Handler) resolveCalendar(ctx context.Context, id *auth.Identity, me principal, segs []string, trailing bool) (*resource, error) {
	home := calHomeHref(me.ID)
	if len(segs) == 0 {
		return &resource{kind: kCalHome, href: home, user: me}, nil
	}
	switch segs[0] {
	case "inbox":
		if len(segs) == 1 {
			return &resource{kind: kInbox, href: home + "inbox/", user: me}, nil
		}
		return nil, apperr.ErrNotFound
	case "outbox":
		if len(segs) == 1 {
			return &resource{kind: kOutbox, href: home + "outbox/", user: me}, nil
		}
		return nil, apperr.ErrNotFound
	}
	if len(segs) > 2 {
		return nil, apperr.ErrNotFound
	}
	cals, err := h.calendars.Calendars(ctx, id)
	if err != nil {
		return nil, err
	}
	var cal *calendar.Calendar
	for i := range cals {
		if calSegment(&cals[i], me.ID) == segs[0] {
			cal = &cals[i]
			break
		}
	}
	if cal == nil {
		if len(segs) == 1 {
			return &resource{kind: kNew, under: kCalHome, href: home + url.PathEscape(segs[0]) + "/", name: segs[0], user: me}, nil
		}
		return nil, apperr.ErrNotFound
	}
	res := &resource{kind: kCalendar, href: calHref(cal, me.ID), user: me, cal: cal, segment: segs[0]}
	if len(segs) == 2 && !trailing {
		res.kind, res.name, res.href = kCalObject, segs[1], res.href+url.PathEscape(segs[1])
	}
	return res, nil
}

func (h *Handler) resolveBook(ctx context.Context, id *auth.Identity, me principal, segs []string, trailing bool) (*resource, error) {
	home := bookHomeHref(me.ID)
	if len(segs) == 0 {
		return &resource{kind: kBookHome, href: home, user: me}, nil
	}
	if len(segs) > 2 {
		return nil, apperr.ErrNotFound
	}
	books, err := h.contacts.Books(ctx, id)
	if err != nil {
		return nil, err
	}
	var book *contacts.AddressBook
	for i := range books {
		if books[i].Slug == segs[0] {
			book = &books[i]
			break
		}
	}
	if book == nil {
		if len(segs) == 1 {
			return &resource{kind: kNew, under: kBookHome, href: home + url.PathEscape(segs[0]) + "/", name: segs[0], user: me}, nil
		}
		return nil, apperr.ErrNotFound
	}
	res := &resource{kind: kBook, href: bookHref(book, me.ID), user: me, book: book}
	if len(segs) == 2 && !trailing {
		res.kind, res.name, res.href = kContact, segs[1], res.href+url.PathEscape(segs[1])
	}
	return res, nil
}
