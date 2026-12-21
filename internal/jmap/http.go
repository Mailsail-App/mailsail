package jmap

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/store"
)

// HTTPOptions connect the JMAP endpoints to the rest of the server.
type HTTPOptions struct {
	Auth *auth.Service
	// SessionCookie is the name of the web session cookie.
	SessionCookie string
	// ClientIP returns the client's address (honouring trusted proxies).
	ClientIP func(*http.Request) string
	// WorkspaceHost reports whether host is a workspace's own web address
	// (acme.mailsail.app on hosted installs), which the web app is also
	// served from. Nil when there are none.
	WorkspaceHost func(host string) bool
}

// publicFor is the public URL as the request reached it: the workspace's own
// address when it came there, the configured one otherwise.
func (h *handler) publicFor(r *http.Request) *url.URL {
	if h.o.WorkspaceHost != nil && r.Host != h.s.public.Host && h.o.WorkspaceHost(r.Host) {
		u := *h.s.public
		u.Host = r.Host
		return &u
	}
	return h.s.public
}

// Mount adds the JMAP endpoints to r.
func (s *Server) Mount(r chi.Router, o HTTPOptions) {
	h := &handler{s: s, o: o}
	r.Get("/.well-known/jmap", h.authed(h.session))
	r.Post("/jmap/api", h.authed(h.api))
	r.Post("/jmap/upload/{accountId}/", h.authed(h.upload))
	r.Post("/jmap/upload/{accountId}", h.authed(h.upload))
	r.Get("/jmap/download/{accountId}/{blobId}/{name}", h.authed(h.download))
	r.Get("/jmap/eventsource", h.authed(h.eventSource))
	r.Get("/jmap/ws", h.authed(h.webSocket))
	r.Get("/jmap/render/{accountId}/{emailId}", h.cookieOnly(h.render))
	r.Get("/jmap/image", h.cookieOnly(h.image))
	r.Get("/jmap/avatar/contact/{contactId}", h.authed(h.avatarContact))
	r.Get("/jmap/avatar/bimi/{domain}", h.authed(h.avatarBIMI))
	r.Options("/jmap/*", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
}

type handler struct {
	s *Server
	o HTTPOptions
}

type ctxKey struct{}

func identityOf(r *http.Request) *auth.Identity { return r.Context().Value(ctxKey{}).(*auth.Identity) }

func (h *handler) problem(w http.ResponseWriter, p *Problem) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

// identify authenticates the request: an API key (Bearer), an app
// password (Basic), or the web session cookie. cookie reports the last.
func (h *handler) identify(r *http.Request) (id *auth.Identity, cookie bool, err error) {
	m := auth.Meta{IP: h.o.ClientIP(r), UserAgent: r.UserAgent()}
	authz := r.Header.Get("Authorization")
	switch {
	case strings.HasPrefix(authz, "Bearer "):
		id, err = h.o.Auth.VerifyAPIKey(r.Context(), strings.TrimSpace(authz[len("Bearer "):]), m)
		return id, false, err
	case strings.HasPrefix(authz, "Basic "):
		user, pass, ok := r.BasicAuth()
		if !ok {
			return nil, false, apperr.ErrUnauthorized
		}
		id, err = h.o.Auth.VerifyAppPassword(r.Context(), user, pass, m)
		return id, false, err
	case authz != "":
		return nil, false, apperr.ErrUnauthorized
	}
	c, cerr := r.Cookie(h.o.SessionCookie)
	if cerr != nil {
		return nil, false, apperr.ErrUnauthorized
	}
	id, err = h.o.Auth.Authenticate(r.Context(), c.Value)
	if err != nil {
		return nil, true, err
	}
	// The web app's routes check the two-step sign-in policy themselves;
	// JMAP must too, or the web session would reach mail without it. App
	// passwords and keys were checked when they were verified.
	if err := h.o.Auth.CheckSecondFactor(r.Context(), id); err != nil {
		return nil, true, err
	}
	return id, true, nil
}

// sameOrigin rejects cross-site requests that ride on the session cookie.
func (h *handler) sameOrigin(r *http.Request) bool {
	pub := h.publicFor(r)
	want := pub.Scheme + "://" + pub.Host
	origin := r.Header.Get("Origin")
	site := r.Header.Get("Sec-Fetch-Site")
	if origin != "" && origin != want {
		return false
	}
	if site != "" && site != "same-origin" && site != "none" {
		return false
	}
	// WebSocket handshakes and state-changing requests must say where they
	// come from.
	if (r.Method != http.MethodGet || r.Header.Get("Upgrade") != "") && origin == "" && site == "" {
		return false
	}
	return true
}

func (h *handler) authed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, cookie, err := h.identify(r)
		if err != nil {
			var ae *apperr.Error
			status := http.StatusUnauthorized
			if errors.As(err, &ae) && ae.Status == http.StatusTooManyRequests {
				status = ae.Status
				w.Header().Set("Retry-After", "60")
			} else if errors.As(err, &ae) && ae.Status == http.StatusForbidden {
				// Signed in, but the workspace's policy refuses them
				// (two-step sign-in not set up): say why, and do not ask
				// for other credentials.
				h.problem(w, &Problem{Type: "about:blank", Status: ae.Status, Detail: ae.Message})
				return
			} else if !errors.As(err, &ae) {
				h.s.logger.ErrorContext(r.Context(), "jmap: authenticate", "error", err)
				status = http.StatusInternalServerError
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="Mailsail", Basic realm="Mailsail", charset="UTF-8"`)
			h.problem(w, &Problem{Type: "about:blank", Status: status, Detail: http.StatusText(status)})
			return
		}
		if cookie && !h.sameOrigin(r) {
			h.problem(w, &Problem{Type: "about:blank", Status: http.StatusForbidden, Detail: "cross-site requests are not allowed"})
			return
		}
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, id)))
	}
}

// cookieOnly is for the endpoints the web client loads in frames and
// image tags.
func (h *handler) cookieOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, cookie, err := h.identify(r)
		if err != nil || !cookie {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, id)))
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (h *handler) session(w http.ResponseWriter, r *http.Request) {
	sess, err := h.s.SessionAt(r.Context(), identityOf(r), h.publicFor(r))
	if err != nil {
		h.s.logger.ErrorContext(r.Context(), "jmap: session", "error", err)
		h.problem(w, &Problem{Type: "about:blank", Status: 500, Detail: "server error"})
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

// accountsFor applies an API key's scope to the user's accounts.
func (s *Server) accountsFor(ctx context.Context, id *auth.Identity) (map[uuid.UUID]*Account, error) {
	accts, err := s.Accounts(ctx, id)
	if err != nil {
		return nil, err
	}
	for mb, a := range accts {
		// A key limited to some mailboxes, or with no mail scope, sees
		// only those it reaches.
		if !id.MayUseMailbox(mb) {
			delete(accts, mb)
			continue
		}
		if id.ReadOnly() {
			a.Permission = "read"
		}
	}
	return accts, nil
}

func (h *handler) api(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	if !h.s.requests.acquire(id.UserID) {
		h.problem(w, &Problem{Type: ProblemLimit, Status: http.StatusTooManyRequests, Limit: "maxConcurrentRequests", Detail: "too many concurrent requests"})
		return
	}
	defer h.s.requests.release(id.UserID)
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		h.problem(w, &Problem{Type: ProblemNotJSON, Status: 400, Detail: "send application/json"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxSizeRequest+1))
	if err != nil {
		h.problem(w, &Problem{Type: ProblemNotRequest, Status: 400, Detail: "could not read the request"})
		return
	}
	if len(body) > maxSizeRequest {
		h.problem(w, &Problem{Type: ProblemLimit, Status: 400, Limit: "maxSizeRequest", Detail: "the request is too large"})
		return
	}
	resp, p := h.s.handle(r.Context(), id, body)
	if p != nil {
		h.problem(w, p)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// handle parses and executes a request body.
func (s *Server) handle(ctx context.Context, id *auth.Identity, body []byte) (*Response, *Problem) {
	if !json.Valid(body) {
		return nil, &Problem{Type: ProblemNotJSON, Status: 400, Detail: "the request is not JSON"}
	}
	var req Request
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(&req); err != nil || req.Using == nil || req.MethodCalls == nil {
		return nil, &Problem{Type: ProblemNotRequest, Status: 400, Detail: "the request is not a JMAP Request object"}
	}
	return s.Execute(ctx, id, &req)
}

func (h *handler) upload(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	accts, err := h.s.accountsFor(r.Context(), id)
	if err != nil {
		h.problem(w, &Problem{Type: "about:blank", Status: 500, Detail: "server error"})
		return
	}
	acctID, _ := uuid.Parse(chi.URLParam(r, "accountId"))
	a, ok := accts[acctID]
	if !ok {
		h.problem(w, &Problem{Type: "about:blank", Status: http.StatusNotFound, Detail: "accountNotFound"})
		return
	}
	if a.ReadOnly() {
		h.problem(w, &Problem{Type: "about:blank", Status: http.StatusForbidden, Detail: "accountReadOnly"})
		return
	}
	if !h.s.uploads.acquire(id.UserID) {
		h.problem(w, &Problem{Type: ProblemLimit, Status: http.StatusTooManyRequests, Limit: "maxConcurrentUpload", Detail: "too many concurrent uploads"})
		return
	}
	defer h.s.uploads.release(id.UserID)
	data, err := io.ReadAll(io.LimitReader(r.Body, maxSizeUpload+1))
	if err != nil {
		h.problem(w, &Problem{Type: "about:blank", Status: 400, Detail: "could not read the upload"})
		return
	}
	if len(data) > maxSizeUpload {
		h.problem(w, &Problem{Type: ProblemLimit, Status: http.StatusRequestEntityTooLarge, Limit: "maxSizeUpload", Detail: "the file is too large"})
		return
	}
	typ := r.Header.Get("Content-Type")
	if t, params, err := mime.ParseMediaType(typ); err == nil {
		typ = mime.FormatMediaType(t, params)
	} else {
		typ = "application/octet-stream"
	}
	blobID, err := h.s.Upload(r.Context(), a, data, typ)
	if err != nil {
		h.s.logger.ErrorContext(r.Context(), "jmap: upload", "error", err)
		h.problem(w, &Problem{Type: "about:blank", Status: 500, Detail: "server error"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"accountId": a.ID.String(), "blobId": blobID.String(), "type": typ, "size": len(data)})
}

// Upload stores a blob for an account.
func (s *Server) Upload(ctx context.Context, a *Account, data []byte, typ string) (uuid.UUID, error) {
	key, sum, err := store.PutRaw(ctx, s.blobs, a.TenantID, data)
	if err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	err = s.store.TenantTx(ctx, a.TenantID, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		blob, err := q.UpsertBlob(ctx, dbgen.UpsertBlobParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: a.TenantID, StorageKey: key, Size: int64(len(data)), Sha256: sum,
		})
		if err != nil {
			return err
		}
		id = blob.ID
		tag, err := tx.Exec(ctx, `INSERT INTO jmap_uploads (blob_id, mailbox_id, tenant_id, type) VALUES ($1, $2, $3, $4)
			ON CONFLICT (mailbox_id, blob_id) DO NOTHING`, blob.ID, a.ID, a.TenantID, typ)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			return nil // the upload row holds the reference just taken
		}
		// Uploaded before: keep the one reference and restart its expiry.
		if err := q.ReleaseBlob(ctx, blob.ID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE jmap_uploads SET created_at = now(), type = $3 WHERE blob_id = $1 AND mailbox_id = $2`, blob.ID, a.ID, typ)
		return err
	})
	return id, err
}

