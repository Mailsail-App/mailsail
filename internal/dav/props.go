package dav

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/emersion/go-ical"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/calendar/ics"
	"github.com/mailsail-app/mailsail/internal/contacts"
)

// syncToken names a collection's change position as a URI (RFC 6578).
func syncToken(collection uuid.UUID, seq int64) string {
	return fmt.Sprintf("urn:mailsail:sync:%s:%d", collection, seq)
}

// parseToken reads a token of this collection; ok is false for tokens that
// are malformed or belong elsewhere.
func parseToken(collection uuid.UUID, tok string) (int64, bool) {
	rest, found := strings.CutPrefix(tok, "urn:mailsail:sync:"+collection.String()+":")
	if !found {
		return 0, false
	}
	n, err := strconv.ParseInt(rest, 10, 64)
	return n, err == nil && n >= 0
}

func quoted(etag string) string { return `"` + etag + `"` }

func hrefProp(href string) func(o *out) {
	return func(o *out) { o.elem(dn("href"), href) }
}

func textProp(s string) func(o *out) { return func(o *out) { o.text(s) } }

func emptyProps(names ...xml.Name) func(o *out) {
	return func(o *out) {
		for _, n := range names {
			o.empty(n)
		}
	}
}

// privileges writes a current-user-privilege-set.
func privileges(write bool, extra ...xml.Name) func(o *out) {
	list := []xml.Name{dn("read"), dn("read-current-user-privilege-set")}
	if write {
		list = append(list, dn("write"), dn("write-properties"), dn("write-content"), dn("bind"), dn("unbind"))
	}
	list = append(list, extra...)
	return func(o *out) {
		for _, n := range list {
			o.open(dn("privilege"))
			o.empty(n)
			o.close(dn("privilege"))
		}
	}
}

func reports(names ...xml.Name) func(o *out) {
	return func(o *out) {
		for _, n := range names {
			o.open(dn("supported-report"))
			o.open(dn("report"))
			o.empty(n)
			o.close(dn("report"))
			o.close(dn("supported-report"))
		}
	}
}

// item is an object or contact a property set describes.
type item struct {
	cal     *calendar.Object
	contact *contacts.Contact
}

// props lists the properties of a resource: their values, and which are
// returned for allprop.
type props struct {
	values map[xml.Name]func(o *out)
	all    []xml.Name
	dead   map[string]string
}

func (p *props) set(n xml.Name, fn func(o *out), inAll bool) {
	p.values[n] = fn
	if inAll {
		p.all = append(p.all, n)
	}
}

