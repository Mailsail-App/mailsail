package dav

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/contacts"
)

// etagHeader reads an If-Match or If-None-Match value: "*" or the first
// entity tag, unquoted.
func etagHeader(v string) string {
	v = strings.TrimSpace(v)
	if v == "*" || v == "" {
		return v
	}
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = v[:i]
	}
	v = strings.TrimPrefix(strings.TrimSpace(v), "W/")
	return strings.Trim(v, `"`)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request, res *resource) error {
	ctx, id := r.Context(), identity(r)
	var body, etag, ctype string
	switch res.kind {
	case kCalObject:
		o, err := h.calendars.Object(ctx, id, res.cal.ID, res.name)
		if err != nil {
			return err
		}
		body, etag, ctype = o.ICS, o.ETag, "text/calendar; charset=utf-8"
	case kContact:
		c, err := h.contacts.Contact(ctx, id, res.book.ID, res.name)
		if err != nil {
			return err
		}
		body, etag, ctype = c.VCard, c.ETag, "text/vcard; charset=utf-8"
	case kNew:
		return apperr.ErrNotFound
	default:
		// Collections: a short note for people who open the URL.
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, "This is a Mailsail CalDAV/CardDAV address. Add it to a calendar or contacts app.\n")
		}
		return nil
	}
	if inm := r.Header.Get("If-None-Match"); inm != "" && etagHeader(inm) == etag {
		w.Header().Set("ETag", quoted(etag))
		w.WriteHeader(http.StatusNotModified)
		return nil
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("ETag", quoted(etag))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = io.WriteString(w, body)
	}
	return nil
}

