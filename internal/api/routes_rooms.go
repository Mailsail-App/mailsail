package api

import (
	"net/http"
	"time"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
)

type freeBusyBody struct {
	Emails []string  `json:"emails"`
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
	// SkipUID leaves out the event being rescheduled.
	SkipUID string `json:"skip_uid,omitempty"`
}

// roomRoutes are free/busy lookups and the meeting rooms that inviting
// books.
func (a *app) roomRoutes() []Route {
	cals := a.d.Calendars
	return []Route{
		{Method: "POST", Path: "/calendar/free-busy", Summary: "When workspace members and rooms are busy: times only, never what the events are", Access: Authenticated,
			Request: freeBusyBody{}, Response: []calendar.Availability{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in freeBusyBody
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return cals.FreeBusy(r.Context(), id, in.Emails, in.From, in.To, in.SkipUID)
			}},
		{Method: "GET", Path: "/calendar/rooms", Summary: "Meeting rooms; invite a room's address to book it", Access: Authenticated, Response: []calendar.Room{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return cals.Rooms(r.Context(), id)
			}},
		{Method: "POST", Path: "/admin/rooms", Summary: "Add a meeting room", Access: Admin,
			Request: calendar.RoomInput{}, Response: calendar.Room{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in calendar.RoomInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return cals.CreateRoom(r.Context(), id, in, a.meta(r))
			}},
		{Method: "PUT", Path: "/admin/rooms/{id}", Summary: "Change a meeting room", Access: Admin,
			Request: calendar.RoomInput{}, Response: calendar.Room{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				roomID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in calendar.RoomInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return cals.UpdateRoom(r.Context(), id, roomID, in, a.meta(r))
			}},
		{Method: "DELETE", Path: "/admin/rooms/{id}", Summary: "Delete a meeting room and its bookings", Access: Admin,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				roomID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, cals.DeleteRoom(r.Context(), id, roomID, a.meta(r))
			}},
	}
}