func (h *handler) download(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	accts, err := h.s.accountsFor(r.Context(), id)
	if err != nil {
		http.Error(w, "server error", 500)
		return
	}
	acctID, _ := uuid.Parse(chi.URLParam(r, "accountId"))
	a, ok := accts[acctID]
	if !ok {
		http.NotFound(w, r)
		return
	}
	info, err := h.s.readBlob(r.Context(), a, chi.URLParam(r, "blobId"))
	if errors.Is(err, errBlobNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		h.s.logger.ErrorContext(r.Context(), "jmap: download", "error", err)
		http.Error(w, "server error", 500)
		return
	}
	typ := r.URL.Query().Get("accept")
	if t, params, err := mime.ParseMediaType(typ); err == nil && strings.Contains(t, "/") {
		typ = mime.FormatMediaType(t, params)
	} else {
		typ = info.typ
	}
	name := chi.URLParam(r, "name")
	hd := w.Header()
	hd.Set("Content-Type", typ)
	hd.Set("Content-Length", strconv.Itoa(len(info.data)))
	disp := "attachment"
	if r.URL.Query().Get("inline") == "1" && isInlineMediaType(typ) && !strings.Contains(typ, "svg") {
		disp = "inline"
	}
	hd.Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": name}))
	// Downloaded content is never a page of this site.
	hd.Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; sandbox")
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Cache-Control", "private, max-age=3600")
	sum := sha256.Sum256(info.data)
	etag := fmt.Sprintf(`"%x"`, sum[:12])
	hd.Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(info.data)
}

