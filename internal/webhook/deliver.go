package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/events"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
	"github.com/mailsail-app/mailsail/internal/netguard"
	"github.com/mailsail-app/mailsail/internal/version"
)

// Sizes.
const (
	maxResponseKept = 1024
	maxBodyPart     = 256 << 10 // text or HTML body, when included
	maxRawRead      = 50 << 20
)

// DeliverArgs is the job that sends one delivery.
type DeliverArgs struct {
	TenantID   uuid.UUID `json:"tenant_id"`
	DeliveryID uuid.UUID `json:"delivery_id"`
}

// Kind implements river.JobArgs.
func (DeliverArgs) Kind() string { return "webhook.deliver" }

// PurgeArgs is the daily job that forgets old deliveries.
type PurgeArgs struct{}

// Kind implements river.JobArgs.
func (PurgeArgs) Kind() string { return "webhook.purge" }

// Register adds the webhook workers to the queue.
func (s *Service) Register(w *river.Workers) {
	river.AddWorker(w, &deliverWorker{s: s})
	river.AddWorker(w, &purgeWorker{s: s})
}

// Periodic is the delivery log's clean-up.
func Periodic() *river.PeriodicJob {
	return river.NewPeriodicJob(river.PeriodicInterval(24*time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return PurgeArgs{}, nil }, &river.PeriodicJobOpts{RunOnStart: true})
}

func (s *Service) insertOpts() *river.InsertOpts {
	return &river.InsertOpts{MaxAttempts: len(s.delays) + 1}
}

// Emit implements events.Sink.
func (s *Service) Emit(ctx context.Context, tenantID uuid.UUID, ev events.Event) {
	if s.queue == nil {
		return
	}
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		return s.enqueue(ctx, tx, tenantID, true, []events.Event{ev})
	})
	if err != nil {
		s.logger.ErrorContext(ctx, "webhook: queue event", "tenant_id", tenantID, "type", ev.Type, "error", err)
	}
}

// EmitTx implements events.Sink.
func (s *Service) EmitTx(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, evs ...events.Event) error {
	if s.queue == nil || len(evs) == 0 {
		return nil
	}
	return s.enqueue(ctx, tx, tenantID, false, evs)
}

type subscriber struct {
	id        uuid.UUID
	events    []string
	mailboxes []uuid.UUID
}

func (sub subscriber) wants(ev events.Event) bool {
	if !slices.Contains(sub.events, ev.Type) {
		return false
	}
	return len(sub.mailboxes) == 0 || ev.MailboxID == nil || slices.Contains(sub.mailboxes, *ev.MailboxID)
}

