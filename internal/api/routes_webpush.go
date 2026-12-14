package api

import (
	"net/http"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/push"
)

// webPushRoutes let the web app get new-mail notifications in a browser
// that is not open on Mailsail (Web Push). A subscription belongs to the
// session that made it: signing that session out stops it.
func (a *app) webPushRoutes() []Route {
	p := a.d.Push
	return []Route{
		{Method: "GET", Path: "/push/web", Summary: "Whether this server sends web pushes, its VAPID key, and this session's subscriptions", Access: Authenticated, Response: push.WebPushInfo{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return p.WebInfo(r.Context(), id)
			}},
		{Method: "PUT", Path: "/push/web", Summary: "Send this browser new-mail notifications (its PushSubscription)", Access: Authenticated, Request: push.WebSubscription{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in push.WebSubscription
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return nil, p.Subscribe(r.Context(), id, in)
			}},
		{Method: "DELETE", Path: "/push/web", Summary: "Stop new-mail notifications to this browser (endpoint: one subscription; none: all of this session's)", Access: Authenticated,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return nil, p.Unsubscribe(r.Context(), id, r.URL.Query().Get("endpoint"))
			}},
	}
}
