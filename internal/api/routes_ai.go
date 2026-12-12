package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/mailsail-app/mailsail/internal/ai"
	"github.com/mailsail-app/mailsail/internal/auth"
)

// aiRoutes are the assistant's routes and its admin settings.
func (a *app) aiRoutes() []Route {
	svc := a.d.AI
	return []Route{
		{Method: "GET", Path: "/ai/status", Summary: "Whether the assistant is available (the workspace has a model)", Access: Authenticated, Response: ai.Status{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return svc.Status(r.Context(), id)
			}},
		{Method: "POST", Path: "/ai/chat", Summary: "Ask the assistant. Answers as text/event-stream: data lines of JSON events (text, tool, proposal, done, error). Proposals are only suggestions: the client confirms them through the regular API",
			Access: Authenticated, Request: ai.ChatInput{}, Response: ai.Event{}, WhileReadOnly: true,
			Handle: func(w http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in ai.ChatInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				if err := svc.Prepare(r.Context(), id, &in); err != nil {
					return nil, err
				}
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("X-Accel-Buffering", "no")
				w.WriteHeader(http.StatusOK)
				rc := http.NewResponseController(w)
				_ = rc.Flush()
				emit := func(ev ai.Event) error {
					b, err := json.Marshal(ev)
					if err != nil {
						return err
					}
					if _, err := w.Write(append(append([]byte("data: "), b...), '\n', '\n')); err != nil {
						return err
					}
					return rc.Flush()
				}
				if err := svc.Chat(r.Context(), id, in, emit); err != nil {
					a.d.Logger.ErrorContext(r.Context(), "ai chat", "error", err)
					_ = emit(ai.Event{Type: "error", Error: "Something went wrong on the server."})
				}
				return responded{}, nil
			}},
		{Method: "GET", Path: "/admin/ai", Summary: "The workspace's AI provider and model (the key is never shown)", Access: Admin, Response: ai.Settings{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return svc.Settings(r.Context(), id)
			}},
		{Method: "PUT", Path: "/admin/ai", Summary: "Set the AI provider, model and key (an empty api_key keeps the stored one)", Access: Admin,
			Request: ai.SettingsInput{}, Response: ai.Settings{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				var in ai.SettingsInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return svc.SaveSettings(r.Context(), id, in, a.meta(r))
			}},
		{Method: "DELETE", Path: "/admin/ai", Summary: "Remove the AI key; the assistant is hidden", Access: Admin,
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return nil, svc.RemoveSettings(r.Context(), id, a.meta(r))
			}},
		{Method: "GET", Path: "/admin/ai/usage", Summary: "Assistant use per member per day (UTC), newest first (query: days, default 30)", Access: Admin, Response: []ai.UsageRow{},
			Handle: func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				days, _ := strconv.Atoi(r.URL.Query().Get("days"))
				return svc.Usage(r.Context(), id, days)
			}},
	}
}