// enqueue writes a delivery per interested endpoint and queues it. inApp
// says tx is in the application role: the queue's tables need it reset.
func (s *Service) enqueue(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, inApp bool, evs []events.Event) error {
	types := make([]string, 0, len(evs))
	for _, ev := range evs {
		types = append(types, ev.Type)
	}
	// The tenant filter is explicit: outside the application role, row
	// security does not apply.
	rows, err := tx.Query(ctx, `SELECT id, events, mailbox_ids FROM webhook_endpoints
		WHERE tenant_id = $1 AND enabled AND events && $2`, tenantID, types)
	if err != nil {
		return err
	}
	subs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (subscriber, error) {
		var sub subscriber
		err := r.Scan(&sub.id, &sub.events, &sub.mailboxes)
		return sub, err
	})
	if err != nil || len(subs) == 0 {
		return err
	}
	var jobs []river.InsertManyParams
	for _, ev := range evs {
		data, err := json.Marshal(ev.Data)
		if err != nil {
			return fmt.Errorf("webhook: event data: %w", err)
		}
		eventID, at := uuid.Must(uuid.NewV7()), s.now().UTC()
		for _, sub := range subs {
			if !sub.wants(ev) {
				continue
			}
			id := uuid.Must(uuid.NewV7())
			if _, err := tx.Exec(ctx, `INSERT INTO webhook_deliveries (id, tenant_id, endpoint_id, event_id, event_type, data, mailbox_id, occurred_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, id, tenantID, sub.id, eventID, ev.Type, data, ev.MailboxID, at); err != nil {
				return err
			}
			jobs = append(jobs, river.InsertManyParams{Args: DeliverArgs{TenantID: tenantID, DeliveryID: id}, InsertOpts: s.insertOpts()})
		}
	}
	if len(jobs) == 0 {
		return nil
	}
	if inApp {
		if _, err := tx.Exec(ctx, "RESET ROLE"); err != nil {
			return err
		}
	}
	_, err = s.queue.InsertManyTx(ctx, tx, jobs)
	return err
}

type deliverWorker struct {
	river.WorkerDefaults[DeliverArgs]
	s *Service
}

func (w *deliverWorker) Timeout(*river.Job[DeliverArgs]) time.Duration { return 45 * time.Second }

// NextRetry follows the service's retry delays.
func (w *deliverWorker) NextRetry(job *river.Job[DeliverArgs]) time.Time {
	return time.Now().Add(w.s.delay(job.Attempt))
}

func (s *Service) delay(attempt int) time.Duration {
	if len(s.delays) == 0 {
		return time.Minute
	}
	return s.delays[min(max(attempt-1, 0), len(s.delays)-1)]
}

var errAttemptFailed = errors.New("webhook: endpoint did not accept the delivery")

func (w *deliverWorker) Work(ctx context.Context, job *river.Job[DeliverArgs]) error {
	ok, err := w.s.attempt(ctx, job.Args.TenantID, job.Args.DeliveryID, job.Attempt >= job.MaxAttempts)
	if err != nil {
		return err
	}
	if !ok && job.Attempt < job.MaxAttempts {
		return errAttemptFailed // River retries after NextRetry
	}
	return nil
}

type target struct {
	delivery    Delivery
	mailboxID   *uuid.UUID
	url         string
	enabled     bool
	includeBody bool
	secrets     []string
}

// load reads a delivery and its endpoint; nil when either is gone.
func (s *Service) load(ctx context.Context, tenantID, deliveryID uuid.UUID) (*target, error) {
	var t target
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		d, err := scanDelivery(tx.QueryRow(ctx, `SELECT `+deliveryColumns+` FROM webhook_deliveries WHERE id = $1`, deliveryID))
		if err != nil {
			return err
		}
		t.delivery = d
		var sealed, prevSealed []byte
		var prevUntil *time.Time
		if err := tx.QueryRow(ctx, `SELECT d.mailbox_id, e.url, e.enabled, e.include_body, e.secret_sealed, e.previous_secret_sealed, e.previous_until
			FROM webhook_deliveries d JOIN webhook_endpoints e ON e.id = d.endpoint_id WHERE d.id = $1`, deliveryID).
			Scan(&t.mailboxID, &t.url, &t.enabled, &t.includeBody, &sealed, &prevSealed, &prevUntil); err != nil {
			return err
		}
		secret, err := s.box.Open(sealed, secretPurpose)
		if err != nil {
			return err
		}
		t.secrets = []string{string(secret)}
		if prevSealed != nil && prevUntil != nil && prevUntil.After(s.now()) {
			if prev, err := s.box.Open(prevSealed, secretPurpose); err == nil {
				t.secrets = append(t.secrets, string(prev))
			}
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &t, err
}

// attempt makes one attempt at a delivery. last says no retry follows.
// ok is false when the endpoint did not accept it; err is for failures on
// this side.
func (s *Service) attempt(ctx context.Context, tenantID, deliveryID uuid.UUID, last bool) (ok bool, err error) {
	t, err := s.load(ctx, tenantID, deliveryID)
	if err != nil || t == nil {
		return true, err // a deleted endpoint takes its deliveries along
	}
	d := t.delivery
	if d.Status != "pending" {
		return true, nil // finished by an earlier run of this job
	}
	test := d.EventType == events.Test
	if !t.enabled && !test {
		return true, s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE webhook_deliveries SET status = 'cancelled', next_attempt_at = NULL, finished_at = now(),
				error = 'The endpoint is turned off.' WHERE id = $1 AND status = 'pending'`, d.ID)
			return err
		})
	}

	body, err := s.payload(ctx, tenantID, t)
	if err != nil {
		return false, err
	}
	res := s.send(ctx, t, body)

	last = last || test
	var disabled string
	err = s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		status, next := "pending", (*time.Time)(nil)
		switch {
		case res.ok:
			status = "succeeded"
		case last:
			status = "failed"
		default:
			at := s.now().Add(s.delay(d.Attempts + 1))
			next = &at
		}
		if _, err := tx.Exec(ctx, `UPDATE webhook_deliveries SET status = $2, attempts = attempts + 1, response_status = $3, response_body = $4,
				error = $5, duration_ms = $6, next_attempt_at = $7, finished_at = CASE WHEN $2 = 'pending' THEN NULL ELSE now() END
			WHERE id = $1`, d.ID, status, res.status, res.body, res.err, res.durationMS, next); err != nil {
			return err
		}
		if res.ok {
			_, err := tx.Exec(ctx, `UPDATE webhook_endpoints SET consecutive_failures = 0, last_success_at = now() WHERE id = $1`, d.EndpointID)
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE webhook_endpoints SET consecutive_failures = consecutive_failures + 1, last_failure_at = now() WHERE id = $1`, d.EndpointID); err != nil {
			return err
		}
		if !last || test {
			return nil
		}
		// Retries ran out with nothing accepted since this event: the
		// endpoint has been failing for about a day.
		err := tx.QueryRow(ctx, `UPDATE webhook_endpoints SET enabled = false, disabled_at = now(), updated_at = now(),
				disabled_reason = 'Turned off after failing for about a day. Last error: ' || $3::text
			WHERE id = $1 AND enabled AND (last_success_at IS NULL OR last_success_at < $2) RETURNING url`,
			d.EndpointID, d.CreatedAt, res.summary()).Scan(&disabled)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE webhook_deliveries SET status = 'cancelled', next_attempt_at = NULL, finished_at = now(),
			error = 'The endpoint was turned off.' WHERE endpoint_id = $1 AND status = 'pending'`, d.EndpointID); err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: tenantID, Action: audit.WebhookDisabled, Target: disabled,
			Detail: map[string]any{"error": res.summary()}})
	})
	if err != nil {
		return false, err
	}
	if disabled != "" {
		s.logger.WarnContext(ctx, "webhook endpoint disabled", "tenant_id", tenantID, "endpoint_id", d.EndpointID)
		s.notifyDisabled(ctx, tenantID, disabled, res.summary())
	}
	return res.ok, nil
}

