// Package inbound receives mail: it resolves recipients, stores each raw
// message durably and queues it, then a background job parses it, checks
// SPF/DKIM/DMARC, scores spam, threads it and files it into mailboxes.
//
// Accepting and processing are split so that the sender gets an answer
// (SMTP 250 or a webhook 200) only once the message is safe: the raw bytes
// are in object storage and the delivery row and its job are committed in
// one transaction. Processing is idempotent and completes its job in the
// same transaction that stores the messages, so a crash at any point leads
// to exactly one copy after the job is retried.
package inbound

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"

	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/events"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/mail/msgauth"
	"github.com/mailsail-app/mailsail/internal/mail/reports"
	"github.com/mailsail-app/mailsail/internal/mail/store"
	"github.com/mailsail-app/mailsail/internal/queue"
	"github.com/mailsail-app/mailsail/internal/storage"
)

// Sources of inbound mail.
const (
	SourceSMTP   = "smtp"
	SourceSES    = "ses"
	SourceResend = "resend"
)

// ErrUnknownRecipient means no mailbox receives mail for the address.
var ErrUnknownRecipient = errors.New("inbound: no such recipient")

// ErrTemporary wraps failures the sender should retry (storage or
// database unavailable).
var ErrTemporary = errors.New("inbound: temporary failure")

// Recipient is a resolved envelope recipient: a mailbox, or the domain's
// address for deliverability reports.
type Recipient struct {
	Address   string    `json:"address"`
	TenantID  uuid.UUID `json:"-"`
	MailboxID uuid.UUID `json:"mailbox_id"`
	// Report is set ("dmarc" or "tls") for the domain's report address:
	// the message is read as reports for DomainID and filed nowhere.
	Report   string    `json:"report,omitempty"`
	DomainID uuid.UUID `json:"domain_id,omitzero"`
	// GroupID is set for a group's address: the message is filed in each
	// member's personal mailbox, if the group takes mail from the sender.
	GroupID uuid.UUID `json:"group_id,omitzero"`
}

// RelayVerdicts carries what a relay already decided about a message it
// received for us.
type RelayVerdicts struct {
	Auth  msgauth.Result `json:"auth"`
	Spam  string         `json:"spam,omitempty"`
	Virus string         `json:"virus,omitempty"`
}

// Envelope is everything known about a message besides its bytes.
type Envelope struct {
	Source     string
	ProviderID *uuid.UUID
	MailFrom   string
	HELO       string
	RemoteIP   netip.Addr // zero for relay deliveries
	Recipients []Recipient
	Relay      *RelayVerdicts
	// ExternalID is the relay's message id; a repeat is accepted once.
	ExternalID string
}

// Service accepts and processes inbound mail.
type Service struct {
	store   *db.Store
	blobs   storage.Store
	checker *msgauth.Checker
	metrics *Metrics
	logger  *slog.Logger
	queue   *queue.Client
	now     func() time.Time
	replier AutoReplier
	sched   Scheduling
	pusher  Pusher

	forwarder    Forwarder
	forwardLimit int
	events       events.Sink
}

// Scheduling applies calendar invitations, replies and cancellations that
// arrive by mail.
type Scheduling interface {
	Received(ctx context.Context, tenantID uuid.UUID, rcpts []string, from string, msg *mailmime.Message)
}

// Pusher queues notifications for phone and desktop apps.
type Pusher interface {
	EnqueueTx(ctx context.Context, tx pgx.Tx, tenantID, mailboxID, messageID uuid.UUID, traceID string) error
}

// SetPusher enables push notifications for new inbox mail.
func (s *Service) SetPusher(p Pusher) { s.pusher = p }

// SetEvents reports each filed message as message.received.
func (s *Service) SetEvents(sink events.Sink) { s.events = sink }

// SetScheduling enables applying calendar scheduling messages.
func (s *Service) SetScheduling(sc Scheduling) { s.sched = sc }

