package api

import (
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/calendar/itip"
	"github.com/mailsail-app/mailsail/internal/contacts"
	"github.com/mailsail-app/mailsail/internal/mail/blocklist"
)

type statusBody struct {
	Status string `json:"status"`
}

type shareBody struct {
	Email  string `json:"email"`
	Access string `json:"access"`
}

type accessBody struct {
	Access string `json:"access"`
}

// calendarRoutes are the REST routes for calendars and contacts (M5).
func (a *app) calendarRoutes() []Route {
	cals, cards := a.d.Calendars, a.d.Contacts
	withCal := func(fn func(r *http.Request, id *auth.Identity, calID uuid.UUID) (any, error)) func(http.ResponseWriter, *http.Request, *auth.Identity) (any, error) {
		return func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
			calID, err := pathID(r, "id")
			if err != nil {
				return nil, err
			}
			return fn(r, id, calID)
		}
	}
	return []Route{
		{Method: "GET", Path: "/calendars", Summary: "The caller's calendars and those shared with them", Access: Authenticated, Response: []calendar.Calendar{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return cals.Calendars(r.Context(), id)
			}},
		{Method: "POST", Path: "/calendars", Summary: "Create a calendar", Access: Authenticated, Request: calendar.Input{}, Response: calendar.Calendar{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in calendar.Input
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				in.SourceURL = ""
				return cals.Create(r.Context(), id, in)
			}},
		{Method: "POST", Path: "/calendars/subscriptions", Summary: "Subscribe to a calendar published as an .ics address (read-only, refreshed hourly)", Access: Authenticated,
			Request: calendar.SubscribeInput{}, Response: calendar.Calendar{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in calendar.SubscribeInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return cals.Subscribe(r.Context(), id, in)
			}},
		{Method: "POST", Path: "/calendars/{id}/refresh", Summary: "Fetch a subscribed calendar now", Access: Authenticated, Response: calendar.Calendar{},
			Handle: withCal(func(r *http.Request, id *auth.Identity, calID uuid.UUID) (any, error) {
				return cals.RefreshNow(r.Context(), id, calID)
			})},
		{Method: "PATCH", Path: "/calendars/{id}", Summary: "Change a calendar's name, colour, description, time zone or order", Access: Authenticated,
			Request: calendar.Input{}, Response: calendar.Calendar{},
			Handle: withCal(func(r *http.Request, id *auth.Identity, calID uuid.UUID) (any, error) {
				var in calendar.Input
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return cals.Update(r.Context(), id, calID, in)
			})},
		{Method: "DELETE", Path: "/calendars/{id}", Summary: "Delete a calendar (or, for a shared one, stop seeing it)", Access: Authenticated,
			Handle: withCal(func(r *http.Request, id *auth.Identity, calID uuid.UUID) (any, error) {
				return nil, cals.Delete(r.Context(), id, calID)
			})},
		{Method: "GET", Path: "/calendars/{id}/shares", Summary: "Who a calendar is shared with", Access: Authenticated, Response: []calendar.Share{},
			Handle: withCal(func(r *http.Request, id *auth.Identity, calID uuid.UUID) (any, error) {
				return cals.Shares(r.Context(), id, calID)
			})},
		{Method: "POST", Path: "/calendars/{id}/shares", Summary: "Share a calendar with the workspace member who signs in with email", Access: Authenticated, Request: shareBody{},
			Handle: withCal(func(r *http.Request, id *auth.Identity, calID uuid.UUID) (any, error) {
				var in shareBody
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				if in.Access == "" {
					return nil, apperr.Invalid("invalid_access", "Share for reading or writing.")
				}
				return nil, cals.ShareWith(r.Context(), id, calID, in.Email, in.Access)
			})},
		{Method: "PUT", Path: "/calendars/{id}/shares/{user_id}", Summary: "Share a calendar with a workspace member for reading or writing", Access: Authenticated, Request: accessBody{},
			Handle: withCal(func(r *http.Request, id *auth.Identity, calID uuid.UUID) (any, error) {
				userID, err := pathID(r, "user_id")
				if err != nil {
					return nil, err
				}
				var in accessBody
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				if in.Access == "" {
					return nil, apperr.Invalid("invalid_access", "Share for reading or writing.")
				}
				return nil, cals.SetShare(r.Context(), id, calID, userID, in.Access)
			})},
		{Method: "DELETE", Path: "/calendars/{id}/shares/{user_id}", Summary: "Stop sharing a calendar with someone", Access: Authenticated,
			Handle: withCal(func(r *http.Request, id *auth.Identity, calID uuid.UUID) (any, error) {
				userID, err := pathID(r, "user_id")
				if err != nil {
					return nil, err
				}
				return nil, cals.SetShare(r.Context(), id, calID, userID, "")
			})},
		{Method: "GET", Path: "/contacts/suggest", Summary: "Contacts whose name or address starts with q, for completing recipients", Access: Authenticated, Response: []contacts.Suggestion{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
				if limit <= 0 || limit > 50 {
					limit = 10
				}
				return cards.Suggest(r.Context(), id, r.URL.Query().Get("q"), limit)
			}},
	}
}