// envelope is the JSON body of every request.
type envelope struct {
	ID          uuid.UUID       `json:"id"`
	Type        string          `json:"type"`
	CreatedAt   time.Time       `json:"created_at"`
	WorkspaceID uuid.UUID       `json:"workspace_id"`
	Data        json.RawMessage `json:"data"`
}

// payload builds the request body. message.received carries the message's
// text and HTML only when the endpoint asked for them.
func (s *Service) payload(ctx context.Context, tenantID uuid.UUID, t *target) ([]byte, error) {
	d := t.delivery
	data := d.Data
	if t.includeBody && d.EventType == events.MessageReceived {
		var fields map[string]any
		if err := json.Unmarshal(d.Data, &fields); err == nil {
			if id, err := uuid.Parse(fmt.Sprint(fields["message_id"])); err == nil {
				if text, html, ok := s.body(ctx, tenantID, id); ok {
					fields["text"], fields["html"] = text, html
					data, _ = json.Marshal(fields)
				}
			}
		}
	}
	return json.Marshal(envelope{ID: d.EventID, Type: d.EventType, CreatedAt: d.OccurredAt.UTC(), WorkspaceID: tenantID, Data: data})
}

// body reads a message's text and HTML bodies, each cut to maxBodyPart.
func (s *Service) body(ctx context.Context, tenantID, messageID uuid.UUID) (text, html string, ok bool) {
	var key string
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT b.storage_key FROM messages m JOIN blobs b ON b.id = m.raw_blob_id WHERE m.id = $1`, messageID).Scan(&key)
	})
	if err != nil || s.blobs == nil {
		return "", "", false // deleted since: send without it
	}
	rc, err := s.blobs.Get(ctx, key)
	if err != nil {
		return "", "", false
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, maxRawRead))
	if err != nil {
		return "", "", false
	}
	m := mailmime.ParseBytes(raw)
	return cut(m.Text, maxBodyPart), cut(m.HTML, maxBodyPart), true
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

type result struct {
	ok         bool
	status     *int
	body       string
	err        string
	durationMS int
}

func (r result) summary() string {
	if r.err != "" {
		return r.err
	}
	if r.status != nil {
		return "HTTP " + strconv.Itoa(*r.status)
	}
	return "no answer"
}

// send makes the HTTP request.
func (s *Service) send(ctx context.Context, t *target, body []byte) result {
	d := t.delivery
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, bytes.NewReader(body))
	if err != nil {
		return result{err: "The endpoint address is not valid."}
	}
	ts := s.now().Unix()
	sigs := make([]string, 0, len(t.secrets))
	for _, secret := range t.secrets {
		sigs = append(sigs, Sign(secret, ts, body))
	}
	h := req.Header
	h.Set("Content-Type", "application/json")
	h.Set("User-Agent", "Mailsail-Webhooks/"+version.Version)
	h.Set(HeaderTimestamp, strconv.FormatInt(ts, 10))
	h.Set(HeaderSignature, strings.Join(sigs, ", "))
	h.Set(HeaderEvent, d.EventType)
	h.Set(HeaderEventID, d.EventID.String())
	h.Set(HeaderDelivery, d.ID.String())

	start := time.Now()
	res, err := s.http.Do(req)
	out := result{durationMS: int(time.Since(start).Milliseconds())}
	if err != nil {
		switch {
		case errors.Is(err, netguard.ErrNotAllowed):
			out.err = "Refused: the address is not on the public internet."
		case errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "Client.Timeout"):
			out.err = "The endpoint did not answer in time."
		default:
			out.err = cut(err.Error(), 500)
		}
		return out
	}
	defer res.Body.Close()
	kept, _ := io.ReadAll(io.LimitReader(res.Body, maxResponseKept))
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	out.status = &res.StatusCode
	out.body = strings.ToValidUTF8(string(kept), "")
	out.ok = res.StatusCode >= 200 && res.StatusCode < 300
	if !out.ok && res.StatusCode >= 300 && res.StatusCode < 400 {
		out.err = "Redirects are not followed; use the final address."
	}
	return out
}

// notifyDisabled tells the workspace's owners and admins, at their
// confirmed recovery address where they have one.
func (s *Service) notifyDisabled(ctx context.Context, tenantID uuid.UUID, url, reason string) {
	if s.mailer == nil {
		return
	}
	type admin struct {
		id uuid.UUID
		to string
	}
	var admins []admin
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, CASE WHEN recovery_email_verified_at IS NOT NULL THEN recovery_email ELSE email END
			FROM users WHERE role IN ('owner', 'admin') AND status = 'active'`)
		if err != nil {
			return err
		}
		admins, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (admin, error) {
			var a admin
			return a, r.Scan(&a.id, &a.to)
		})
		return err
	})
	if err != nil {
		s.logger.ErrorContext(ctx, "webhook: list admins", "tenant_id", tenantID, "error", err)
		return
	}
	for _, a := range admins {
		err := s.mailer.SendSystem(ctx, outbound.SystemMail{
			TenantID: tenantID, UserID: a.id, To: a.to,
			Subject: "Webhook turned off: " + cut(url, 100),
			Text: "Mailsail stopped sending events to this webhook endpoint because it kept failing for about a day:\n\n    " + url +
				"\n\nLast error: " + reason +
				"\n\nEvents that happened while it is off are not kept for it. Fix the endpoint, send a test event and turn it on again under Admin → Webhooks.\n",
		})
		if err != nil {
			s.logger.WarnContext(ctx, "webhook: disabled notice not sent", "tenant_id", tenantID, "error", err)
		}
	}
}

type purgeWorker struct {
	river.WorkerDefaults[PurgeArgs]
	s *Service
}

func (w *purgeWorker) Work(ctx context.Context, _ *river.Job[PurgeArgs]) error {
	_, err := w.s.store.Pool().Exec(ctx, `DELETE FROM webhook_deliveries WHERE created_at < $1 AND status <> 'pending'`,
		w.s.now().Add(-KeepDeliveries))
	return err
}