func (h *Handler) put(w http.ResponseWriter, r *http.Request, res *resource) error {
	ctx, id := r.Context(), identity(r)
	limit := int64(calendar.MaxObjectBytes)
	if res.kind == kContact {
		limit = contacts.MaxCardBytes
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		return err
	}
	ifMatch, ifNone := etagHeader(r.Header.Get("If-Match")), etagHeader(r.Header.Get("If-None-Match"))
	var (
		etag    string
		created bool
	)
	switch res.kind {
	case kCalObject:
		if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(strings.ToLower(ct), "text/calendar") {
			errorBody(w, http.StatusUnsupportedMediaType, caln("supported-calendar-data"))
			return nil
		}
		var o calendar.Object
		o, created, err = h.calendars.Put(ctx, id, res.cal.ID, res.name, data, calendar.PutOptions{Conditions: calendar.Conditions{IfMatch: ifMatch, IfNoneMatch: ifNone}})
		etag = o.ETag
		// Scheduling may rewrite what was stored; only a stored-as-sent
		// object gets its ETag back (RFC 4791 5.3.4).
		if err == nil && o.ICS != string(data) {
			etag = ""
		}
	case kContact:
		if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(strings.ToLower(ct), "text/vcard") && !strings.HasPrefix(strings.ToLower(ct), "text/x-vcard") {
			errorBody(w, http.StatusUnsupportedMediaType, cardn("supported-address-data"))
			return nil
		}
		var c contacts.Contact
		c, created, err = h.contacts.Put(ctx, id, res.book.ID, res.name, data, contacts.Conditions{IfMatch: ifMatch, IfNoneMatch: ifNone})
		etag = c.ETag
	default:
		return apperr.New(http.StatusMethodNotAllowed, "method_not_allowed", "Only calendar objects and contacts can be written.")
	}
	if err != nil {
		return err
	}
	if etag != "" {
		w.Header().Set("ETag", quoted(etag))
	}
	if created {
		w.WriteHeader(http.StatusCreated)
	} else {
		w.WriteHeader(http.StatusNoContent)
	}
	return nil
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request, res *resource) error {
	ctx, id := r.Context(), identity(r)
	ifMatch := etagHeader(r.Header.Get("If-Match"))
	var err error
	switch res.kind {
	case kCalObject:
		err = h.calendars.DeleteObject(ctx, id, res.cal.ID, res.name, calendar.DeleteOptions{IfMatch: ifMatch})
	case kContact:
		err = h.contacts.Delete(ctx, id, res.book.ID, res.name, ifMatch)
	case kCalendar:
		err = h.calendars.Delete(ctx, id, res.cal.ID)
	case kBook:
		err = h.contacts.DeleteBook(ctx, id, res.book.ID)
	case kNew:
		err = apperr.ErrNotFound
	default:
		err = apperr.ErrForbidden
	}
	if err != nil {
		var ae *apperr.Error
		if errors.As(err, &ae) && (ae.Code == "default_calendar" || ae.Code == "default_addressbook") {
			errorBody(w, http.StatusForbidden, dn("need-privileges"))
			return nil
		}
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// mkcol creates a calendar (MKCALENDAR, or extended MKCOL with a calendar
// resourcetype) or an address book (extended MKCOL).
func (h *Handler) mkcol(w http.ResponseWriter, r *http.Request, res *resource) error {
	ctx, id := r.Context(), identity(r)
	if res.kind != kNew {
		errorBody(w, http.StatusMethodNotAllowed, dn("resource-must-be-null"))
		return nil
	}
	body, err := readXML(r)
	if err != nil {
		return err
	}
	var setProps []node
	isCal, isBook := r.Method == "MKCALENDAR", false
	if body != nil {
		for _, op := range body.Children {
			if op.XMLName != dn("set") {
				continue
			}
			if pr := op.child(dn("prop")); pr != nil {
				for _, p := range pr.Children {
					if p.XMLName == dn("resourcetype") {
						isCal = isCal || p.child(caln("calendar")) != nil
						isBook = p.child(cardn("addressbook")) != nil
						continue
					}
					setProps = append(setProps, p)
				}
			}
		}
	}
	switch {
	case isCal && res.under == kCalHome:
		in := calendar.Input{Slug: res.name}
		for _, p := range setProps {
			v := strings.TrimSpace(p.Text)
			switch p.XMLName {
			case dn("displayname"):
				in.Name = &v
			case caln("calendar-description"):
				in.Description = &v
			case appn("calendar-color"):
				in.Color = &v
			case caln("calendar-timezone"):
				tz := tzidOf(v)
				in.TimeZone = &tz
			case caln("calendar-timezone-id"):
				in.TimeZone = &v
			case caln("supported-calendar-component-set"):
				for _, c := range p.Children {
					if c.XMLName == caln("comp") {
						in.Components = append(in.Components, strings.ToUpper(c.attr("name")))
					}
				}
			}
		}
		if in.Name == nil {
			in.Name = &res.name
		}
		if _, err := h.calendars.Create(ctx, id, in); err != nil {
			return err
		}
	case isBook && res.under == kBookHome:
		in := contacts.BookInput{Slug: res.name}
		for _, p := range setProps {
			v := strings.TrimSpace(p.Text)
			switch p.XMLName {
			case dn("displayname"):
				in.Name = &v
			case cardn("addressbook-description"):
				in.Description = &v
			}
		}
		if in.Name == nil {
			in.Name = &res.name
		}
		if _, err := h.contacts.CreateBook(ctx, id, in); err != nil {
			return err
		}
	default:
		// Plain collections are not stored.
		errorBody(w, http.StatusForbidden, dn("valid-resourcetype"))
		return nil
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusCreated)
	return nil
}

// post handles scheduling requests to the outbox (free-busy queries).
func (h *Handler) post(w http.ResponseWriter, r *http.Request, res *resource) error {
	if res.kind != kOutbox || h.Outbox == nil {
		return apperr.New(http.StatusMethodNotAllowed, "method_not_allowed", "POST is for the scheduling outbox.")
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, calendar.MaxObjectBytes))
	if err != nil {
		return err
	}
	resp, err := h.Outbox(r.Context(), identity(r), data)
	if err != nil {
		return err
	}
	writeXML(w, http.StatusOK, resp)
	return nil
}
