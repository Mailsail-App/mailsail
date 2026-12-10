package dav

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-vcard"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/calendar/ics"
	"github.com/mailsail-app/mailsail/internal/contacts"
	"github.com/mailsail-app/mailsail/internal/davsync"
)

func (h *Handler) report(w http.ResponseWriter, r *http.Request, res *resource) error {
	body, err := readXML(r)
	if err != nil {
		return err
	}
	if body == nil {
		return errBadXML
	}
	req := parsePropRequest(body)
	switch {
	case body.XMLName == caln("calendar-multiget") && (res.kind == kCalendar || res.kind == kCalObject):
		return h.multiget(w, r, res, body, req)
	case body.XMLName == cardn("addressbook-multiget") && (res.kind == kBook || res.kind == kContact):
		return h.multiget(w, r, res, body, req)
	case body.XMLName == caln("calendar-query") && res.kind == kCalendar:
		return h.calendarQuery(w, r, res, body, req)
	case body.XMLName == cardn("addressbook-query") && res.kind == kBook:
		return h.addressbookQuery(w, r, res, body, req)
	case body.XMLName == dn("sync-collection") && (res.kind == kCalendar || res.kind == kBook):
		return h.syncCollection(w, r, res, body, req)
	case body.XMLName == caln("free-busy-query") && res.kind == kCalendar:
		return h.freeBusyQuery(w, r, res, body)
	}
	errorBody(w, http.StatusForbidden, dn("supported-report"))
	return nil
}

// memberName returns the last segment of an href inside the collection, or
// "" for hrefs elsewhere.
func memberName(collection, href string) string {
	u, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return ""
	}
	coll, _ := url.PathUnescape(collection)
	name, ok := strings.CutPrefix(u.Path, coll)
	if !ok || name == "" || strings.Contains(name, "/") {
		return ""
	}
	return name
}

func collectionHref(res *resource) string {
	if res.kind == kCalObject || res.kind == kContact {
		return res.href[:strings.LastIndexByte(res.href, '/')+1]
	}
	return res.href
}

// members loads named objects or contacts as responses.
func (h *Handler) members(ctx context.Context, id *auth.Identity, res *resource, names []string, req propRequest) ([]response, error) {
	coll := collectionHref(res)
	found := map[string]response{}
	if res.cal != nil {
		objs, err := h.calendars.Objects(ctx, id, res.cal.ID, names)
		if err != nil {
			return nil, err
		}
		for i := range objs {
			c := &resource{kind: kCalObject, cal: res.cal, name: objs[i].Name}
			href := coll + url.PathEscape(objs[i].Name)
			found[objs[i].Name] = h.propsOf(ctx, id, c, item{cal: &objs[i]}).respond(href, req)
		}
	} else {
		list, err := h.contacts.Contacts(ctx, id, res.book.ID, names)
		if err != nil {
			return nil, err
		}
		for i := range list {
			c := &resource{kind: kContact, book: res.book, name: list[i].Name}
			href := coll + url.PathEscape(list[i].Name)
			found[list[i].Name] = h.propsOf(ctx, id, c, item{contact: &list[i]}).respond(href, req)
		}
	}
	out := make([]response, 0, len(names))
	for _, n := range names {
		if r, ok := found[n]; ok {
			out = append(out, r)
		} else {
			out = append(out, response{href: coll + url.PathEscape(n), status: http.StatusNotFound})
		}
	}
	return out, nil
}

func (h *Handler) multiget(w http.ResponseWriter, r *http.Request, res *resource, body *node, req propRequest) error {
	coll := collectionHref(res)
	var names []string
	var bad []response
	for _, c := range body.Children {
		if c.XMLName != dn("href") {
			continue
		}
		if n := memberName(coll, c.Text); n != "" {
			names = append(names, n)
		} else {
			bad = append(bad, response{href: strings.TrimSpace(c.Text), status: http.StatusNotFound})
		}
	}
	list, err := h.members(r.Context(), identity(r), res, names, req)
	if err != nil {
		return err
	}
	multistatus(w, append(list, bad...), nil)
	return nil
}

// compFilter is the part of a calendar-query filter Mailsail evaluates: the
// component kind, a time range, and property filters on it.
type compFilter struct {
	name     string
	from, to *time.Time
	props    []propFilter
}

type propFilter struct {
	name         string
	isNotDefined bool
	match        *textMatch
}

type textMatch struct {
	value    string
	negate   bool
	matchTyp string // equals, contains, starts-with, ends-with
	caseless bool
}