func (h *Handler) propsOf(ctx context.Context, id *auth.Identity, res *resource, it item) props {
	p := props{values: map[xml.Name]func(o *out){}}
	p.set(dn("current-user-principal"), hrefProp(principalHref(id.UserID)), false)
	p.set(dn("principal-collection-set"), hrefProp(Prefix+"principals/"), false)
	switch res.kind {
	case kRoot:
		p.set(dn("resourcetype"), emptyProps(dn("collection")), true)
		p.set(dn("displayname"), textProp("Mailsail"), true)
		p.set(dn("current-user-privilege-set"), privileges(false), false)
	case kPrincipal:
		u := res.user
		p.set(dn("resourcetype"), emptyProps(dn("principal")), true)
		p.set(dn("displayname"), textProp(displayName(u)), true)
		p.set(dn("principal-URL"), hrefProp(principalHref(u.ID)), true)
		p.set(dn("current-user-privilege-set"), privileges(false), false)
		addrs := func(o *out) {
			for _, a := range u.Addresses {
				o.elem(dn("href"), "mailto:"+a)
			}
			o.elem(dn("href"), principalHref(u.ID))
		}
		p.set(caln("calendar-user-address-set"), addrs, true)
		p.set(csn("email-address-set"), func(o *out) {
			for _, a := range u.Addresses {
				o.elem(csn("email-address"), a)
			}
		}, false)
		p.set(caln("calendar-user-type"), textProp("INDIVIDUAL"), false)
		// Homes and scheduling boxes are only the caller's own to see.
		if u.ID == id.UserID {
			p.set(caln("calendar-home-set"), hrefProp(calHomeHref(u.ID)), true)
			p.set(cardn("addressbook-home-set"), hrefProp(bookHomeHref(u.ID)), true)
			p.set(caln("schedule-inbox-URL"), hrefProp(calHomeHref(u.ID)+"inbox/"), true)
			p.set(caln("schedule-outbox-URL"), hrefProp(calHomeHref(u.ID)+"outbox/"), true)
		}
		p.set(dn("group-membership"), nil, false)
		p.set(dn("alternate-URI-set"), nil, false)
	case kCalHome, kBookHome:
		p.set(dn("resourcetype"), emptyProps(dn("collection")), true)
		p.set(dn("displayname"), textProp(displayName(res.user)), true)
		p.set(dn("owner"), hrefProp(principalHref(res.user.ID)), true)
		p.set(dn("current-user-privilege-set"), privileges(true), false)
		p.set(dn("supported-report-set"), reports(dn("sync-collection")), false)
	case kInbox:
		p.set(dn("resourcetype"), emptyProps(dn("collection"), caln("schedule-inbox")), true)
		p.set(dn("displayname"), textProp("Inbox"), true)
		p.set(dn("owner"), hrefProp(principalHref(res.user.ID)), true)
		p.set(dn("current-user-privilege-set"), privileges(false, caln("schedule-deliver")), false)
		if def := h.defaultCalendar(ctx, id); def != nil {
			p.set(caln("schedule-default-calendar-URL"), hrefProp(calHref(def, id.UserID)), true)
		}
		p.set(dn("sync-token"), textProp(syncToken(uuid.Nil, 0)), false)
		p.set(csn("getctag"), textProp(syncToken(uuid.Nil, 0)), false)
	case kOutbox:
		p.set(dn("resourcetype"), emptyProps(dn("collection"), caln("schedule-outbox")), true)
		p.set(dn("displayname"), textProp("Outbox"), true)
		p.set(dn("owner"), hrefProp(principalHref(res.user.ID)), true)
		p.set(dn("current-user-privilege-set"), privileges(false, caln("schedule-send")), false)
	case kCalendar:
		h.calendarProps(&p, id, res.cal)
	case kBook:
		b := res.book
		p.set(dn("resourcetype"), emptyProps(dn("collection"), cardn("addressbook")), true)
		p.set(dn("displayname"), textProp(b.Name), true)
		p.set(cardn("addressbook-description"), textProp(b.Description), true)
		p.set(dn("owner"), hrefProp(principalHref(id.UserID)), true)
		p.set(dn("current-user-privilege-set"), privileges(true), false)
		p.set(dn("supported-report-set"), reports(cardn("addressbook-query"), cardn("addressbook-multiget"), dn("sync-collection")), false)
		p.set(cardn("supported-address-data"), func(o *out) {
			o.WriteString(`<card:address-data-type content-type="text/vcard" version="3.0"/><card:address-data-type content-type="text/vcard" version="4.0"/>`)
		}, false)
		p.set(cardn("max-resource-size"), textProp(strconv.Itoa(contacts.MaxCardBytes)), false)
		tok := syncToken(b.ID, b.SyncSeq)
		p.set(dn("sync-token"), textProp(tok), true)
		p.set(csn("getctag"), textProp(tok), true)
		p.dead = b.DeadProps
	case kCalObject:
		o := it.cal
		p.set(dn("resourcetype"), nil, true)
		p.set(dn("getetag"), textProp(quoted(o.ETag)), true)
		p.set(dn("getcontenttype"), textProp("text/calendar; charset=utf-8; component="+strings.ToLower(o.Component)), true)
		p.set(dn("getcontentlength"), textProp(strconv.Itoa(len(o.ICS))), true)
		p.set(dn("getlastmodified"), textProp(o.UpdatedAt.UTC().Format(http.TimeFormat)), true)
		p.set(dn("displayname"), textProp(o.Summary), false)
		p.set(caln("calendar-data"), textProp(o.ICS), false)
		p.set(dn("current-user-privilege-set"), privileges(res.cal.Writable()), false)
		p.set(dn("owner"), hrefProp(principalHref(res.cal.OwnerID)), false)
	case kContact:
		c := it.contact
		p.set(dn("resourcetype"), nil, true)
		p.set(dn("getetag"), textProp(quoted(c.ETag)), true)
		p.set(dn("getcontenttype"), textProp("text/vcard; charset=utf-8"), true)
		p.set(dn("getcontentlength"), textProp(strconv.Itoa(len(c.VCard))), true)
		p.set(dn("getlastmodified"), textProp(c.UpdatedAt.UTC().Format(http.TimeFormat)), true)
		p.set(dn("displayname"), textProp(c.FullName), false)
		p.set(cardn("address-data"), textProp(c.VCard), false)
		p.set(dn("current-user-privilege-set"), privileges(true), false)
	}
	return p
}

