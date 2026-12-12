// Package webhook sends a workspace's events to the HTTPS endpoints its
// admins subscribe. Each request is signed with the endpoint's secret and
// retried from the queue for about a day; an endpoint that keeps failing
// for that long is disabled and the admins are told.
package webhook

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/events"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
	"github.com/mailsail-app/mailsail/internal/netguard"
	"github.com/mailsail-app/mailsail/internal/queue"
	"github.com/mailsail-app/mailsail/internal/secretbox"
	"github.com/mailsail-app/mailsail/internal/storage"
)

// Limits.
const (
	MaxEndpoints   = 20
	maxURLLen      = 2000
	maxDescription = 200
	// RotationGrace is how long the previous secret keeps signing after a
	// rotation, so receivers can switch without dropping requests.
	RotationGrace = 24 * time.Hour
	// KeepDeliveries is how long the delivery log is kept.
	KeepDeliveries = 30 * 24 * time.Hour
	secretPurpose  = "webhook-secret"
	recentLimit    = 50
)

// DefaultRetryDelays are the waits between attempts: about 24 hours in all.
var DefaultRetryDelays = []time.Duration{
	30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute,
	time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour, 8 * time.Hour,
}

// Mailer sends system mail; outbound.Service does.
type Mailer interface {
	SendSystem(ctx context.Context, m outbound.SystemMail) error
}

// Service manages endpoints and delivers events to them.
type Service struct {
	store  *db.Store
	box    *secretbox.Box
	blobs  storage.Store
	queue  *queue.Client
	mailer Mailer
	logger *slog.Logger
	http   *http.Client
	// allowPrivate lets endpoints on private and loopback addresses
	// through (tests and development only).
	allowPrivate bool
	delays       []time.Duration
	now          func() time.Time
}

// New creates the service.
func New(store *db.Store, box *secretbox.Box, blobs storage.Store, logger *slog.Logger) *Service {
	return &Service{
		store: store, box: box, blobs: blobs, logger: logger,
		http:   NewClient(),
		delays: DefaultRetryDelays,
		now:    time.Now,
	}
}

// NewClient is the HTTP client deliveries go through: it connects only to
// public addresses (checked after DNS resolution), ignores proxy settings
// and does not follow redirects.
func NewClient() *http.Client {
	dialer := netguard.Dialer(5 * time.Second)
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           dialer.DialContext,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
			MaxIdleConnsPerHost:   2,
			IdleConnTimeout:       30 * time.Second,
		},
		CheckRedirect: noRedirects,
	}
}

// SetQueue sets the queue deliveries run on.
func (s *Service) SetQueue(q *queue.Client) { s.queue = q }

// SetMailer sets how admins are told about a disabled endpoint.
func (s *Service) SetMailer(m Mailer) { s.mailer = m }

// SetHTTPClient replaces the delivery client; allowPrivate also accepts
// endpoints on private addresses. For tests and local development.
// Redirects are never followed, whatever c says.
func (s *Service) SetHTTPClient(c *http.Client, allowPrivate bool) {
	cp := *c
	cp.CheckRedirect = noRedirects
	s.http, s.allowPrivate = &cp, allowPrivate
}

func noRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// SetRetryDelays replaces the waits between attempts (tests).
func (s *Service) SetRetryDelays(d []time.Duration) { s.delays = d }

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// Endpoint is a subscribed URL, without its secret.
type Endpoint struct {
	ID          uuid.UUID   `json:"id"`
	URL         string      `json:"url"`
	Description string      `json:"description"`
	Events      []string    `json:"events"`
	MailboxIDs  []uuid.UUID `json:"mailbox_ids"`
	IncludeBody bool        `json:"include_body"`
	Enabled     bool        `json:"enabled"`
	// DisabledReason says why Mailsail turned the endpoint off.
	DisabledReason      string     `json:"disabled_reason"`
	DisabledAt          *time.Time `json:"disabled_at"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	LastSuccessAt       *time.Time `json:"last_success_at"`
	LastFailureAt       *time.Time `json:"last_failure_at"`
	// PreviousSecretUntil is when the secret replaced by the last rotation
	// stops signing; nil when none does.
	PreviousSecretUntil *time.Time `json:"previous_secret_until"`
	CreatedAt           time.Time  `json:"created_at"`
}

// Created is a new endpoint, or one whose secret was just rotated.
type Created struct {
	Endpoint
	// Secret is shown exactly once.
	Secret string `json:"secret"`
}

// Input creates an endpoint.
type Input struct {
	URL         string      `json:"url"`
	Description string      `json:"description"`
	Events      []string    `json:"events"`
	MailboxIDs  []uuid.UUID `json:"mailbox_ids"`
	IncludeBody bool        `json:"include_body"`
}

// UpdateInput changes an endpoint; nil fields are left alone. Enabling a
// disabled endpoint clears its failure count.
type UpdateInput struct {
	URL         *string      `json:"url,omitempty"`
	Description *string      `json:"description,omitempty"`
	Events      []string     `json:"events,omitempty"`
	MailboxIDs  *[]uuid.UUID `json:"mailbox_ids,omitempty"`
	IncludeBody *bool        `json:"include_body,omitempty"`
	Enabled     *bool        `json:"enabled,omitempty"`
}

const endpointColumns = `id, url, description, events, mailbox_ids, include_body, enabled, disabled_reason, disabled_at,
	consecutive_failures, last_success_at, last_failure_at, previous_until, created_at`

func scanEndpoint(row pgx.Row, now time.Time) (Endpoint, error) {
	var e Endpoint
	var failures int32
	err := row.Scan(&e.ID, &e.URL, &e.Description, &e.Events, &e.MailboxIDs, &e.IncludeBody, &e.Enabled, &e.DisabledReason,
		&e.DisabledAt, &failures, &e.LastSuccessAt, &e.LastFailureAt, &e.PreviousSecretUntil, &e.CreatedAt)
	e.ConsecutiveFailures = int(failures)
	if e.PreviousSecretUntil != nil && !e.PreviousSecretUntil.After(now) {
		e.PreviousSecretUntil = nil
	}
	if e.MailboxIDs == nil {
		e.MailboxIDs = []uuid.UUID{}
	}
	return e, err
}

// List returns the workspace's endpoints, oldest first.
func (s *Service) List(ctx context.Context, id *auth.Identity) ([]Endpoint, error) {
	out := []Endpoint{}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+endpointColumns+` FROM webhook_endpoints ORDER BY created_at, id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			e, err := scanEndpoint(rows, s.now())
			if err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	return out, err
}

func getEndpoint(ctx context.Context, tx pgx.Tx, endpointID uuid.UUID, now time.Time) (Endpoint, error) {
	e, err := scanEndpoint(tx.QueryRow(ctx, `SELECT `+endpointColumns+` FROM webhook_endpoints WHERE id = $1`, endpointID), now)
	return e, apperr.From(err)
}

// Get returns one endpoint.
func (s *Service) Get(ctx context.Context, id *auth.Identity, endpointID uuid.UUID) (Endpoint, error) {
	var e Endpoint
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) (err error) {
		e, err = getEndpoint(ctx, tx, endpointID, s.now())
		return err
	})
	return e, err
}

// checkURL accepts an https URL that does not name a private address. A
// name is not resolved here (its address can change); the delivery client
// checks each address it connects to.
func (s *Service) checkURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	bad := apperr.Invalid("invalid_webhook_url", "Enter the endpoint's full https:// address.")
	if raw == "" || len(raw) > maxURLLen {
		return "", bad
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return "", bad
	}
	if u.Scheme != "https" && !(s.allowPrivate && u.Scheme == "http") {
		return "", apperr.Invalid("https_required", "Webhook endpoints must use https://.")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if s.allowPrivate {
		return u.String(), nil
	}
	private := apperr.Invalid("private_address", "Webhooks only go to addresses on the public internet.")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".local") {
		return "", private
	}
	if ip, err := netip.ParseAddr(host); err == nil && !netguard.Public(ip) {
		return "", private
	}
	if !strings.Contains(host, ".") && net.ParseIP(host) == nil {
		return "", private // a bare name only resolves on a local network
	}
	return u.String(), nil
}