// objectName reads a resource-name path parameter.
func objectName(r *http.Request) (string, error) {
	n, err := url.PathUnescape(chi.URLParam(r, "name"))
	if err != nil || n == "" {
		return "", apperr.ErrNotFound
	}
	return n, nil
}

func ifMatch(r *http.Request) string {
	return strings.Trim(strings.TrimPrefix(r.Header.Get("If-Match"), "W/"), `"`)
}

// eventRoutes are events and contacts as JSON, and imports.
func (a *app) eventRoutes() []Route {
	cals, cards := a.d.Calendars, a.d.Contacts
	withBook := func(fn func(r *http.Request, id *auth.Identity, bookID uuid.UUID) (any, error)) func(http.ResponseWriter, *http.Request, *auth.Identity) (any, error) {
		return func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
			bookID, err := pathID(r, "id")
			if err != nil {
				return nil, err
			}
			return fn(r, id, bookID)
		}
	}
	withCal := func(fn func(r *http.Request, id *auth.Identity, calID uuid.UUID) (any, error)) func(http.ResponseWriter, *http.Request, *auth.Identity) (any, error) {
		return withBook(fn)
	}
	return []Route{
		{Method: "GET", Path: "/calendars/events", Summary: "Occurrences of events between from and to (RFC 3339; at most 400 days), in all calendars or those named by calendar=",
			Access: Authenticated, Response: []calendar.Event{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				q := r.URL.Query()
				from, err1 := time.Parse(time.RFC3339, q.Get("from"))
				to, err2 := time.Parse(time.RFC3339, q.Get("to"))
				if err1 != nil || err2 != nil {
					return nil, apperr.Invalid("invalid_range", "Give from and to as RFC 3339 times.")
				}
				var ids []uuid.UUID
				for _, c := range q["calendar"] {
					cid, err := uuid.Parse(c)
					if err != nil {
						return nil, apperr.ErrNotFound
					}
					ids = append(ids, cid)
				}
				return cals.Events(r.Context(), id, ids, from, to)
			}},
		{Method: "POST", Path: "/calendars/{id}/events", Summary: "Add an event; attendees are invited by email", Access: Authenticated,
			Request: calendar.EventInput{}, Response: calendar.Event{},
			Handle: withCal(func(r *http.Request, id *auth.Identity, calID uuid.UUID) (any, error) {
				var in calendar.EventInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return cals.CreateEvent(r.Context(), id, calID, in)
			})},
		{Method: "PATCH", Path: "/calendars/{id}/events/{name}", Summary: "Change an event, or with recurrence_id= one occurrence (optional If-Match: its etag)", Access: Authenticated,
			Request: calendar.EventInput{}, Response: calendar.Event{},
			Handle: withCal(func(r *http.Request, id *auth.Identity, calID uuid.UUID) (any, error) {
				name, err := objectName(r)
				if err != nil {
					return nil, err
				}
				var in calendar.EventInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return cals.UpdateEvent(r.Context(), id, calID, name, r.URL.Query().Get("recurrence_id"), ifMatch(r), in)
			})},
		{Method: "DELETE", Path: "/calendars/{id}/events/{name}", Summary: "Delete an event, or with recurrence_id= one occurrence; attendees are told", Access: Authenticated,
			Handle: withCal(func(r *http.Request, id *auth.Identity, calID uuid.UUID) (any, error) {
				name, err := objectName(r)
				if err != nil {
					return nil, err
				}
				return nil, cals.DeleteEvent(r.Context(), id, calID, name, r.URL.Query().Get("recurrence_id"), ifMatch(r))
			})},
		{Method: "POST", Path: "/calendars/{id}/import", Summary: "Import an .ics file (body: text/calendar, up to 20 MB), e.g. a Google Calendar export; no invitations are sent",
			Access: Authenticated, Response: calendar.ImportResult{}, MaxBody: calendar.MaxFeedBytes + 1,
			Handle: withCal(func(r *http.Request, id *auth.Identity, calID uuid.UUID) (any, error) {
				data, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, apperr.New(http.StatusRequestEntityTooLarge, "file_too_large", "The file is larger than 20 MB.")
				}
				return cals.Import(r.Context(), id, calID, data)
			})},
		{Method: "GET", Path: "/addressbooks", Summary: "The caller's address books", Access: Authenticated, Response: []contacts.AddressBook{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return cards.Books(r.Context(), id)
			}},
		{Method: "GET", Path: "/addressbooks/{id}/contacts", Summary: "An address book's contacts, by name", Access: Authenticated, Response: []contacts.Person{},
			Handle: withBook(func(r *http.Request, id *auth.Identity, bookID uuid.UUID) (any, error) {
				return cards.People(r.Context(), id, bookID)
			})},
		{Method: "POST", Path: "/addressbooks/{id}/contacts", Summary: "Add a contact", Access: Authenticated, Request: contacts.PersonInput{}, Response: contacts.Person{},
			Handle: withBook(func(r *http.Request, id *auth.Identity, bookID uuid.UUID) (any, error) {
				var in contacts.PersonInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return cards.CreatePerson(r.Context(), id, bookID, in)
			})},
		{Method: "PATCH", Path: "/addressbooks/{id}/contacts/{name}", Summary: "Change a contact (optional If-Match: its etag)", Access: Authenticated,
			Request: contacts.PersonInput{}, Response: contacts.Person{},
			Handle: withBook(func(r *http.Request, id *auth.Identity, bookID uuid.UUID) (any, error) {
				name, err := objectName(r)
				if err != nil {
					return nil, err
				}
				var in contacts.PersonInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return cards.UpdatePerson(r.Context(), id, bookID, name, ifMatch(r), in)
			})},
		{Method: "DELETE", Path: "/addressbooks/{id}/contacts/{name}", Summary: "Delete a contact", Access: Authenticated,
			Handle: withBook(func(r *http.Request, id *auth.Identity, bookID uuid.UUID) (any, error) {
				name, err := objectName(r)
				if err != nil {
					return nil, err
				}
				return nil, cards.Delete(r.Context(), id, bookID, name, ifMatch(r))
			})},
		{Method: "POST", Path: "/addressbooks/{id}/import", Summary: "Import a .vcf file (body: text/vcard, up to 20 MB), e.g. a Google Contacts export",
			Access: Authenticated, Response: contacts.ImportResult{}, MaxBody: contacts.MaxImportBytes + 1,
			Handle: withBook(func(r *http.Request, id *auth.Identity, bookID uuid.UUID) (any, error) {
				data, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, apperr.New(http.StatusRequestEntityTooLarge, "file_too_large", "The file is larger than 20 MB.")
				}
				return cards.Import(r.Context(), id, bookID, data)
			})},
	}
}