func (h *Handler) calendarProps(p *props, id *auth.Identity, c *calendar.Calendar) {
	p.set(dn("resourcetype"), func(o *out) {
		o.empty(dn("collection"))
		o.empty(caln("calendar"))
		if c.SourceURL != "" {
			o.empty(csn("subscribed"))
		}
		if c.OwnerID != id.UserID {
			o.empty(csn("shared"))
		}
	}, true)
	name := c.Name
	if c.OwnerID != id.UserID {
		name = fmt.Sprintf("%s (%s)", c.Name, firstNonEmpty(c.OwnerName, c.OwnerEmail))
	}
	p.set(dn("displayname"), textProp(name), true)
	p.set(caln("calendar-description"), textProp(c.Description), true)
	if c.Color != "" {
		p.set(appn("calendar-color"), textProp(strings.ToUpper(c.Color)+"FF"), true)
	}
	p.set(appn("calendar-order"), textProp(strconv.Itoa(c.SortOrder)), true)
	if c.TimeZone != "" {
		p.set(caln("calendar-timezone-id"), textProp(c.TimeZone), true)
		p.set(caln("calendar-timezone"), textProp(timezoneCalendar(c.TimeZone)), false)
	}
	p.set(caln("supported-calendar-component-set"), func(o *out) {
		for _, comp := range c.Components {
			o.WriteString(`<cal:comp name="` + comp + `"/>`)
		}
	}, true)
	p.set(caln("supported-calendar-data"), func(o *out) {
		o.WriteString(`<cal:calendar-data content-type="text/calendar" version="2.0"/>`)
	}, false)
	p.set(caln("max-resource-size"), textProp(strconv.Itoa(calendar.MaxObjectBytes)), false)
	p.set(caln("schedule-calendar-transp"), emptyProps(caln("opaque")), false)
	p.set(dn("owner"), hrefProp(principalHref(c.OwnerID)), true)
	p.set(dn("current-user-privilege-set"), privileges(c.Writable()), false)
	p.set(dn("supported-report-set"), reports(caln("calendar-query"), caln("calendar-multiget"), caln("free-busy-query"), dn("sync-collection")), false)
	tok := syncToken(c.ID, c.SyncSeq)
	p.set(dn("sync-token"), textProp(tok), true)
	p.set(csn("getctag"), textProp(tok), true)
	if c.SourceURL != "" {
		p.set(csn("source"), hrefProp(c.SourceURL), true)
	}
	p.dead = c.DeadProps
}

// timezoneCalendar is the VCALENDAR with one VTIMEZONE that
// calendar-timezone holds. Clients only read its TZID.
func timezoneCalendar(tz string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Mailsail//EN\r\nBEGIN:VTIMEZONE\r\nTZID:" + tz +
		"\r\nX-LIC-LOCATION:" + tz + "\r\nEND:VTIMEZONE\r\nEND:VCALENDAR\r\n"
}