func checkEvents(list []string) ([]string, error) {
	out := []string{}
	for _, ev := range list {
		ev = strings.TrimSpace(ev)
		if !slices.Contains(events.Types, ev) {
			return nil, apperr.Invalid("invalid_event", "Unknown event %q.", ev)
		}
		if !slices.Contains(out, ev) {
			out = append(out, ev)
		}
	}
	if len(out) == 0 {
		return nil, apperr.Invalid("events_required", "Choose at least one event.")
	}
	slices.Sort(out)
	return out, nil
}

// checkMailboxes makes sure every id names one of the workspace's
// mailboxes; another workspace's is not found.
func checkMailboxes(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) ([]uuid.UUID, error) {
	out := []uuid.UUID{}
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return out, nil
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM mailboxes WHERE id = ANY($1)`, out).Scan(&n); err != nil {
		return nil, err
	}
	if n != len(out) {
		return nil, apperr.ErrNotFound
	}
	return out, nil
}

func newSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return SecretPrefix + base64.RawURLEncoding.EncodeToString(b)
}

// Create subscribes a new endpoint and returns it with its secret.
func (s *Service) Create(ctx context.Context, id *auth.Identity, in Input, m auth.Meta) (Created, error) {
	var out Created
	u, err := s.checkURL(in.URL)
	if err != nil {
		return out, err
	}
	evs, err := checkEvents(in.Events)
	if err != nil {
		return out, err
	}
	desc := strings.TrimSpace(in.Description)
	if len(desc) > maxDescription {
		return out, apperr.Invalid("description_too_long", "The description can be at most %d characters.", maxDescription)
	}
	secret := newSecret()
	sealed, err := s.box.Seal([]byte(secret), secretPurpose)
	if err != nil {
		return out, err
	}
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		boxes, err := checkMailboxes(ctx, tx, in.MailboxIDs)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('webhooks:' || $1::text, 0))`, id.TenantID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM webhook_endpoints`).Scan(&n); err != nil {
			return err
		}
		if n >= MaxEndpoints {
			return apperr.Conflict("too_many_webhooks", "A workspace can have at most %d webhook endpoints.", MaxEndpoints)
		}
		epID := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO webhook_endpoints (id, tenant_id, url, description, events, mailbox_ids, include_body, secret_sealed, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, epID, id.TenantID, u, desc, evs, boxes, in.IncludeBody, sealed, id.UserID); err != nil {
			return err
		}
		if out.Endpoint, err = getEndpoint(ctx, tx, epID, s.now()); err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.WebhookCreate,
			Target: u, Detail: map[string]any{"events": evs}, IP: m.IP})
	})
	out.Secret = secret
	return out, err
}

// Update changes an endpoint.
func (s *Service) Update(ctx context.Context, id *auth.Identity, endpointID uuid.UUID, in UpdateInput, m auth.Meta) (Endpoint, error) {
	var out Endpoint
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		cur, err := getEndpoint(ctx, tx, endpointID, s.now())
		if err != nil {
			return err
		}
		next := cur
		if in.URL != nil {
			if next.URL, err = s.checkURL(*in.URL); err != nil {
				return err
			}
		}
		if in.Description != nil {
			next.Description = strings.TrimSpace(*in.Description)
			if len(next.Description) > maxDescription {
				return apperr.Invalid("description_too_long", "The description can be at most %d characters.", maxDescription)
			}
		}
		if in.Events != nil {
			if next.Events, err = checkEvents(in.Events); err != nil {
				return err
			}
		}
		if in.MailboxIDs != nil {
			if next.MailboxIDs, err = checkMailboxes(ctx, tx, *in.MailboxIDs); err != nil {
				return err
			}
		}
		if in.IncludeBody != nil {
			next.IncludeBody = *in.IncludeBody
		}
		if in.Enabled != nil {
			next.Enabled = *in.Enabled
		}
		reenable := next.Enabled && !cur.Enabled
		if _, err := tx.Exec(ctx, `UPDATE webhook_endpoints SET url = $2, description = $3, events = $4, mailbox_ids = $5, include_body = $6,
				enabled = $7,
				disabled_reason = CASE WHEN $7 THEN '' WHEN enabled THEN 'Turned off by an admin.' ELSE disabled_reason END,
				disabled_at = CASE WHEN $7 THEN NULL WHEN enabled THEN now() ELSE disabled_at END,
				consecutive_failures = CASE WHEN $8 THEN 0 ELSE consecutive_failures END,
				updated_at = now()
			WHERE id = $1`, cur.ID, next.URL, next.Description, next.Events, next.MailboxIDs, next.IncludeBody, next.Enabled, reenable); err != nil {
			return err
		}
		if out, err = getEndpoint(ctx, tx, cur.ID, s.now()); err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.WebhookUpdate,
			Target: out.URL, Detail: map[string]any{"enabled": out.Enabled, "events": out.Events}, IP: m.IP})
	})
	return out, err
}

// Delete removes an endpoint with its delivery log. Deliveries still
// queued find it gone and stop.
func (s *Service) Delete(ctx context.Context, id *auth.Identity, endpointID uuid.UUID, m auth.Meta) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		var u string
		if err := tx.QueryRow(ctx, `DELETE FROM webhook_endpoints WHERE id = $1 RETURNING url`, endpointID).Scan(&u); err != nil {
			return apperr.From(err)
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.WebhookDelete, Target: u, IP: m.IP})
	})
}

// RotateSecret gives the endpoint a new secret. The old one also signs
// requests for RotationGrace more, so a receiver can accept either while
// it switches.
func (s *Service) RotateSecret(ctx context.Context, id *auth.Identity, endpointID uuid.UUID, m auth.Meta) (Created, error) {
	var out Created
	secret := newSecret()
	sealed, err := s.box.Seal([]byte(secret), secretPurpose)
	if err != nil {
		return out, err
	}
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE webhook_endpoints SET previous_secret_sealed = secret_sealed, previous_until = $2,
			secret_sealed = $3, updated_at = now() WHERE id = $1`, endpointID, s.now().Add(RotationGrace), sealed)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.ErrNotFound
		}
		if out.Endpoint, err = getEndpoint(ctx, tx, endpointID, s.now()); err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.WebhookRotate, Target: out.URL, IP: m.IP})
	})
	out.Secret = secret
	return out, err
}

