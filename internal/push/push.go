// Package push notifies phone and desktop apps about new mail through a
// push relay.
//
// The server never holds Apple or Google keys, and never sends anything
// readable to the relay: each device registers an X25519 public key, and
// the preview (sender, subject, first line) is sealed to it with HPKE
// (RFC 9180: DHKEM(X25519, HKDF-SHA256), HKDF-SHA256, ChaCha20-Poly1305).
// The relay, Apple and Google only see the ciphertext; the app decrypts it
// on the device. The device's token is the relay's own sealed handle,
// which only the relay can open.
package push

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/hpke"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/queue"
)

// Info is the HPKE info string; apps use the same.
const Info = "mailsail push v1"

// PreviewRunes is how much of the message's first line a preview carries.
const PreviewRunes = 140

// Platforms a device registers for.
var platforms = []string{"apns", "fcm", "unifiedpush"}

// Registration is what a device sends to receive pushes.
type Registration struct {
	// Platform is apns, fcm or unifiedpush.
	Platform string `json:"platform"`
	// Token is the push relay's handle for the device.
	Token string `json:"token"`
	// RelayURL is the relay the handle belongs to; it must be one of the
	// server's allowed relays.
	RelayURL string `json:"relay_url"`
	// PublicKey is the device's X25519 public key, base64.
	PublicKey string `json:"public_key"`
	// Environment is production or sandbox (APNs development builds).
	Environment string `json:"environment"`
	// Quiet is when not to push; nil for never.
	Quiet *Quiet `json:"quiet,omitempty"`
}

// Preview is the plaintext sealed to the device.
type Preview struct {
	Version    int       `json:"v"`
	AccountID  uuid.UUID `json:"account_id"`
	EmailID    uuid.UUID `json:"email_id"`
	ThreadID   uuid.UUID `json:"thread_id"`
	FromName   string    `json:"from_name"`
	FromEmail  string    `json:"from_email"`
	Subject    string    `json:"subject"`
	Preview    string    `json:"preview"`
	ReceivedAt time.Time `json:"received_at"`
	// UserID is whom the push is for: an app signed in to several accounts
	// loads the picture with that user's key.
	UserID uuid.UUID `json:"user_id,omitzero"`
	// Avatar is the sender's picture, as in Email/get: a path on this
	// server. Empty when there is none.
	Avatar string `json:"avatar,omitempty"`
}

// RelayRequest is what the server posts to the relay's /v1/push.
type RelayRequest struct {
	Handle string `json:"handle"`
	// Payload is base64 of the HPKE encapsulated key followed by the
	// ciphertext.
	Payload string `json:"payload"`
	// CollapseID lets the platform replace an older push for the same
	// message.
	CollapseID string `json:"collapse_id"`
	// TTL is how long the platform should keep trying, in seconds.
	TTL int `json:"ttl"`
}

// NotifyArgs is the job queued for each new message.
type NotifyArgs struct {
	TenantID  uuid.UUID `json:"tenant_id"`
	MailboxID uuid.UUID `json:"mailbox_id"`
	MessageID uuid.UUID `json:"message_id"`
	TraceID   string    `json:"trace_id,omitempty"`
	// Registrations limits a retry to the devices that failed.
	Registrations []uuid.UUID `json:"registrations,omitempty"`
	// WebSubscriptions limits a retry to the browsers that failed.
	WebSubscriptions []uuid.UUID `json:"web_subscriptions,omitempty"`
}

// retry reports whether the job retries some targets only.
func (a NotifyArgs) retry() bool { return len(a.Registrations) > 0 || len(a.WebSubscriptions) > 0 }

// Kind implements river.JobArgs.
func (NotifyArgs) Kind() string { return "push.notify" }

// Service registers devices and sends pushes.
type Service struct {
	store   *db.Store
	queue   *queue.Client
	relays  []string
	http    *http.Client
	logger  *slog.Logger
	sent    *prometheus.CounterVec
	latency prometheus.Histogram
	now     func() time.Time
	avatars AvatarFunc
	// vapid and webHTTP are set when Web Push is on.
	vapid   *vapid
	webHTTP *http.Client
}

