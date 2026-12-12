package api

import (
	"net/http"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/events"
	"github.com/mailsail-app/mailsail/internal/webhook"
)

// webhookEventsView lists the event types an endpoint can subscribe to.
type webhookEventsView struct {
	Events []string `json:"events"`
}

// webhookRoutes let admins manage outgoing webhooks.
func (a *app) webhookRoutes() []Route {
	wh := a.d.Webhooks
	return []Route{
		{Method: "GET", Path: "/admin/webhook-events", Summary: "Event types a webhook endpoint can subscribe to", Access: Admin, Response: webhookEventsView{},
			Handle: func(_ http.ResponseWriter, _ *http.Request, _ *auth.Identity) (any, error) {
				return webhookEventsView{Events: events.Types}, nil
			}},
		{Method: "GET", Path: "/admin/webhooks", Summary: "Webhook endpoints", Access: Admin, Response: []webhook.Endpoint{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return wh.List(r.Context(), id)
			}},
		{Method: "POST", Path: "/admin/webhooks", Summary: "Subscribe an https endpoint to events; the signing secret is shown once", Access: Admin,
			Request: webhook.Input{}, Response: webhook.Created{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in webhook.Input
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return wh.Create(r.Context(), id, in, a.meta(r))
			}},
		{Method: "GET", Path: "/admin/webhooks/{id}", Summary: "One webhook endpoint", Access: Admin, Response: webhook.Endpoint{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				eid, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return wh.Get(r.Context(), id, eid)
			}},
		{Method: "PATCH", Path: "/admin/webhooks/{id}", Summary: "Change a webhook endpoint, or turn it on or off", Access: Admin,
			Request: webhook.UpdateInput{}, Response: webhook.Endpoint{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				eid, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in webhook.UpdateInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return wh.Update(r.Context(), id, eid, in, a.meta(r))
			}},
		{Method: "DELETE", Path: "/admin/webhooks/{id}", Summary: "Delete a webhook endpoint and its delivery log", Access: Admin,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				eid, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, wh.Delete(r.Context(), id, eid, a.meta(r))
			}},
		{Method: "POST", Path: "/admin/webhooks/{id}/rotate-secret", Summary: "Replace the signing secret; the old one keeps signing for 24 hours", Access: Admin,
			Response: webhook.Created{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				eid, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return wh.RotateSecret(r.Context(), id, eid, a.meta(r))
			}},
		{Method: "POST", Path: "/admin/webhooks/{id}/test", Summary: "Send a webhook.test event now and return the result", Access: Admin,
			Response: webhook.Delivery{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				eid, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return wh.SendTest(r.Context(), id, eid)
			}},
		{Method: "GET", Path: "/admin/webhooks/{id}/deliveries", Summary: "The endpoint's 50 most recent deliveries", Access: Admin,
			Response: []webhook.Delivery{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				eid, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return wh.Deliveries(r.Context(), id, eid)
			}},
		{Method: "POST", Path: "/admin/webhooks/{id}/deliveries/{delivery}/redeliver", Summary: "Send a delivery's event again", Access: Admin,
			Response: webhook.Delivery{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				eid, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				did, err := pathID(r, "delivery")
				if err != nil {
					return nil, err
				}
				return wh.Redeliver(r.Context(), id, eid, did)
			}},
	}
}