// New creates the service. Call SetQueue before accepting mail.
func New(store *db.Store, blobs storage.Store, checker *msgauth.Checker, metrics *Metrics, logger *slog.Logger) *Service {
	return &Service{store: store, blobs: blobs, checker: checker, metrics: metrics, logger: logger, now: time.Now, forwardLimit: DefaultForwardLimit}
}

// Register adds the processing worker; pass it to queue.Config.
func (s *Service) Register(w *river.Workers) {
	river.AddWorker(w, &processWorker{svc: s})
}

// SetQueue gives the service the client to queue processing jobs on.
func (s *Service) SetQueue(c *queue.Client) { s.queue = c }

// Resolve finds the mailbox that receives mail for address: a mailbox or
// alias of that exact address (or a group's, for its members), the same without a "+tag", or the domain's
// catch-all. For a domain alias, the same address at the domain it stands
// for comes before the alias domain's own catch-all, and that domain's
// catch-all after it. Only verified domains receive mail.
func (s *Service) Resolve(ctx context.Context, address string) (Recipient, error) {
	address = strings.ToLower(strings.TrimSpace(address))
	local, domain, ok := strings.Cut(address, "@")
	if !ok || local == "" || domain == "" || strings.Contains(domain, "@") {
		return Recipient{}, ErrUnknownRecipient
	}
	domain = strings.TrimSuffix(domain, ".")
	var out Recipient
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		d, err := q.ResolveDomain(ctx, domain)
		if err != nil {
			return err
		}
		locals := []string{local}
		if base, _, tagged := strings.Cut(local, "+"); tagged && base != "" {
			locals = append(locals, base)
		}
		// exact finds a mailbox or alias with one of the local parts at a
		// domain; found is false when there is none.
		exact := func(domainID uuid.UUID, domainName string) (bool, error) {
			for _, l := range locals {
				id, err := q.ResolveAddress(ctx, dbgen.ResolveAddressParams{DomainID: domainID, Address: l + "@" + domainName})
				if err == nil {
					out = Recipient{Address: address, TenantID: d.TenantID, MailboxID: id}
					return true, nil
				}
				if !errors.Is(err, pgx.ErrNoRows) {
					return false, err
				}
				// A group's address, after mailboxes and aliases.
				groupID, err := q.ResolveGroup(ctx, dbgen.ResolveGroupParams{DomainID: &domainID, Address: ptr(l + "@" + domainName)})
				if err == nil {
					out = Recipient{Address: address, TenantID: d.TenantID, GroupID: groupID}
					return true, nil
				}
				if !errors.Is(err, pgx.ErrNoRows) {
					return false, err
				}
			}
			return false, nil
		}
		if found, err := exact(d.ID, domain); found || err != nil {
			return err
		}
		// The domain's report address, unless a mailbox or alias has it.
		if kind := reports.AddressKind(local); kind != "" {
			out = Recipient{Address: address, TenantID: d.TenantID, Report: kind, DomainID: d.ID}
			return nil
		}
		var target *dbgen.ResolveAliasTargetRow
		if d.AliasOf != nil {
			t, err := q.ResolveAliasTarget(ctx, *d.AliasOf)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil {
				target = &t
				if found, err := exact(t.ID, t.Name); found || err != nil {
					return err
				}
			}
		}
		id, err := q.ResolveCatchAll(ctx, d.ID)
		if errors.Is(err, pgx.ErrNoRows) && target != nil {
			id, err = q.ResolveCatchAll(ctx, target.ID)
		}
		if err != nil {
			return err
		}
		out = Recipient{Address: address, TenantID: d.TenantID, MailboxID: id}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Recipient{}, ErrUnknownRecipient
	}
	if err != nil {
		return Recipient{}, fmt.Errorf("%w: resolve recipient: %v", ErrTemporary, err)
	}
	return out, nil
}