// New creates the service. relays are the push relays devices may use;
// none turns push off.
func New(store *db.Store, relays []string, logger *slog.Logger, reg prometheus.Registerer) *Service {
	s := &Service{
		store:  store,
		relays: relays,
		http:   &http.Client{Timeout: 10 * time.Second},
		logger: logger,
		sent: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mailsail_push_sent_total",
			Help: "Pushes handed to a relay, by result: sent, gone (device unregistered), failed.",
		}, []string{"result"}),
		latency: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "mailsail_push_latency_seconds",
			Help:    "Time from a message's arrival to its push being accepted by the relay.",
			Buckets: []float64{0.25, 0.5, 1, 2, 3, 5, 10, 20, 60},
		}),
		now: time.Now,
	}
	if reg != nil {
		reg.MustRegister(s.sent, s.latency)
	}
	return s
}

// SetQueue sets the queue pushes run on.
func (s *Service) SetQueue(q *queue.Client) { s.queue = q }

// AvatarFunc finds the picture of a message's sender for one of its readers;
// "" when there is none.
type AvatarFunc func(ctx context.Context, tx pgx.Tx, user, message uuid.UUID) (string, error)

// SetAvatars adds sender pictures to the previews apps get.
func (s *Service) SetAvatars(f AvatarFunc) { s.avatars = f }

// SetHTTPClient replaces the client used to reach relays (tests).
func (s *Service) SetHTTPClient(c *http.Client) { s.http = c }

// Relays lists the relays devices may register with.
func (s *Service) Relays() []string { return slices.Clone(s.relays) }

// Register records where to push the calling device.
func (s *Service) Register(ctx context.Context, id *auth.Identity, in Registration) error {
	if id.DeviceID == uuid.Nil {
		return apperr.New(http.StatusForbidden, "device_only", "Only apps signed in with a device key receive pushes.")
	}
	if len(s.relays) == 0 {
		return apperr.New(http.StatusConflict, "push_disabled", "Push notifications are turned off on this server.")
	}
	if !slices.Contains(platforms, in.Platform) {
		return apperr.Invalid("invalid_platform", "The platform must be apns, fcm or unifiedpush.")
	}
	in.Token = strings.TrimSpace(in.Token)
	if in.Token == "" || len(in.Token) > 4096 {
		return apperr.Invalid("invalid_token", "The push token is missing or too long.")
	}
	relay := strings.TrimRight(strings.TrimSpace(in.RelayURL), "/")
	if !slices.Contains(s.relays, relay) {
		return apperr.Invalid("relay_not_allowed", "This server does not push through %s.", in.RelayURL)
	}
	key, err := base64.StdEncoding.DecodeString(in.PublicKey)
	if err == nil {
		_, err = hpke.DHKEM(ecdh.X25519()).NewPublicKey(key)
	}
	if err != nil || len(key) != 32 {
		return apperr.Invalid("invalid_public_key", "The public key must be 32 bytes of X25519, base64.")
	}
	if in.Environment == "" {
		in.Environment = "production"
	}
	if in.Environment != "production" && in.Environment != "sandbox" {
		return apperr.Invalid("invalid_environment", "The environment must be production or sandbox.")
	}
	if err := in.Quiet.check(); err != nil {
		return err
	}
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO push_registrations (id, tenant_id, credential_id, user_id, platform, token, relay_url, public_key, environment, quiet)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (credential_id) DO UPDATE SET platform = EXCLUDED.platform, token = EXCLUDED.token,
				relay_url = EXCLUDED.relay_url, public_key = EXCLUDED.public_key, environment = EXCLUDED.environment,
				quiet = EXCLUDED.quiet, updated_at = now()`,
			uuid.Must(uuid.NewV7()), id.TenantID, id.DeviceID, id.UserID, in.Platform, in.Token, relay, key, in.Environment, in.Quiet)
		return err
	})
}

// Unregister stops pushes to the calling device.
func (s *Service) Unregister(ctx context.Context, id *auth.Identity) error {
	if id.DeviceID == uuid.Nil {
		return apperr.New(http.StatusForbidden, "device_only", "Only apps signed in with a device key receive pushes.")
	}
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM push_registrations WHERE credential_id = $1`, id.DeviceID)
		return err
	})
}