func displayName(u principal) string { return firstNonEmpty(u.DisplayName, u.Email) }

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func (h *Handler) defaultCalendar(ctx context.Context, id *auth.Identity) *calendar.Calendar {
	cals, err := h.calendars.Calendars(ctx, id)
	if err != nil {
		return nil
	}
	for i := range cals {
		if cals[i].IsDefault && cals[i].OwnerID == id.UserID {
			return &cals[i]
		}
	}
	return nil
}

// propRequest is what a PROPFIND or REPORT asks for.
type propRequest struct {
	allprop  bool
	propname bool
	names    []xml.Name
}

func parsePropRequest(n *node) propRequest {
	if n == nil {
		return propRequest{allprop: true}
	}
	if n.child(dn("propname")) != nil {
		return propRequest{propname: true}
	}
	var req propRequest
	if n.child(dn("allprop")) != nil {
		req.allprop = true
		// <include> adds properties to allprop.
		if inc := n.child(dn("include")); inc != nil {
			for _, c := range inc.Children {
				req.names = append(req.names, c.XMLName)
			}
		}
		return req
	}
	if pr := n.child(dn("prop")); pr != nil {
		for _, c := range pr.Children {
			req.names = append(req.names, c.XMLName)
		}
		return req
	}
	return propRequest{allprop: true}
}

// respond selects the requested properties of a resource.
func (p props) respond(href string, req propRequest) response {
	found := propstat{status: http.StatusOK}
	missing := propstat{status: http.StatusNotFound}
	add := func(n xml.Name) {
		if fn, ok := p.values[n]; ok {
			found.props = append(found.props, prop{name: n, fn: fn})
			return
		}
		if v, ok := p.dead[key(n)]; ok {
			found.props = append(found.props, prop{name: n, fn: func(o *out) { o.WriteString(v) }})
			return
		}
		missing.props = append(missing.props, prop{name: n})
	}
	switch {
	case req.propname:
		for _, n := range p.all {
			found.props = append(found.props, prop{name: n})
		}
		for k := range p.dead {
			found.props = append(found.props, prop{name: parseKey(k)})
		}
	case req.allprop:
		for _, n := range p.all {
			add(n)
		}
		for k := range p.dead {
			add(parseKey(k))
		}
		for _, n := range req.names {
			if _, done := p.values[n]; !done || !contains(p.all, n) {
				add(n)
			}
		}
	default:
		for _, n := range req.names {
			add(n)
		}
	}
	return response{href: href, stats: []propstat{found, missing}}
}

func contains(list []xml.Name, n xml.Name) bool {
	for _, x := range list {
		if x == n {
			return true
		}
	}
	return false
}

func (h *Handler) propfind(w http.ResponseWriter, r *http.Request, res *resource) error {
	ctx, id := r.Context(), identity(r)
	body, err := readXML(r)
	if err != nil {
		return err
	}
	if body != nil && body.XMLName != dn("propfind") {
		return errBadXML
	}
	req := parsePropRequest(body)
	depth := r.Header.Get("Depth")
	if depth == "" {
		depth = "infinity"
	}
	var list []response
	self, err := h.describe(ctx, id, res)
	if err != nil {
		return err
	}
	list = append(list, self.respond(res.href, req))
	if depth != "0" {
		children, err := h.children(ctx, id, res)
		if err != nil {
			return err
		}
		for _, c := range children {
			list = append(list, c.props.respond(c.href, req))
		}
	}
	multistatus(w, list, nil)
	return nil
}

// describe gives a resource's properties, loading an object it names.
func (h *Handler) describe(ctx context.Context, id *auth.Identity, res *resource) (props, error) {
	switch res.kind {
	case kNew:
		return props{}, apperr.ErrNotFound
	case kCalObject:
		o, err := h.calendars.Object(ctx, id, res.cal.ID, res.name)
		if err != nil {
			return props{}, err
		}
		return h.propsOf(ctx, id, res, item{cal: &o}), nil
	case kContact:
		c, err := h.contacts.Contact(ctx, id, res.book.ID, res.name)
		if err != nil {
			return props{}, err
		}
		return h.propsOf(ctx, id, res, item{contact: &c}), nil
	}
	return h.propsOf(ctx, id, res, item{}), nil
}