// Delivery is one event sent, or being sent, to an endpoint.
type Delivery struct {
	ID             uuid.UUID       `json:"id"`
	EndpointID     uuid.UUID       `json:"endpoint_id"`
	EventID        uuid.UUID       `json:"event_id"`
	EventType      string          `json:"event_type"`
	Data           json.RawMessage `json:"data"`
	Status         string          `json:"status"`
	Attempts       int             `json:"attempts"`
	ResponseStatus *int            `json:"response_status"`
	ResponseBody   string          `json:"response_body"`
	Error          string          `json:"error"`
	DurationMS     *int            `json:"duration_ms"`
	NextAttemptAt  *time.Time      `json:"next_attempt_at"`
	RedeliveryOf   *uuid.UUID      `json:"redelivery_of"`
	OccurredAt     time.Time       `json:"occurred_at"`
	CreatedAt      time.Time       `json:"created_at"`
	FinishedAt     *time.Time      `json:"finished_at"`
}

const deliveryColumns = `id, endpoint_id, event_id, event_type, data, status, attempts, response_status, response_body, error,
	duration_ms, next_attempt_at, redelivery_of, occurred_at, created_at, finished_at`

func scanDelivery(row pgx.Row) (Delivery, error) {
	var d Delivery
	var attempts int32
	var status, duration *int32
	err := row.Scan(&d.ID, &d.EndpointID, &d.EventID, &d.EventType, &d.Data, &d.Status, &attempts, &status, &d.ResponseBody, &d.Error,
		&duration, &d.NextAttemptAt, &d.RedeliveryOf, &d.OccurredAt, &d.CreatedAt, &d.FinishedAt)
	d.Attempts = int(attempts)
	if status != nil {
		v := int(*status)
		d.ResponseStatus = &v
	}
	if duration != nil {
		v := int(*duration)
		d.DurationMS = &v
	}
	return d, err
}