// EnqueueTx queues a push for a new message, in the transaction that files
// it. The transaction must not be in the application role (the queue's
// tables are not its).
func (s *Service) EnqueueTx(ctx context.Context, tx pgx.Tx, tenantID, mailboxID, messageID uuid.UUID, traceID string) error {
	if s.queue == nil || (len(s.relays) == 0 && s.vapid == nil) {
		return nil
	}
	_, err := s.queue.InsertTx(ctx, tx, NotifyArgs{TenantID: tenantID, MailboxID: mailboxID, MessageID: messageID, TraceID: traceID},
		&river.InsertOpts{MaxAttempts: 5})
	return err
}

// RegisterWorkers adds the push worker to the queue.
func (s *Service) RegisterWorkers(w *river.Workers) { river.AddWorker(w, &worker{s: s}) }

type worker struct {
	river.WorkerDefaults[NotifyArgs]
	s *Service
}

func (w *worker) Timeout(*river.Job[NotifyArgs]) time.Duration { return 30 * time.Second }

// NextRetry retries soon: a late notification is worth little.
func (w *worker) NextRetry(job *river.Job[NotifyArgs]) time.Time {
	return time.Now().Add(time.Duration(job.Attempt*job.Attempt) * 5 * time.Second)
}

type target struct {
	id        uuid.UUID
	user      uuid.UUID
	token     string
	relay     string
	publicKey []byte
}