type child struct {
	href  string
	props props
}

// children lists a collection's members with their properties.
func (h *Handler) children(ctx context.Context, id *auth.Identity, res *resource) ([]child, error) {
	var out []child
	switch res.kind {
	case kRoot:
		me, err := h.lookupPrincipal(ctx, id, id.UserID)
		if err != nil {
			return nil, err
		}
		pr := &resource{kind: kPrincipal, href: principalHref(id.UserID), user: me}
		out = append(out, child{pr.href, h.propsOf(ctx, id, pr, item{})})
	case kCalHome:
		cals, err := h.calendars.Calendars(ctx, id)
		if err != nil {
			return nil, err
		}
		for i := range cals {
			c := &resource{kind: kCalendar, href: calHref(&cals[i], id.UserID), user: res.user, cal: &cals[i]}
			out = append(out, child{c.href, h.propsOf(ctx, id, c, item{})})
		}
		for _, k := range []kind{kInbox, kOutbox} {
			name := map[kind]string{kInbox: "inbox/", kOutbox: "outbox/"}[k]
			c := &resource{kind: k, href: res.href + name, user: res.user}
			out = append(out, child{c.href, h.propsOf(ctx, id, c, item{})})
		}
	case kCalendar:
		objs, err := h.calendars.Objects(ctx, id, res.cal.ID, nil)
		if err != nil {
			return nil, err
		}
		for i := range objs {
			c := &resource{kind: kCalObject, href: res.href + url.PathEscape(objs[i].Name), cal: res.cal, name: objs[i].Name}
			out = append(out, child{c.href, h.propsOf(ctx, id, c, item{cal: &objs[i]})})
		}
	case kBookHome:
		books, err := h.contacts.Books(ctx, id)
		if err != nil {
			return nil, err
		}
		for i := range books {
			c := &resource{kind: kBook, href: bookHref(&books[i], id.UserID), user: res.user, book: &books[i]}
			out = append(out, child{c.href, h.propsOf(ctx, id, c, item{})})
		}
	case kBook:
		list, err := h.contacts.Contacts(ctx, id, res.book.ID, nil)
		if err != nil {
			return nil, err
		}
		for i := range list {
			c := &resource{kind: kContact, href: res.href + url.PathEscape(list[i].Name), book: res.book, name: list[i].Name}
			out = append(out, child{c.href, h.propsOf(ctx, id, c, item{contact: &list[i]})})
		}
	}
	return out, nil
}

// live properties that PROPPATCH may change, per collection kind.
var (
	calWritable = map[xml.Name]bool{dn("displayname"): true, caln("calendar-description"): true, appn("calendar-color"): true,
		appn("calendar-order"): true, caln("calendar-timezone"): true, caln("calendar-timezone-id"): true}
	bookWritable = map[xml.Name]bool{dn("displayname"): true, cardn("addressbook-description"): true}
	// protected properties are computed and never set by clients.
	protected = map[xml.Name]bool{dn("resourcetype"): true, dn("getetag"): true, dn("sync-token"): true, csn("getctag"): true,
		dn("current-user-privilege-set"): true, dn("owner"): true, caln("supported-calendar-component-set"): true,
		dn("getcontentlength"): true, dn("getlastmodified"): true, dn("getcontenttype"): true, caln("supported-calendar-data"): true}
)