func (h *handler) eventSource(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", 500)
		return
	}
	q := r.URL.Query()
	var types map[string]bool
	if t := q.Get("types"); t != "" && t != "*" {
		types = set(strings.Split(t, ","))
	}
	closeAfter := q.Get("closeafter") == "state"
	ping := 0
	if p, err := strconv.Atoi(q.Get("ping")); err == nil && p > 0 {
		ping = max(p, 10) // at least 10 s
	}
	accts, err := h.s.accountsFor(r.Context(), id)
	if err != nil {
		http.Error(w, "server error", 500)
		return
	}
	sub := h.s.hub.Subscribe(accts)
	defer sub.Close()
	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-cache")
	hd.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	// The first event says where the client stands, unless it only wants
	// the next change.
	sc, err := sub.Changes(r.Context(), types, closeAfter)
	if err != nil {
		return
	}
	if !closeAfter {
		fmt.Fprintf(w, "event: state\ndata: %s\n\n", marshalStateChange(sc))
	}
	flusher.Flush()
	var tick <-chan time.Time
	if ping > 0 {
		t := time.NewTicker(time.Duration(ping) * time.Second)
		defer t.Stop()
		tick = t.C
	}
	// Connections end now and then, so a lost one is noticed.
	limit := time.NewTimer(30 * time.Minute)
	defer limit.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-limit.C:
			return
		case <-tick:
			fmt.Fprintf(w, "event: ping\ndata: {\"interval\":%d}\n\n", ping)
			flusher.Flush()
		case <-sub.C:
			sc, err := sub.Changes(r.Context(), types, false)
			if err != nil {
				return
			}
			if len(sc.Changed) == 0 {
				continue
			}
			fmt.Fprintf(w, "event: state\ndata: %s\n\n", marshalStateChange(sc))
			flusher.Flush()
			if closeAfter {
				return
			}
		}
	}
}

