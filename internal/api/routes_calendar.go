package api

import (
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/contacts"
)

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