func (w *worker) Work(ctx context.Context, job *river.Job[NotifyArgs]) error {
	s, a := w.s, job.Args
	var p Preview
	var folder string
	var targets []target
	var webTargets []webTarget
	avatars := map[uuid.UUID]string{} // by reader
	retry := a.retry()
	err := s.store.TenantTx(ctx, a.TenantID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT m.id, m.mailbox_id, m.thread_id, m.from_name, m.from_addr, m.subject, m.preview, m.received_at,
				coalesce(f.role, f.id::text)
			FROM messages m JOIN folders f ON f.id = m.folder_id
			WHERE m.id = $1 AND m.mailbox_id = $2 AND NOT ('$seen' = ANY(m.keywords))
			  -- A conversation with a $muted message is muted, its later replies included.
			  AND NOT EXISTS (SELECT 1 FROM messages o WHERE o.thread_id = m.thread_id AND o.mailbox_id = m.mailbox_id
			    AND '$muted' = ANY(o.keywords))`, a.MessageID, a.MailboxID).
			Scan(&p.EmailID, &p.AccountID, &p.ThreadID, &p.FromName, &p.FromEmail, &p.Subject, &p.Preview, &p.ReceivedAt, &folder)
		if err != nil {
			return err
		}
		if len(s.relays) > 0 && (!retry || len(a.Registrations) > 0) {
			rows, err := tx.Query(ctx, `SELECT p.id, p.user_id, p.token, p.relay_url, p.public_key, p.quiet FROM push_registrations p
				WHERE p.user_id IN (SELECT user_id FROM mailbox_members WHERE mailbox_id = $1)
				  AND (NOT $2 OR p.id = ANY($3))`, a.MailboxID, retry, a.Registrations)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var t target
				var quiet *Quiet
				if err := rows.Scan(&t.id, &t.user, &t.token, &t.relay, &t.publicKey, &quiet); err != nil {
					return err
				}
				if quiet.at(s.now()) {
					continue
				}
				targets = append(targets, t)
			}
			if err := rows.Err(); err != nil {
				return err
			}
			rows.Close()
			for _, t := range targets {
				if _, done := avatars[t.user]; done || s.avatars == nil {
					continue
				}
				if avatars[t.user], err = s.avatars(ctx, tx, t.user, a.MessageID); err != nil {
					return err
				}
			}
		}
		if s.vapid != nil && (!retry || len(a.WebSubscriptions) > 0) {
			rows, err := tx.Query(ctx, `SELECT w.id, w.endpoint, w.p256dh, w.auth FROM web_push_subscriptions w
				WHERE w.user_id IN (SELECT user_id FROM mailbox_members WHERE mailbox_id = $1)
				  AND (NOT $2 OR w.id = ANY($3))`, a.MailboxID, retry, a.WebSubscriptions)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var t webTarget
				if err := rows.Scan(&t.id, &t.endpoint, &t.p256dh, &t.auth); err != nil {
					return err
				}
				webTargets = append(webTargets, t)
			}
			return rows.Err()
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // gone, or already read: nothing to say
	}
	if err != nil {
		return err
	}
	p.Version = 1
	p.Preview = truncate(p.Preview, PreviewRunes)
	p.Subject = truncate(p.Subject, 200)
	webPlain, _ := json.Marshal(WebPreview{Preview: p, Folder: folder})

	var mu sync.Mutex
	var failed, gone, webFailed, webGone []uuid.UUID
	var wg sync.WaitGroup
	for _, t := range targets {
		if !slices.Contains(s.relays, t.relay) {
			continue // no longer allowed by the server's configuration
		}
		wg.Go(func() {
			own := p
			own.UserID, own.Avatar = t.user, avatars[t.user]
			plain, _ := json.Marshal(own)
			err := s.send(ctx, t, plain, a.MessageID)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case errors.Is(err, errGone):
				gone = append(gone, t.id)
				s.sent.WithLabelValues("gone").Inc()
			case err != nil:
				failed = append(failed, t.id)
				s.sent.WithLabelValues("failed").Inc()
				s.logger.WarnContext(ctx, "push failed", "registration_id", t.id, "message_id", a.MessageID, "trace_id", a.TraceID, "error", err)
			default:
				s.sent.WithLabelValues("sent").Inc()
				s.latency.Observe(s.now().Sub(p.ReceivedAt).Seconds())
			}
		})
	}
	for _, t := range webTargets {
		wg.Go(func() {
			err := s.sendWeb(ctx, t, webPlain, a.MessageID)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case errors.Is(err, errGone):
				webGone = append(webGone, t.id)
				s.sent.WithLabelValues("gone").Inc()
			case err != nil:
				webFailed = append(webFailed, t.id)
				s.sent.WithLabelValues("failed").Inc()
				s.logger.WarnContext(ctx, "web push failed", "subscription_id", t.id, "message_id", a.MessageID, "trace_id", a.TraceID, "error", err)
			default:
				s.sent.WithLabelValues("sent").Inc()
				s.latency.Observe(s.now().Sub(p.ReceivedAt).Seconds())
			}
		})
	}
	wg.Wait()
	if len(gone) > 0 || len(webGone) > 0 {
		if err := s.store.TenantTx(ctx, a.TenantID, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `DELETE FROM push_registrations WHERE id = ANY($1)`, gone); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `DELETE FROM web_push_subscriptions WHERE id = ANY($1)`, webGone)
			return err
		}); err != nil {
			return err
		}
	}
	s.logger.InfoContext(ctx, "push notified", "message_id", a.MessageID, "trace_id", a.TraceID,
		"devices", len(targets), "failed", len(failed), "gone", len(gone),
		"browsers", len(webTargets), "browsers_failed", len(webFailed), "browsers_gone", len(webGone))
	if (len(failed) > 0 || len(webFailed) > 0) && job.Attempt < job.MaxAttempts && s.queue != nil {
		// Retry only the devices that failed, so the others are not told
		// twice.
		retry := a
		retry.Registrations = failed
		retry.WebSubscriptions = webFailed
		_, err := s.queue.Insert(ctx, retry, &river.InsertOpts{MaxAttempts: job.MaxAttempts - job.Attempt,
			ScheduledAt: w.NextRetry(job)})
		return err
	}
	return nil
}

var errGone = errors.New("push: device no longer registered")

// Seal encrypts plain to an X25519 public key the way apps expect.
func Seal(publicKey, plain []byte) ([]byte, error) {
	pk, err := hpke.DHKEM(ecdh.X25519()).NewPublicKey(publicKey)
	if err != nil {
		return nil, err
	}
	return hpke.Seal(pk, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), []byte(Info), plain)
}

func (s *Service) send(ctx context.Context, t target, plain []byte, messageID uuid.UUID) error {
	sealed, err := Seal(t.publicKey, plain)
	if err != nil {
		return fmt.Errorf("seal: %w", err)
	}
	body, _ := json.Marshal(RelayRequest{
		Handle: t.token, Payload: base64.StdEncoding.EncodeToString(sealed),
		CollapseID: messageID.String(), TTL: 24 * 3600,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.relay+"/v1/push", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	switch {
	case res.StatusCode == http.StatusGone || res.StatusCode == http.StatusNotFound:
		return errGone
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return nil
	default:
		return fmt.Errorf("relay answered %d", res.StatusCode)
	}
}

func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}