func (h *Handler) proppatch(w http.ResponseWriter, r *http.Request, res *resource) error {
	ctx, id := r.Context(), identity(r)
	if res.kind != kCalendar && res.kind != kBook || res.kind == kCalendar && res.cal.Access != calendar.Owner {
		return apperr.ErrForbidden
	}
	body, err := readXML(r)
	if err != nil {
		return err
	}
	if body == nil || body.XMLName != dn("propertyupdate") {
		return errBadXML
	}
	var (
		in      calendar.Input
		bin     contacts.BookInput
		dead    = map[string]string{}
		removed []string
		names   []xml.Name
		refused []xml.Name
	)
	live := calWritable
	if res.kind == kBook {
		live = bookWritable
	}
	for _, op := range body.Children {
		pr := op.child(dn("prop"))
		if pr == nil {
			continue
		}
		for _, p := range pr.Children {
			n := p.XMLName
			names = append(names, n)
			switch {
			case protected[n]:
				refused = append(refused, n)
			case op.XMLName == dn("set") && live[n]:
				v := strings.TrimSpace(p.Text)
				switch n {
				case dn("displayname"):
					in.Name, bin.Name = &v, &v
				case caln("calendar-description"):
					in.Description = &v
				case cardn("addressbook-description"):
					bin.Description = &v
				case appn("calendar-color"):
					in.Color = &v
				case appn("calendar-order"):
					if order, err := strconv.Atoi(v); err == nil {
						in.SortOrder = &order
					}
				case caln("calendar-timezone"):
					tz := tzidOf(v)
					in.TimeZone = &tz
				case caln("calendar-timezone-id"):
					in.TimeZone = &v
				}
			case op.XMLName == dn("remove") && live[n]:
				empty := ""
				switch n {
				case caln("calendar-description"):
					in.Description = &empty
				case cardn("addressbook-description"):
					bin.Description = &empty
				case appn("calendar-color"):
					in.Color = &empty
				case caln("calendar-timezone"), caln("calendar-timezone-id"):
					in.TimeZone = &empty
				}
			case op.XMLName == dn("set"):
				dead[key(n)] = p.Inner
			case op.XMLName == dn("remove"):
				removed = append(removed, key(n))
			}
		}
	}
	status := http.StatusOK
	if len(refused) == 0 {
		if res.kind == kCalendar {
			if res.cal.Access != calendar.Owner {
				err = apperr.ErrForbidden
			} else if _, err = h.calendars.Update(ctx, id, res.cal.ID, in); err == nil && (len(dead) > 0 || len(removed) > 0) {
				err = h.calendars.SetDeadProps(ctx, id, res.cal.ID, dead, removed)
			}
		} else {
			if _, err = h.contacts.UpdateBook(ctx, id, res.book.ID, bin); err == nil && (len(dead) > 0 || len(removed) > 0) {
				err = h.contacts.SetDeadProps(ctx, id, res.book.ID, dead, removed)
			}
		}
		var ae *apperr.Error
		switch {
		case err == nil:
		case errorsAs(err, &ae) && ae.Status < 500:
			status = ae.Status
			if status == http.StatusNotFound {
				return err
			}
		default:
			return err
		}
	}
	// PROPPATCH is atomic: one refusal fails the rest (424).
	ps := []propstat{}
	if len(refused) > 0 {
		var ok, bad []prop
		for _, n := range names {
			if contains(refused, n) {
				bad = append(bad, prop{name: n})
			} else {
				ok = append(ok, prop{name: n})
			}
		}
		ps = append(ps, propstat{status: http.StatusForbidden, props: bad}, propstat{status: http.StatusFailedDependency, props: ok})
	} else {
		var all []prop
		for _, n := range names {
			all = append(all, prop{name: n})
		}
		ps = append(ps, propstat{status: status, props: all})
	}
	multistatus(w, []response{{href: res.href, stats: ps}}, nil)
	return nil
}

// tzidOf reads the TZID from a calendar-timezone VCALENDAR, preferring an
// IANA name.
func tzidOf(v string) string {
	cal, err := ical.NewDecoder(strings.NewReader(v)).Decode()
	if err != nil {
		return ""
	}
	for _, c := range cal.Children {
		if c.Name != ical.CompTimezone {
			continue
		}
		if p := c.Props.Get("X-LIC-LOCATION"); p != nil && ics.Location(p.Value) != nil {
			return p.Value
		}
		if p := c.Props.Get(ical.PropTimezoneID); p != nil {
			if ics.Location(p.Value) != nil {
				return p.Value
			}
			for i := range p.Value {
				if p.Value[i] == '/' && ics.Location(p.Value[i+1:]) != nil {
					return p.Value[i+1:]
				}
			}
		}
	}
	return ""
}