func getDelivery(ctx context.Context, tx pgx.Tx, endpointID, deliveryID uuid.UUID) (Delivery, error) {
	d, err := scanDelivery(tx.QueryRow(ctx, `SELECT `+deliveryColumns+` FROM webhook_deliveries WHERE id = $1 AND endpoint_id = $2`, deliveryID, endpointID))
	return d, apperr.From(err)
}

// Deliveries returns an endpoint's most recent deliveries, newest first.
func (s *Service) Deliveries(ctx context.Context, id *auth.Identity, endpointID uuid.UUID) ([]Delivery, error) {
	out := []Delivery{}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := getEndpoint(ctx, tx, endpointID, s.now()); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+deliveryColumns+` FROM webhook_deliveries WHERE endpoint_id = $1
			ORDER BY created_at DESC, id DESC LIMIT $2`, endpointID, recentLimit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			d, err := scanDelivery(rows)
			if err != nil {
				return err
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}

// Redeliver sends a delivery's event again, as a new delivery with the
// same event id (receivers can use it to drop repeats).
func (s *Service) Redeliver(ctx context.Context, id *auth.Identity, endpointID, deliveryID uuid.UUID) (Delivery, error) {
	var out Delivery
	if s.queue == nil {
		return out, errors.New("webhook: no queue")
	}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		ep, err := getEndpoint(ctx, tx, endpointID, s.now())
		if err != nil {
			return err
		}
		if !ep.Enabled {
			return apperr.Conflict("webhook_disabled", "Turn the endpoint on before redelivering to it.")
		}
		orig, err := getDelivery(ctx, tx, endpointID, deliveryID)
		if err != nil {
			return err
		}
		newID := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO webhook_deliveries (id, tenant_id, endpoint_id, event_id, event_type, data, mailbox_id, redelivery_of, occurred_at)
			SELECT $1, tenant_id, endpoint_id, event_id, event_type, data, mailbox_id, id, occurred_at FROM webhook_deliveries WHERE id = $2`,
			newID, orig.ID); err != nil {
			return err
		}
		if out, err = getDelivery(ctx, tx, endpointID, newID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "RESET ROLE"); err != nil {
			return err
		}
		_, err = s.queue.InsertTx(ctx, tx, DeliverArgs{TenantID: id.TenantID, DeliveryID: newID}, s.insertOpts())
		return err
	})
	return out, err
}

// SendTest sends a webhook.test event to the endpoint at once, whether or
// not it is enabled, and returns the result. It is not retried.
func (s *Service) SendTest(ctx context.Context, id *auth.Identity, endpointID uuid.UUID) (Delivery, error) {
	var deliveryID uuid.UUID
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		ep, err := getEndpoint(ctx, tx, endpointID, s.now())
		if err != nil {
			return err
		}
		data, _ := json.Marshal(map[string]any{"endpoint_id": ep.ID, "requested_by": id.UserID})
		deliveryID = uuid.Must(uuid.NewV7())
		_, err = tx.Exec(ctx, `INSERT INTO webhook_deliveries (id, tenant_id, endpoint_id, event_id, event_type, data, occurred_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, deliveryID, id.TenantID, ep.ID, uuid.Must(uuid.NewV7()), events.Test, data, s.now())
		return err
	})
	if err != nil {
		return Delivery{}, err
	}
	if _, err := s.attempt(ctx, id.TenantID, deliveryID, true); err != nil {
		return Delivery{}, err
	}
	var out Delivery
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) (err error) {
		out, err = getDelivery(ctx, tx, endpointID, deliveryID)
		return err
	})
	return out, err
}