// webSocket speaks JMAP over WebSocket (RFC 8887).
func (h *handler) webSocket(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		Subprotocols: []string{"jmap"},
		// Origin is checked by authed for cookie requests; token clients
		// are not browsers.
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	if conn.Subprotocol() != "jmap" {
		_ = conn.Close(websocket.StatusPolicyViolation, "use the jmap subprotocol")
		return
	}
	conn.SetReadLimit(maxSizeRequest)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	out := make(chan []byte, 16)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case msg := <-out:
				wctx, c := context.WithTimeout(ctx, 30*time.Second)
				err := conn.Write(wctx, websocket.MessageText, msg)
				c()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()
	send := func(v any) {
		b, _ := json.Marshal(v)
		select {
		case out <- b:
		case <-ctx.Done():
		}
	}

	var (
		sub      *Subscription
		pushStop context.CancelFunc
	)
	stopPush := func() {
		if pushStop != nil {
			pushStop()
			pushStop = nil
		}
		if sub != nil {
			sub.Close()
			sub = nil
		}
	}
	defer stopPush()

	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageText {
			send(map[string]any{"@type": "RequestError", "type": ProblemNotJSON, "status": 400, "detail": "send text frames"})
			continue
		}
		var head struct {
			Type      string   `json:"@type"`
			ID        *string  `json:"id"`
			DataTypes []string `json:"dataTypes"`
		}
		if err := json.Unmarshal(data, &head); err != nil {
			send(map[string]any{"@type": "RequestError", "type": ProblemNotJSON, "status": 400, "detail": "not JSON"})
			continue
		}
		switch head.Type {
		case "Request":
			if !h.s.requests.acquire(id.UserID) {
				send(map[string]any{"@type": "RequestError", "requestId": head.ID, "type": ProblemLimit, "status": 429, "limit": "maxConcurrentRequests"})
				continue
			}
			resp, p := h.s.handle(ctx, id, data)
			h.s.requests.release(id.UserID)
			if p != nil {
				send(map[string]any{"@type": "RequestError", "requestId": head.ID, "type": p.Type, "status": p.Status, "detail": p.Detail, "limit": p.Limit})
				continue
			}
			send(map[string]any{"@type": "Response", "requestId": head.ID, "methodResponses": resp.MethodResponses,
				"sessionState": resp.SessionState, "createdIds": resp.CreatedIDs})
		case "WebSocketPushEnable":
			stopPush()
			accts, err := h.s.accountsFor(ctx, id)
			if err != nil {
				return
			}
			var types map[string]bool
			if head.DataTypes != nil {
				types = set(head.DataTypes)
			}
			sub = h.s.hub.Subscribe(accts)
			pctx, pcancel := context.WithCancel(ctx)
			pushStop = pcancel
			go func(sub *Subscription) {
				if _, err := sub.Changes(pctx, types, true); err != nil {
					return
				}
				for {
					select {
					case <-pctx.Done():
						return
					case <-sub.C:
						sc, err := sub.Changes(pctx, types, false)
						if err != nil {
							return
						}
						if len(sc.Changed) > 0 {
							send(sc)
						}
					}
				}
			}(sub)
		case "WebSocketPushDisable":
			stopPush()
		default:
			send(map[string]any{"@type": "RequestError", "requestId": head.ID, "type": ProblemNotRequest, "status": 400, "detail": "unknown @type"})
		}
	}
}