// schedulingRoutes are the invitation card and blocked senders.
func (a *app) schedulingRoutes() []Route {
	sched, bl := a.d.Scheduler, a.d.Blocklist
	return []Route{
		{Method: "GET", Path: "/mail/messages/{id}/invitation", Summary: "The calendar invitation, reply or cancellation in a message (404 no_invitation when there is none)",
			Access: Authenticated, Response: itip.View{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				msgID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return sched.Invitation(r.Context(), id, msgID)
			}},
		{Method: "POST", Path: "/mail/messages/{id}/invitation", Summary: "Answer an invitation (status ACCEPTED, DECLINED or TENTATIVE): it goes into your calendar and the organizer is told",
			Access: Authenticated, Request: statusBody{}, Response: itip.View{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				msgID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in statusBody
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return sched.Respond(r.Context(), id, msgID, in.Status)
			}},
		{Method: "GET", Path: "/mail/mailboxes/{id}/blocked", Summary: "Senders whose mail this mailbox files in Junk", Access: Authenticated, Response: []blocklist.Entry{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return bl.List(r.Context(), id, mb)
			}},
		{Method: "POST", Path: "/mail/mailboxes/{id}/blocked", Summary: "Block a sender (an address, or a domain like example.com)", Access: Authenticated,
			Request: blocklist.Input{}, Response: blocklist.Entry{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in blocklist.Input
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return bl.Add(r.Context(), id, mb, in)
			}},
		{Method: "DELETE", Path: "/mail/mailboxes/{id}/blocked/{entry}", Summary: "Unblock a sender", Access: Authenticated,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				mb, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				entry, err := pathID(r, "entry")
				if err != nil {
					return nil, err
				}
				return nil, bl.Remove(r.Context(), id, mb, entry)
			}},
	}
}