func (m *textMatch) test(v string) bool {
	a, b := v, m.value
	if m.caseless {
		a, b = strings.ToLower(a), strings.ToLower(b)
	}
	var ok bool
	switch m.matchTyp {
	case "equals":
		ok = a == b
	case "starts-with":
		ok = strings.HasPrefix(a, b)
	case "ends-with":
		ok = strings.HasSuffix(a, b)
	default:
		ok = strings.Contains(a, b)
	}
	return ok != m.negate
}

func parseTextMatch(n *node) *textMatch {
	if n == nil {
		return nil
	}
	m := &textMatch{value: n.Text, negate: n.attr("negate-condition") == "yes", matchTyp: n.attr("match-type")}
	coll := n.attr("collation")
	m.caseless = coll == "" || coll == "i;ascii-casemap" || coll == "i;unicode-casemap"
	return m
}

func parseTime(v string) *time.Time {
	t, err := time.Parse("20060102T150405Z", v)
	if err != nil {
		return nil
	}
	return &t
}

func parseCalFilter(body *node) compFilter {
	f := compFilter{}
	filter := body.child(caln("filter"))
	if filter == nil {
		return f
	}
	vcal := filter.child(caln("comp-filter"))
	if vcal == nil {
		return f
	}
	inner := vcal.child(caln("comp-filter"))
	if inner == nil {
		return f
	}
	f.name = strings.ToUpper(inner.attr("name"))
	if tr := inner.child(caln("time-range")); tr != nil {
		f.from, f.to = parseTime(tr.attr("start")), parseTime(tr.attr("end"))
	}
	for _, c := range inner.Children {
		if c.XMLName != caln("prop-filter") {
			continue
		}
		pf := propFilter{name: strings.ToUpper(c.attr("name")), isNotDefined: c.child(caln("is-not-defined")) != nil}
		pf.match = parseTextMatch(c.child(caln("text-match")))
		f.props = append(f.props, pf)
	}
	return f
}

func (f compFilter) matchProps(o *ics.Object) bool {
	comps := o.Overrides
	if o.Master != nil {
		comps = append([]*ical.Component{o.Master}, comps...)
	}
	for _, pf := range f.props {
		any := false
		for _, c := range comps {
			vals := c.Props.Values(pf.name)
			switch {
			case pf.isNotDefined:
				any = any || len(vals) == 0
			case pf.match == nil:
				any = any || len(vals) > 0
			default:
				for _, v := range vals {
					if pf.match.test(v.Value) {
						any = true
					}
				}
			}
		}
		if !any {
			return false
		}
	}
	return true
}

func (h *Handler) calendarQuery(w http.ResponseWriter, r *http.Request, res *resource, body *node, req propRequest) error {
	ctx, id := r.Context(), identity(r)
	f := parseCalFilter(body)
	objs, err := h.calendars.Query(ctx, id, res.cal.ID, f.name, f.from, f.to)
	if err != nil {
		return err
	}
	var list []response
	for i := range objs {
		if len(f.props) > 0 {
			p, err := ics.Parse([]byte(objs[i].ICS))
			if err != nil || !f.matchProps(p) {
				continue
			}
		}
		c := &resource{kind: kCalObject, cal: res.cal, name: objs[i].Name}
		list = append(list, h.propsOf(ctx, id, c, item{cal: &objs[i]}).respond(res.href+url.PathEscape(objs[i].Name), req))
	}
	multistatus(w, list, nil)
	return nil
}

func (h *Handler) addressbookQuery(w http.ResponseWriter, r *http.Request, res *resource, body *node, req propRequest) error {
	ctx, id := r.Context(), identity(r)
	var filters []propFilter
	anyOf := true
	if f := body.child(cardn("filter")); f != nil {
		anyOf = f.attr("test") != "allof"
		for _, c := range f.Children {
			if c.XMLName != cardn("prop-filter") {
				continue
			}
			filters = append(filters, propFilter{
				name: strings.ToUpper(c.attr("name")), isNotDefined: c.child(cardn("is-not-defined")) != nil,
				match: parseTextMatch(c.child(cardn("text-match"))),
			})
		}
	}
	limit := 0
	if l := body.child(cardn("limit")); l != nil {
		if n := l.child(cardn("nresults")); n != nil {
			for _, ch := range strings.TrimSpace(n.Text) {
				if ch < '0' || ch > '9' {
					limit = 0
					break
				}
				limit = limit*10 + int(ch-'0')
			}
		}
	}
	list, err := h.contacts.Contacts(ctx, id, res.book.ID, nil)
	if err != nil {
		return err
	}
	var out []response
	for i := range list {
		if len(filters) > 0 {
			card, err := contacts.ParseCard([]byte(list[i].VCard))
			if err != nil || !cardMatches(card.Card, filters, anyOf) {
				continue
			}
		}
		if limit > 0 && len(out) == limit {
			break
		}
		c := &resource{kind: kContact, book: res.book, name: list[i].Name}
		out = append(out, h.propsOf(ctx, id, c, item{contact: &list[i]}).respond(res.href+url.PathEscape(list[i].Name), req))
	}
	multistatus(w, out, nil)
	return nil
}

