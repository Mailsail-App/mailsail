package inbound

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
)

// SourceHTTP is mail handed over by HTTP, by a receiver in front of
// Mailsail such as a Cloudflare Email Worker, where port 25 cannot be
// reached.
const SourceHTTP = "http"

// MaxHTTPRecipients bounds the recipients of one HTTP delivery.
const MaxHTTPRecipients = 100

// HTTPReceiver serves POST /hooks/inbound: a message received elsewhere,
// handed over as it came. The sender authenticates with the shared secret
// (MAILSAIL_INBOUND_HTTP_SECRET) as a Bearer token; the envelope comes in
// the X-Mailsail-Mail-From and X-Mailsail-Rcpt-To headers (recipients
// separated by commas) and the message, unchanged, is the body.
//
// Answers: 200 accepted; 413 too large and 422 no such recipient, which
// the sender should bounce; 401 wrong secret; 400 a malformed request;
// 503 try again later.
type HTTPReceiver struct {
	svc      *Service
	secret   [32]byte
	hostname string
	maxBytes int64
}

// NewHTTPReceiver returns the handler, or nil when secret is empty.
func (s *Service) NewHTTPReceiver(secret, hostname string, maxBytes int64) *HTTPReceiver {
	if secret == "" {
		return nil
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxMessageBytes
	}
	return &HTTPReceiver{svc: s, secret: sha256.Sum256([]byte(secret)), hostname: hostname, maxBytes: maxBytes}
}

func (h *HTTPReceiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx, span := otel.Tracer("mailsail/inbound").Start(r.Context(), "inbound.http")
	defer span.End()
	m := h.svc.metrics.Messages

	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	sum := sha256.Sum256([]byte(token))
	if !ok || subtle.ConstantTimeCompare(sum[:], h.secret[:]) != 1 {
		httpReply(w, http.StatusUnauthorized, "unauthorized", "")
		return
	}
	from := strings.TrimSpace(r.Header.Get("X-Mailsail-Mail-From"))
	if strings.ContainsAny(from, "\r\n") {
		httpReply(w, http.StatusBadRequest, "invalid", "bad sender")
		return
	}
	var addrs []string
	for _, a := range strings.Split(r.Header.Get("X-Mailsail-Rcpt-To"), ",") {
		if a = strings.TrimSpace(a); a != "" {
			addrs = append(addrs, a)
		}
	}
	if len(addrs) == 0 || len(addrs) > MaxHTTPRecipients {
		httpReply(w, http.StatusBadRequest, "invalid", fmt.Sprintf("between 1 and %d recipients", MaxHTTPRecipients))
		return
	}
	if r.ContentLength > h.maxBytes {
		m.WithLabelValues(SourceHTTP, "rejected").Inc()
		httpReply(w, http.StatusRequestEntityTooLarge, "too_large", "message too large")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, h.maxBytes+1))
	if err != nil {
		httpReply(w, http.StatusBadRequest, "invalid", "unreadable body")
		return
	}
	if int64(len(body)) > h.maxBytes {
		m.WithLabelValues(SourceHTTP, "rejected").Inc()
		httpReply(w, http.StatusRequestEntityTooLarge, "too_large", "message too large")
		return
	}
	if len(body) == 0 {
		httpReply(w, http.StatusBadRequest, "invalid", "empty message")
		return
	}

	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	var rcpts []Recipient
	seen := map[string]bool{}
	for _, a := range addrs {
		key := strings.ToLower(a)
		if seen[key] {
			continue
		}
		seen[key] = true
		rc, err := h.svc.Resolve(rctx, a)
		if errors.Is(err, ErrUnknownRecipient) {
			continue
		}
		if err != nil {
			cancel()
			h.svc.logger.ErrorContext(ctx, "inbound http: resolve recipient", "error", err)
			httpReply(w, http.StatusServiceUnavailable, "try_later", "temporary failure")
			return
		}
		rcpts = append(rcpts, rc)
	}
	cancel()
	if len(rcpts) == 0 {
		m.WithLabelValues(SourceHTTP, "rejected").Inc()
		httpReply(w, http.StatusUnprocessableEntity, "no_such_user", "no such user here")
		return
	}

	actx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	raw := h.traceHeaders(from, body)
	// The client's address is not known here, so SPF is not checked; DKIM
	// and DMARC (through DKIM) are.
	env := Envelope{Source: SourceHTTP, MailFrom: from, Recipients: rcpts}
	if err := h.svc.Accept(actx, env, raw); err != nil {
		httpReply(w, http.StatusServiceUnavailable, "try_later", "temporary failure")
		return
	}
	httpReply(w, http.StatusOK, "ok", "")
}

func (h *HTTPReceiver) traceHeaders(from string, body []byte) []byte {
	var id [8]byte
	_, _ = rand.Read(id[:])
	var b bytes.Buffer
	b.Grow(len(body) + 256)
	fmt.Fprintf(&b, "Return-Path: <%s>\r\n", sanitizeHeader(from))
	fmt.Fprintf(&b, "Received: by %s (Mailsail) with HTTPS id %s;\r\n\t%s\r\n",
		h.hostname, hex.EncodeToString(id[:]), h.svc.now().UTC().Format(time.RFC1123Z))
	b.Write(body)
	return b.Bytes()
}

func httpReply(w http.ResponseWriter, status int, result, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"result": result, "message": message})
}
