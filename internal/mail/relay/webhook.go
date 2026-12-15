package relay

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/inbound"
	"github.com/mailsail-app/mailsail/internal/mail/msgauth"
)

// maxWebhookBody bounds a webhook request (SNS messages are at most 256 KB).
const maxWebhookBody = 1 << 20

// HandleWebhook serves POST /hooks/provider/{kind}/{id}. Nothing is
// stored unless the request's signature checks out (401 otherwise). A 5xx
// answer makes the relay retry; 200 means the message is safe or will
// never be deliverable. The id is PlatformHookID for the server's own relay.
func (s *Service) HandleWebhook(w http.ResponseWriter, r *http.Request, kind, rawID, clientIP string) {
	ctx, span := otel.Tracer("mailsail/relay").Start(r.Context(), "relay.webhook")
	defer span.End()
	result := "error"
	defer func() { s.metrics.Webhooks.WithLabelValues(metricKind(kind), result).Inc() }()

	if s.limiter.Exceeded(clientIP) {
		result = "rate_limited"
		reply(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	s.limiter.Add(clientIP)

	platform := kind == KindSES && rawID == PlatformHookID && s.platform != nil
	id, err := uuid.Parse(rawID)
	if platform {
		err = nil
	}
	if err != nil || (kind != KindSES && kind != KindResend && kind != KindPostmark) {
		result = "invalid"
		reply(w, http.StatusNotFound, "not_found")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBody+1))
	if err != nil {
		reply(w, http.StatusBadRequest, "unreadable_body")
		return
	}
	if len(body) > maxWebhookBody {
		result = "invalid"
		reply(w, http.StatusRequestEntityTooLarge, "too_large")
		return
	}
	if platform {
		status, res := s.handleSES(ctx, dbgen.SenderProvider{Kind: KindSES, Outbound: true, Platform: true}, *s.platform, body)
		result = res
		reply(w, status, result)
		return
	}
	var p dbgen.SenderProvider
	err = s.store.System(ctx, func(q *dbgen.Queries) error {
		p, err = q.GetProviderAnyTenant(ctx, dbgen.GetProviderAnyTenantParams{ID: id, Kind: kind})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && p.Status != "active") {
		result = "invalid"
		reply(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		s.logger.ErrorContext(ctx, "relay webhook: load provider", "error", err)
		reply(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	cfg, err := s.open(p)
	if err != nil {
		s.logger.ErrorContext(ctx, "relay webhook: decrypt provider config", "provider_id", p.ID, "error", err)
		reply(w, http.StatusInternalServerError, "internal")
		return
	}

	var status int
	switch kind {
	case KindSES:
		status, result = s.handleSES(ctx, p, cfg, body)
	case KindResend:
		status, result = s.handleResend(ctx, p, cfg, r.Header, body)
	case KindPostmark:
		status, result = s.handlePostmark(ctx, p, cfg, r, body)
	}
	reply(w, status, result)
}

func (s *Service) handleSES(ctx context.Context, p dbgen.SenderProvider, cfg Config, body []byte) (int, string) {
	m, err := parseSNS(body)
	if err != nil {
		return http.StatusUnauthorized, "unauthorized" // unsigned or not SNS
	}
	// Received mail comes from the receipt rule's topic, delivery events
	// from the configuration set's; anything else is not for this relay.
	receiving := p.Inbound && cfg.TopicARN != "" && m.TopicArn == cfg.TopicARN
	events := p.Outbound && cfg.EventsTopicARN != "" && m.TopicArn == cfg.EventsTopicARN
	if !receiving && !events {
		return http.StatusUnauthorized, "unauthorized"
	}
	if err := s.verifySNS(ctx, m); err != nil {
		if errors.Is(err, errBadSignature) {
			return http.StatusUnauthorized, "unauthorized"
		}
		s.logger.WarnContext(ctx, "relay webhook: SNS verification", "provider_id", p.ID, "error", err)
		return http.StatusServiceUnavailable, "error"
	}
	switch m.Type {
	case "SubscriptionConfirmation":
		if err := s.confirmSubscription(ctx, m); err != nil {
			s.logger.WarnContext(ctx, "relay webhook: SNS subscription", "provider_id", p.ID, "error", err)
			return http.StatusBadGateway, "error"
		}
		s.logger.InfoContext(ctx, "relay webhook: SNS subscription confirmed", "provider_id", p.ID)
		return http.StatusOK, "ok"
	case "UnsubscribeConfirmation":
		return http.StatusOK, "ok"
	}
	var n sesNotification
	if err := json.Unmarshal([]byte(m.Message), &n); err != nil {
		return http.StatusOK, "ignored"
	}
	if t := n.kind(); t != "Received" {
		if !events {
			return http.StatusOK, "ignored"
		}
		evs := sesEvents(&n, m.MessageID)
		if p.Platform {
			return s.recordPlatformEvents(ctx, evs)
		}
		return s.recordEvents(ctx, p, evs)
	}
	if !receiving {
		return http.StatusOK, "ignored"
	}
	raw, err := sesContent(&n)
	if err != nil {
		s.logger.ErrorContext(ctx, "relay webhook: SES message dropped", "provider_id", p.ID, "error", err)
		s.metrics.Messages.WithLabelValues(inbound.SourceSES, "rejected").Inc()
		return http.StatusOK, "unsupported"
	}
	verdicts := &inbound.RelayVerdicts{
		Auth: msgauth.FromRelay(inbound.SourceSES, "", n.Receipt.SPFVerdict.Status, n.Receipt.DKIMVerdict.Status,
			n.Receipt.DMARCVerdict.Status, n.Receipt.DMARCPolicy),
		Spam: n.Receipt.SpamVerdict.Status, Virus: n.Receipt.VirusVerdict.Status,
	}
	return s.deliver(ctx, p, inbound.SourceSES, m.MessageID, n.Mail.Source, n.Receipt.Recipients, verdicts, raw)
}

func (s *Service) handleResend(ctx context.Context, p dbgen.SenderProvider, cfg Config, h http.Header, body []byte) (int, string) {
	if err := verifySvix(cfg.WebhookSecret, h, body, s.now()); err != nil {
		return http.StatusUnauthorized, "unauthorized"
	}
	var ev resendEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		return http.StatusBadRequest, "invalid"
	}
	if ev.Type != "email.received" {
		if !p.Outbound {
			return http.StatusOK, "ignored"
		}
		return s.recordEvents(ctx, p, resendEvents(&ev, h.Get("svix-id")))
	}
	if !p.Inbound {
		return http.StatusOK, "ignored"
	}
	if ev.Data.EmailID == "" {
		return http.StatusBadRequest, "invalid"
	}
	email, raw, err := s.fetchResend(ctx, cfg.APIKey, ev.Data.EmailID, s.maxMessageBytes())
	if errors.Is(err, errTooLarge) {
		s.metrics.Messages.WithLabelValues(inbound.SourceResend, "rejected").Inc()
		return http.StatusOK, "too_large"
	}
	if err != nil {
		s.logger.WarnContext(ctx, "relay webhook: Resend download", "provider_id", p.ID, "error", err)
		return http.StatusBadGateway, "error"
	}
	rcpts := ev.Data.ReceivedFor
	if len(rcpts) == 0 {
		rcpts = append(append(append([]string{}, ev.Data.To...), ev.Data.Cc...), ev.Data.Bcc...)
	}
	verdicts := &inbound.RelayVerdicts{Auth: msgauth.FromRelay(inbound.SourceResend, "",
		email.Authentication.SPF, email.Authentication.DKIM, email.Authentication.DMARC, "")}
	return s.deliver(ctx, p, inbound.SourceResend, ev.Data.EmailID, ev.Data.From, rcpts, verdicts, raw)
}

// handlePostmark records Postmark's delivery events. Postmark cannot sign
// webhooks; it sends the basic-auth credentials in the webhook URL.
func (s *Service) handlePostmark(ctx context.Context, p dbgen.SenderProvider, cfg Config, r *http.Request, body []byte) (int, string) {
	user, pass, ok := r.BasicAuth()
	if !ok || cfg.HookPassword == "" ||
		subtle.ConstantTimeCompare([]byte(user), []byte(postmarkHookUser)) != 1 ||
		subtle.ConstantTimeCompare([]byte(pass), []byte(cfg.HookPassword)) != 1 {
		return http.StatusUnauthorized, "unauthorized"
	}
	var ev postmarkEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		return http.StatusBadRequest, "invalid"
	}
	return s.recordEvents(ctx, p, postmarkEvents(&ev))
}

// recordEvents passes delivery events on. A failure makes the relay
// retry (503).
func (s *Service) recordEvents(ctx context.Context, p dbgen.SenderProvider, evs []DeliveryEvent) (int, string) {
	if len(evs) == 0 || s.events == nil {
		return http.StatusOK, "ignored"
	}
	if err := s.events.RecordEvents(ctx, p, evs); err != nil {
		s.logger.ErrorContext(ctx, "relay webhook: record delivery events", "provider_id", p.ID, "error", err)
		return http.StatusServiceUnavailable, "error"
	}
	return http.StatusOK, "ok"
}

func (s *Service) maxMessageBytes() int64 { return inbound.DefaultMaxMessageBytes }

// deliver hands a relayed message to the inbound pipeline, for the
// recipients that belong to the provider's workspace.
func (s *Service) deliver(ctx context.Context, p dbgen.SenderProvider, source, externalID, from string, addrs []string, v *inbound.RelayVerdicts, raw []byte) (int, string) {
	if int64(len(raw)) > s.maxMessageBytes() {
		s.metrics.Messages.WithLabelValues(source, "rejected").Inc()
		return http.StatusOK, "too_large"
	}
	var rcpts []inbound.Recipient
	seen := map[string]bool{}
	for _, a := range addrs {
		a = strings.ToLower(strings.TrimSpace(extractAddress(a)))
		if a == "" || seen[a] {
			continue
		}
		seen[a] = true
		r, err := s.inbound.Resolve(ctx, a)
		if errors.Is(err, inbound.ErrUnknownRecipient) {
			continue
		}
		if err != nil {
			return http.StatusServiceUnavailable, "error"
		}
		// A relay only ever delivers into its own workspace.
		if r.TenantID == p.TenantID {
			rcpts = append(rcpts, r)
		}
	}
	if len(rcpts) == 0 {
		s.metrics.Messages.WithLabelValues(source, "rejected").Inc()
		return http.StatusOK, "no_recipients"
	}
	pid := p.ID
	env := inbound.Envelope{Source: source, ProviderID: &pid, MailFrom: extractAddress(from), Recipients: rcpts, Relay: v, ExternalID: externalID}
	if err := s.inbound.Accept(ctx, env, raw); err != nil {
		return http.StatusServiceUnavailable, "error"
	}
	return http.StatusOK, "ok"
}

// extractAddress returns the address in "Name <addr>" or a bare address.
func extractAddress(v string) string {
	if i := strings.LastIndexByte(v, '<'); i >= 0 {
		if j := strings.IndexByte(v[i:], '>'); j > 0 {
			return strings.TrimSpace(v[i+1 : i+j])
		}
	}
	return strings.TrimSpace(v)
}

func metricKind(kind string) string {
	if kind == KindSES || kind == KindResend || kind == KindPostmark {
		return kind
	}
	return "unknown"
}

func reply(w http.ResponseWriter, status int, result string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if status >= 400 {
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": result, "message": http.StatusText(status)}})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"result": result})
}
