package api

import (
	"net/http"
	"strconv"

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