func cardMatches(card vcard.Card, filters []propFilter, anyOf bool) bool {
	for _, f := range filters {
		vals := card.Values(f.name)
		var ok bool
		switch {
		case f.isNotDefined:
			ok = len(vals) == 0
		case f.match == nil:
			ok = len(vals) > 0
		default:
			ok = slices.ContainsFunc(vals, f.match.test)
		}
		if ok && anyOf {
			return true
		}
		if !ok && !anyOf {
			return false
		}
	}
	return !anyOf
}

func (h *Handler) syncCollection(w http.ResponseWriter, r *http.Request, res *resource, body *node, req propRequest) error {
	ctx, id := r.Context(), identity(r)
	if lvl := body.child(dn("sync-level")); lvl != nil && strings.TrimSpace(lvl.Text) != "1" {
		errorBody(w, http.StatusForbidden, dn("supported-report"))
		return nil
	}
	tok := ""
	if t := body.child(dn("sync-token")); t != nil {
		tok = strings.TrimSpace(t.Text)
	}
	collID := uuidOf(res)
	var (
		changes []davsync.Change
		now     int64
		err     error
		full    = tok == ""
	)
	since := int64(0)
	if !full {
		var ok bool
		if since, ok = parseToken(collID, tok); !ok {
			return davsync.ErrTokenExpired
		}
	}
	if res.cal != nil {
		changes, now, err = h.calendars.Changes(ctx, id, res.cal.ID, since)
	} else {
		changes, now, err = h.contacts.Changes(ctx, id, res.book.ID, since)
	}
	if err != nil && !(full && errorsIs(err, davsync.ErrTokenExpired)) {
		return err
	}
	var list []response
	if full {
		names, err := h.allNames(ctx, id, res)
		if err != nil {
			return err
		}
		list, err = h.members(ctx, id, res, names, req)
		if err != nil {
			return err
		}
	} else {
		var changed []string
		for _, c := range changes {
			if c.Deleted {
				list = append(list, response{href: res.href + url.PathEscape(c.Name), status: http.StatusNotFound})
			} else {
				changed = append(changed, c.Name)
			}
		}
		got, err := h.members(ctx, id, res, changed, req)
		if err != nil {
			return err
		}
		list = append(list, got...)
	}
	multistatus(w, list, func(o *out) { o.elem(dn("sync-token"), syncToken(collID, now)) })
	return nil
}

func (h *Handler) allNames(ctx context.Context, id *auth.Identity, res *resource) ([]string, error) {
	var names []string
	if res.cal != nil {
		objs, err := h.calendars.Objects(ctx, id, res.cal.ID, nil)
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			names = append(names, o.Name)
		}
		return names, nil
	}
	list, err := h.contacts.Contacts(ctx, id, res.book.ID, nil)
	if err != nil {
		return nil, err
	}
	for _, c := range list {
		names = append(names, c.Name)
	}
	return names, nil
}

func (h *Handler) freeBusyQuery(w http.ResponseWriter, r *http.Request, res *resource, body *node) error {
	tr := body.child(caln("time-range"))
	if tr == nil {
		return apperr.Invalid("invalid_time_range", "A free-busy query needs a time range.")
	}
	from, to := parseTime(tr.attr("start")), parseTime(tr.attr("end"))
	if from == nil || to == nil || !from.Before(*to) {
		return apperr.Invalid("invalid_time_range", "Invalid time range.")
	}
	busy, err := Busy(r.Context(), h.calendars, identity(r), []calendar.Calendar{*res.cal}, *from, *to)
	if err != nil {
		return err
	}
	data, err := ics.Encode(FreeBusy(*from, *to, "", "", busy))
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	return nil
}

func uuidOf(res *resource) uuid.UUID {
	if res.cal != nil {
		return res.cal.ID
	}
	return res.book.ID
}
