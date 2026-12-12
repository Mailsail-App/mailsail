package api

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/booking"
)

type bookingPageBody struct {
	Slug string `json:"slug"`
}

// bookingRoutes are the booking pages: the owner's settings, and the
// public pages people book from.
func (a *app) bookingRoutes() []Route {
	bk := a.d.Booking
	ip := func(r *http.Request) string { return clientIP(r, a.d.TrustedProxies) }
	return []Route{
		{Method: "GET", Path: "/booking", Summary: "Your booking page and meeting types", Access: Authenticated, Response: booking.Page{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return bk.Page(r.Context(), id)
			}},
		{Method: "PUT", Path: "/booking/page", Summary: "Set the handle in your booking links", Access: Authenticated, Request: bookingPageBody{}, Response: booking.Page{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in bookingPageBody
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return bk.SetPage(r.Context(), id, in.Slug)
			}},
		{Method: "POST", Path: "/booking/types", Summary: "Add a meeting type people can book", Access: Authenticated, Request: booking.TypeInput{}, Response: booking.Type{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in booking.TypeInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return bk.CreateType(r.Context(), id, in)
			}},
		{Method: "PUT", Path: "/booking/types/{id}", Summary: "Change a meeting type", Access: Authenticated, Request: booking.TypeInput{}, Response: booking.Type{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				typeID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in booking.TypeInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return bk.UpdateType(r.Context(), id, typeID, in)
			}},
		{Method: "DELETE", Path: "/booking/types/{id}", Summary: "Delete a meeting type (booked events stay)", Access: Authenticated,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				typeID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, bk.DeleteType(r.Context(), id, typeID)
			}},
		{Method: "GET", Path: "/booking/bookings", Summary: "Your bookings that have not ended", Access: Authenticated, Response: []booking.Booking{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return bk.Bookings(r.Context(), id)
			}},

		// Public: no sign-in, limited per client address.
		{Method: "GET", Path: "/public/booking/{page}/{type}", Summary: "A booking page", Access: Public, Response: booking.PublicType{},
			Handle: func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				return bk.Public(r.Context(), r.Host, chi.URLParam(r, "page"), chi.URLParam(r, "type"), ip(r))
			}},
		{Method: "GET", Path: "/public/booking/{page}/{type}/slots", Summary: "Free start times in [from, to) (RFC 3339); token leaves that booking's own time free", Access: Public, Response: booking.Slots{},
			Handle: func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				q := r.URL.Query()
				// Unreadable times are zero, refused after the page is found.
				from, _ := time.Parse(time.RFC3339, q.Get("from"))
				to, _ := time.Parse(time.RFC3339, q.Get("to"))
				return bk.Slots(r.Context(), r.Host, chi.URLParam(r, "page"), chi.URLParam(r, "type"), from, to, q.Get("token"), ip(r))
			}},
		{Method: "POST", Path: "/public/booking/{page}/{type}", Summary: "Book a time", Access: Public, Request: booking.BookInput{}, Response: booking.Booked{}, MaxBody: 64 << 10,
			Handle: func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in booking.BookInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return bk.Book(r.Context(), r.Host, chi.URLParam(r, "page"), chi.URLParam(r, "type"), in, ip(r))
			}},
		{Method: "GET", Path: "/public/bookings/{token}", Summary: "A booking, from its private link", Access: Public, Response: booking.Manage{},
			Handle: func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				return bk.Manage(r.Context(), chi.URLParam(r, "token"), ip(r))
			}},
		{Method: "POST", Path: "/public/bookings/{token}/cancel", Summary: "Cancel a booking from its private link", Access: Public,
			Handle: func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				return nil, bk.Cancel(r.Context(), chi.URLParam(r, "token"), ip(r))
			}},
		{Method: "POST", Path: "/public/bookings/{token}/reschedule", Summary: "Move a booking to another free time", Access: Public, Request: booking.RescheduleInput{}, Response: booking.Booked{},
			Handle: func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in booking.RescheduleInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return bk.Reschedule(r.Context(), chi.URLParam(r, "token"), in, ip(r))
			}},
	}
}
