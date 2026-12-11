package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
)

// Prefix is where the control-plane API is served.
const Prefix = "/control/v1"

const maxBody = 1 << 20

// Handler serves the control-plane API.
type Handler struct {
	svc      *Service
	key      []byte
	clientIP func(*http.Request) string
	failures *auth.Limiter
}

// NewHandler serves svc to callers holding key.
func NewHandler(svc *Service, key []byte, clientIP func(*http.Request) string) *Handler {
	return &Handler{svc: svc, key: key, clientIP: clientIP, failures: auth.NewLimiter(20, 15*time.Minute)}
}

// route is one endpoint; action names it in the operators' log.
type route struct {
	method, path, action string
	handle               func(r *http.Request, op Operator) (any, error)
}

func (h *Handler) routes() []route {
	s := h.svc
	return []route{
		{"GET", "/tenants", "tenants.list", func(r *http.Request, _ Operator) (any, error) {
			q := r.URL.Query()
			limit, _ := strconv.Atoi(q.Get("limit"))
			offset, _ := strconv.Atoi(q.Get("offset"))
			return s.List(r.Context(), ListInput{Query: q.Get("q"), Status: q.Get("status"), Limit: limit, Offset: offset})
		}},
		{"POST", "/tenants", "tenants.provision", func(r *http.Request, op Operator) (any, error) {
			var in ProvisionInput
			if err := decode(r, &in); err != nil {
				return nil, err
			}
			return s.Provision(r.Context(), in, op)
		}},
		{"GET", "/tenants/{id}", "tenants.view", func(r *http.Request, _ Operator) (any, error) {
			id, err := tenantID(r)
			if err != nil {
				return nil, err
			}
			return s.Get(r.Context(), id)
		}},
		{"PUT", "/tenants/{id}/plan", "tenants.plan", func(r *http.Request, op Operator) (any, error) {
			var in PlanInput
			return withTenant(r, &in, func(id uuid.UUID) (any, error) { return s.SetPlan(r.Context(), id, in, op) })
		}},
		{"PUT", "/tenants/{id}/status", "tenants.status", func(r *http.Request, op Operator) (any, error) {
			var in StatusInput
			return withTenant(r, &in, func(id uuid.UUID) (any, error) { return s.SetStatus(r.Context(), id, in, op) })
		}},
		{"PUT", "/tenants/{id}/billing", "tenants.billing", func(r *http.Request, op Operator) (any, error) {
			var in BillingInput
			return withTenant(r, &in, func(id uuid.UUID) (any, error) { return s.SetBilling(r.Context(), id, in, op) })
		}},
		{"POST", "/tenants/{id}/sending/pause", "tenants.sending_pause", func(r *http.Request, op Operator) (any, error) {
			return withTenant(r, nil, func(id uuid.UUID) (any, error) { return s.SetSending(r.Context(), id, true, op) })
		}},
		{"POST", "/tenants/{id}/sending/resume", "tenants.sending_resume", func(r *http.Request, op Operator) (any, error) {
			return withTenant(r, nil, func(id uuid.UUID) (any, error) { return s.SetSending(r.Context(), id, false, op) })
		}},
		{"DELETE", "/tenants/{id}", "tenants.delete", func(r *http.Request, op Operator) (any, error) {
			return withTenant(r, nil, func(id uuid.UUID) (any, error) { return s.Delete(r.Context(), id, op) })
		}},
		{"POST", "/tenants/{id}/restore", "tenants.restore", func(r *http.Request, op Operator) (any, error) {
			return withTenant(r, nil, func(id uuid.UUID) (any, error) { return s.Restore(r.Context(), id, op) })
		}},
		{"GET", "/actions", "actions.list", func(r *http.Request, _ Operator) (any, error) {
			var id *uuid.UUID
			if v := r.URL.Query().Get("tenant"); v != "" {
				t, err := uuid.Parse(v)
				if err != nil {
					return nil, apperr.ErrNotFound
				}
				id = &t
			}
			limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			return s.Actions(r.Context(), id, limit)
		}},
	}
}

// Mount adds the API to r.
func (h *Handler) Mount(r chi.Router) {
	r.Route(Prefix, func(c chi.Router) {
		for _, rt := range h.routes() {
			c.Method(rt.method, rt.path, h.serve(rt))
		}
		c.NotFound(func(w http.ResponseWriter, _ *http.Request) { writeError(w, apperr.ErrNotFound) })
	})
}

func (h *Handler) serve(rt route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip := h.clientIP(r)
		if h.failures.Exceeded(ip) {
			writeError(w, apperr.New(http.StatusTooManyRequests, "rate_limited", "Too many unsigned requests; try again later."))
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			writeError(w, apperr.New(http.StatusRequestEntityTooLarge, "body_too_large", "The request body is too large."))
			return
		}
		name, nonce, reason := verify(r, h.key, body, h.svc.now())
		if reason == "" {
			var fresh bool
			if fresh, err = h.svc.useNonce(r.Context(), nonce); err != nil {
				writeError(w, err)
				return
			}
			if !fresh {
				reason = "nonce used before"
			}
		}
		if reason != "" {
			h.failures.Add(ip)
			h.svc.logger.WarnContext(r.Context(), "control: request refused", "reason", reason, "ip", ip)
			writeError(w, apperr.New(http.StatusUnauthorized, "invalid_signature", "The request is not correctly signed."))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		op := Operator{Name: name, IP: ip}
		res, err := rt.handle(r, op)

		// Every signed request is logged, whatever its outcome.
		status := http.StatusOK
		var ae *apperr.Error
		if errors.As(err, &ae) {
			status = ae.Status
		} else if err != nil {
			status = http.StatusInternalServerError
		}
		var tid *uuid.UUID
		if id, perr := uuid.Parse(chi.URLParam(r, "id")); perr == nil {
			tid = &id
		} else if p, ok := res.(Provisioned); ok {
			tid = &p.Tenant.ID
		}
		detail := map[string]any{"status": status}
		if rt.method == "GET" && r.URL.RawQuery != "" {
			detail["query"] = r.URL.RawQuery
		}
		if lerr := h.svc.Record(context.WithoutCancel(r.Context()), op, rt.action, tid, detail); lerr != nil {
			h.svc.logger.ErrorContext(r.Context(), "control: record action", "error", lerr)
		}
		if err != nil {
			if ae == nil {
				h.svc.logger.ErrorContext(r.Context(), "control: request failed", "action", rt.action, "error", err)
			}
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

func tenantID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, apperr.ErrNotFound
	}
	return id, nil
}

func withTenant(r *http.Request, in any, fn func(uuid.UUID) (any, error)) (any, error) {
	id, err := tenantID(r)
	if err != nil {
		return nil, err
	}
	if in != nil {
		if err := decode(r, in); err != nil {
			return nil, err
		}
	}
	return fn(id)
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return apperr.Invalid("invalid_json", "The request body is not valid JSON for this endpoint.")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, err error) {
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		ae = apperr.New(http.StatusInternalServerError, "internal_error", "Something went wrong on the server.")
	}
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	body.Error.Code, body.Error.Message = ae.Code, ae.Message
	writeJSON(w, ae.Status, body)
}