// Accept stores a message durably and queues it for processing, once per
// workspace among its recipients. It returns only when the message is
// safe; an error means the sender must retry (and nothing was recorded
// for the workspace that failed).
func (s *Service) Accept(ctx context.Context, env Envelope, raw []byte) error {
	ctx, span := otel.Tracer("mailsail/inbound").Start(ctx, "inbound.accept")
	defer span.End()
	if len(env.Recipients) == 0 {
		return errors.New("inbound: no recipients")
	}
	// Group by workspace: each gets its own copy, invisible to the others.
	var order []uuid.UUID
	byTenant := map[uuid.UUID][]Recipient{}
	for _, r := range env.Recipients {
		if _, ok := byTenant[r.TenantID]; !ok {
			order = append(order, r.TenantID)
		}
		byTenant[r.TenantID] = append(byTenant[r.TenantID], r)
	}
	for _, tenantID := range order {
		if err := s.acceptForTenant(ctx, tenantID, env, byTenant[tenantID], raw); err != nil {
			s.metrics.Messages.WithLabelValues(env.Source, "deferred").Inc()
			s.logger.ErrorContext(ctx, "inbound accept failed", "source", env.Source, "tenant_id", tenantID, "error", err)
			return err
		}
	}
	s.metrics.Messages.WithLabelValues(env.Source, "accepted").Inc()
	return nil
}

func (s *Service) acceptForTenant(ctx context.Context, tenantID uuid.UUID, env Envelope, rcpts []Recipient, raw []byte) error {
	sum := sha256.Sum256(raw)
	key := BlobKey(tenantID, sum[:])
	if err := s.blobs.Put(ctx, key, bytes.NewReader(raw), int64(len(raw))); err != nil {
		return fmt.Errorf("%w: store message: %v", ErrTemporary, err)
	}
	recipients, err := json.Marshal(rcpts)
	if err != nil {
		return err
	}
	var verdicts []byte
	if env.Relay != nil {
		if verdicts, err = json.Marshal(env.Relay); err != nil {
			return err
		}
	}
	var ip *netip.Addr
	if env.RemoteIP.IsValid() {
		a := env.RemoteIP
		ip = &a
	}
	deliveryID := uuid.Must(uuid.NewV7())
	traceID := trace.SpanContextFromContext(ctx).TraceID().String()
	duplicate := false
	err = s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		blob, err := q.UpsertBlob(ctx, dbgen.UpsertBlobParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, StorageKey: key, Size: int64(len(raw)), Sha256: sum[:],
		})
		if err != nil {
			return err
		}
		var external *string
		if env.ExternalID != "" {
			external = &env.ExternalID
		}
		n, err := q.CreateDelivery(ctx, dbgen.CreateDeliveryParams{
			ID: deliveryID, TenantID: tenantID, RawBlobID: blob.ID, Source: env.Source, ProviderID: env.ProviderID,
			MailFrom: env.MailFrom, Helo: env.HELO, RemoteIp: ip, Recipients: recipients,
			RelayVerdicts: verdicts, ExternalID: external, TraceID: traceID,
		})
		if err != nil {
			return err
		}
		if n == 0 {
			// A repeat of a delivery already recorded: undo the blob
			// reference taken above and report success.
			duplicate = true
			return q.ReleaseBlob(ctx, blob.ID)
		}
		// The queue's tables are not tenant data; leave the tenant role
		// for the insert. The transaction stays the same.
		if _, err := tx.Exec(ctx, "RESET ROLE"); err != nil {
			return err
		}
		_, err = s.queue.InsertTx(ctx, tx, ProcessArgs{TenantID: tenantID, DeliveryID: deliveryID}, nil)
		return err
	})
	if err != nil {
		return fmt.Errorf("%w: record delivery: %v", ErrTemporary, err)
	}
	if duplicate {
		s.logger.InfoContext(ctx, "inbound message already accepted", "source", env.Source, "tenant_id", tenantID)
		return nil
	}
	s.logger.InfoContext(ctx, "inbound message accepted", "source", env.Source, "tenant_id", tenantID,
		"delivery_id", deliveryID, "recipients", len(rcpts), "size", len(raw))
	return nil
}

// BlobKey is where a workspace's object with the given SHA-256 lives.
// Content addressing makes storing the same bytes twice harmless.
func BlobKey(tenantID uuid.UUID, sum []byte) string { return store.BlobKey(tenantID, sum) }

func ptr[T any](v T) *T { return &v }
