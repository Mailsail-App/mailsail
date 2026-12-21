// Package outbound sends mail through the workspace's relay. Sending is
// split in two: Send checks the request, builds and stores the message,
// files a copy in the sender's Sent folder and queues a job, all before it
// answers; the job then hands the message to the relay, retrying temporary
// failures with exponential backoff for up to 72 hours. Relays report
// bounces and complaints back, and addresses that hard-bounce or complain
// are suppressed.
package outbound

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"go.opentelemetry.io/otel/trace"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/events"
	"github.com/mailsail-app/mailsail/internal/mail/folders"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/mail/outbound/provider"
	"github.com/mailsail-app/mailsail/internal/mail/relay"
	"github.com/mailsail-app/mailsail/internal/mail/store"
	"github.com/mailsail-app/mailsail/internal/queue"
	"github.com/mailsail-app/mailsail/internal/secretbox"
	"github.com/mailsail-app/mailsail/internal/storage"
)

// Limits on one submitted message.
const (
	MaxRecipients   = 50
	MaxMessageBytes = 25 << 20
	maxSubject      = 998
)

// RetryWindow is how long temporary failures are retried before the
// message is given up and the sender gets a bounce notice.
const RetryWindow = 72 * time.Hour

// Service sends mail.
type Service struct {
	store  *db.Store
	blobs  storage.Store
	box    *secretbox.Box
	relays *relay.Service
	queue  *queue.Client
	logger *slog.Logger
	m      *Metrics
	now    func() time.Time
	// defaultDailyLimit applies to workspaces without their own limit;
	// 0 means none.
	defaultDailyLimit int
	// multiTenant forbids workspace admins from changing their own limit.
	multiTenant bool
	receiveOnly string // parent of domains that cannot send
	abuse       Abuse
	// contentCheck runs before each message is sent; nil checks nothing.
	contentCheck ContentCheck
	// system, when set, sends Mailsail's own messages from systemFrom
	// instead of through each workspace's relay.
	system     provider.Sender
	systemFrom *mail.Address
	events     events.Sink
}

// SetEvents reports sent and bounced messages (webhooks).
func (s *Service) SetEvents(sink events.Sink) { s.events = sink }

// Outgoing is a message about to be sent, for a content check.
type Outgoing struct {
	UserID     uuid.UUID
	Recipients []string
	Subject    string
	Text       string
	Names      []string
}

// ContentCheck refuses a message whose content the workspace does not
// allow out (an error stops the send).
type ContentCheck func(ctx context.Context, tenantID uuid.UUID, m Outgoing) error

// SetContentCheck checks every message before it is sent.
func (s *Service) SetContentCheck(f ContentCheck) { s.contentCheck = f }

// SetSystemSender sends Mailsail's own messages, such as password reset
// links, through one account from one address, for every workspace.
func (s *Service) SetSystemSender(from *mail.Address, sender provider.Sender) {
	s.systemFrom, s.system = from, sender
}

// Options configure the service.
type Options struct {
	DefaultDailyLimit int
	MultiTenant       bool
	Abuse             Abuse
}

// New creates the service.
func New(store *db.Store, blobs storage.Store, box *secretbox.Box, relays *relay.Service, m *Metrics, logger *slog.Logger, opts Options) *Service {
	return &Service{store: store, blobs: blobs, box: box, relays: relays, m: m, logger: logger, now: time.Now,
		defaultDailyLimit: opts.DefaultDailyLimit, multiTenant: opts.MultiTenant, abuse: opts.Abuse}
}

// SetReceiveOnly refuses sending from subdomains of name: the free ones of
// a hosted service, whose reputation all its workspaces would share.
// Mailsail's own messages, such as password resets, still go out.
func (s *Service) SetReceiveOnly(name string) { s.receiveOnly = strings.ToLower(name) }

func (s *Service) cannotSend(dom dbgen.Domain) bool {
	return s.receiveOnly != "" && strings.HasSuffix(strings.ToLower(dom.Name), "."+s.receiveOnly)
}

// senderReady checks that a user may send from dom.
func (s *Service) senderReady(dom dbgen.Domain) error {
	if s.cannotSend(dom) {
		return apperr.New(http.StatusForbidden, "free_domain_receive_only", "%s is a free address that cannot send mail. To send, use an address on your own domain; an admin can add one under Admin → Domains.", dom.Name)
	}
	if dom.Status != "active" || dom.VerifiedAt == nil {
		return apperr.Invalid("domain_not_ready", "%s is not ready for sending yet: its DNS records are not all in place. Check it under Admin → Domains.", dom.Name)
	}
	return nil
}

// SetQueue sets the queue that send jobs go to.
func (s *Service) SetQueue(c *queue.Client) { s.queue = c }

// Register adds the send worker.
func (s *Service) Register(w *river.Workers) { river.AddWorker(w, &sendWorker{svc: s}) }

// AttachmentInput is a file to attach. Content is base64 in JSON.
type AttachmentInput struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Content     []byte `json:"content"`
}

// SendInput is a message to send.
type SendInput struct {
	// From is one of the sender's mailbox addresses or aliases.
	From     string   `json:"from"`
	FromName string   `json:"from_name"`
	To       []string `json:"to"`
	Cc       []string `json:"cc"`
	Bcc      []string `json:"bcc"`
	Subject  string   `json:"subject"`
	Text     string   `json:"text"`
	HTML     string   `json:"html"`
	// InReplyTo is the id of the message being answered, in the same
	// mailbox; the reply joins its thread.
	InReplyTo   *uuid.UUID        `json:"in_reply_to"`
	Attachments []AttachmentInput `json:"attachments"`
}

// Removed is a recipient left out of a message.
type Removed struct {
	Address string `json:"address"`
	// Reason is the suppression reason: hard_bounce, complaint or manual.
	Reason string `json:"reason"`
}

// SendResult says what happened to a submitted message.
type SendResult struct {
	MessageID  uuid.UUID `json:"message_id"`
	JobID      uuid.UUID `json:"job_id"`
	Status     string    `json:"status"`
	Recipients []string  `json:"recipients"`
	// Removed lists recipients on the workspace's suppression list. They
	// were taken out of the message before it was sent.
	Removed []Removed `json:"removed"`
}

// recipient is a parsed recipient and where it appeared.
type recipient struct {
	addr  *mail.Address
	field string // to, cc, bcc
}

func parseAddresses(fields map[string][]string) ([]recipient, error) {
	var out []recipient
	seen := map[string]bool{}
	for _, field := range []string{"to", "cc", "bcc"} {
		for _, raw := range fields[field] {
			a, err := mail.ParseAddress(strings.TrimSpace(raw))
			if err != nil || !validAddress(a.Address) {
				return nil, apperr.Invalid("invalid_recipient", "%q is not an email address.", raw)
			}
			a.Address = normalizeAddress(a.Address)
			key := strings.ToLower(a.Address)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, recipient{addr: a, field: field})
		}
	}
	return out, nil
}

// validAddress accepts local@domain with a dotted domain.
func validAddress(a string) bool {
	local, domain, ok := strings.Cut(a, "@")
	return ok && local != "" && strings.Contains(domain, ".") && !strings.ContainsAny(a, " \r\n<>") && len(a) <= 254
}

// normalizeAddress lower-cases the domain; the local part is the
// recipient's business.
func normalizeAddress(a string) string {
	local, domain, _ := strings.Cut(a, "@")
	return local + "@" + strings.ToLower(domain)
}

// Send checks and queues a message.
func (s *Service) Send(ctx context.Context, id *auth.Identity, in SendInput) (SendResult, error) {
	var res SendResult
	from, err := mail.ParseAddress(strings.TrimSpace(in.From))
	if err != nil || !validAddress(from.Address) {
		return res, apperr.Invalid("invalid_sender", "Choose one of your addresses to send from.")
	}
	from.Address = strings.ToLower(from.Address)
	from.Name = strings.TrimSpace(in.FromName)
	fromDomain := from.Address[strings.LastIndexByte(from.Address, '@')+1:]
	rcpts, err := parseAddresses(map[string][]string{"to": in.To, "cc": in.Cc, "bcc": in.Bcc})
	if err != nil {
		return res, err
	}
	if len(rcpts) == 0 {
		return res, apperr.Invalid("no_recipients", "Add at least one recipient.")
	}
	if len(rcpts) > MaxRecipients {
		return res, apperr.Invalid("too_many_recipients", "A message can have at most %d recipients.", MaxRecipients)
	}
	in.Subject = strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(in.Subject))
	if len(in.Subject) > maxSubject {
		return res, apperr.Invalid("subject_too_long", "The subject can be at most %d characters.", maxSubject)
	}
	size := len(in.Text) + len(in.HTML)
	for i, a := range in.Attachments {
		a.Filename = strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "", "/", "_", "\\", "_").Replace(a.Filename))
		if a.Filename == "" {
			a.Filename = fmt.Sprintf("attachment-%d", i+1)
		}
		in.Attachments[i] = a
		size += len(a.Content) * 4 / 3
	}
	if size > MaxMessageBytes {
		return res, apperr.Invalid("message_too_large", "The message is larger than 25 MB.")
	}

	// Checks that need the database: the sender, the relay, the
	// suppression list and the message being answered.
	var (
		dom       dbgen.Domain
		mailboxID uuid.UUID
		prov      dbgen.SenderProvider
		parent    *dbgen.Message
		removed   []Removed
		delegate  bool
	)
	err = s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		var err error
		dom, err = q.DomainByName(ctx, fromDomain)
		if errors.Is(err, pgx.ErrNoRows) {
			return errSenderNotAllowed
		}
		if err != nil {
			return err
		}
		mb, err := q.ResolveSender(ctx, dbgen.ResolveSenderParams{DomainID: dom.ID, Address: from.Address})
		if errors.Is(err, pgx.ErrNoRows) {
			// A group that lets its members send as it: the message is
			// filed in the sender's own mailbox.
			mb, err = q.GroupSenderMailbox(ctx, dbgen.GroupSenderMailboxParams{DomainID: &dom.ID, Address: from.Address, UserID: id.UserID})
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return errSenderNotAllowed
		}
		if err != nil {
			return err
		}
		perm, err := q.MailboxPermission(ctx, dbgen.MailboxPermissionParams{MailboxID: mb, UserID: id.UserID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && perm != "owner" && perm != "write") {
			return errSenderNotAllowed
		}
		if err != nil {
			return err
		}
		mailboxID = mb
		if delegate, err = sentByDelegate(ctx, q, mb, perm); err != nil {
			return err
		}
		if err := s.senderReady(dom); err != nil {
			return err
		}
		prov, err = q.DefaultSender(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.New(http.StatusConflict, "no_sending_relay", "This workspace has no relay for sending mail. An admin can add one under Admin → Relays.")
		}
		if err != nil {
			return err
		}
		addrs := make([]string, len(rcpts))
		for i, r := range rcpts {
			addrs[i] = strings.ToLower(r.addr.Address)
		}
		sup, err := q.SuppressedAmong(ctx, addrs)
		if err != nil {
			return err
		}
		for _, sp := range sup {
			removed = append(removed, Removed{Address: sp.Address, Reason: sp.Reason})
		}
		if in.InReplyTo != nil {
			m, err := q.GetMessage(ctx, *in.InReplyTo)
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && m.MailboxID != mailboxID) {
				return apperr.Invalid("invalid_in_reply_to", "The message you are replying to is not in this mailbox.")
			}
			if err != nil {
				return err
			}
			parent = &m
		}
		return nil
	})
	if err != nil {
		return res, err
	}
	if len(removed) > 0 {
		rcpts = slices.DeleteFunc(rcpts, func(r recipient) bool {
			return slices.ContainsFunc(removed, func(x Removed) bool { return strings.EqualFold(x.Address, r.addr.Address) })
		})
	}
	if len(rcpts) == 0 {
		return res, apperr.Invalid("all_recipients_suppressed", "Every recipient is on the suppression list, so nothing was sent. An admin can review the list under Admin → Suppressions.")
	}

	if s.contentCheck != nil {
		out := Outgoing{UserID: id.UserID, Subject: in.Subject, Text: in.Text + "\n" + in.HTML}
		for _, r := range rcpts {
			out.Recipients = append(out.Recipients, r.addr.Address)
		}
		for _, a := range in.Attachments {
			out.Names = append(out.Names, a.Filename)
		}
		if err := s.contentCheck(ctx, id.TenantID, out); err != nil {
			return res, err
		}
	}

	// Build the message.
	d := draft{From: from, Subject: in.Subject, Text: in.Text, HTML: in.HTML, Date: s.now(),
		MessageID: uuid.Must(uuid.NewV7()).String() + "@" + dom.Name, Attachments: in.Attachments}
	if delegate {
		d.Extra = append(d.Extra, [2]string{"Sender", delegateSender(id)})
	}
	var envelope []string
	for _, r := range rcpts {
		envelope = append(envelope, r.addr.Address)
		switch r.field {
		case "to":
			d.To = append(d.To, r.addr)
		case "cc":
			d.Cc = append(d.Cc, r.addr)
		}
	}
	if parent != nil && parent.MessageIDHdr != "" {
		d.InReplyTo = parent.MessageIDHdr
		d.References = append(slices.Clone(parent.ReferencesHdr), parent.MessageIDHdr)
		if len(d.References) > 20 {
			d.References = append(d.References[:1], d.References[len(d.References)-19:]...)
		}
	}
	raw, err := d.build()
	if err != nil {
		return res, fmt.Errorf("build message: %w", err)
	}
	sender, err := s.relays.Sender(prov)
	if err != nil {
		return res, err
	}
	if sender.SignsWithOwnKey() {
		key, err := s.box.Open(dom.DkimPrivateKeyEnc, "dkim:"+dom.ID.String())
		if err != nil {
			return res, fmt.Errorf("dkim key: %w", err)
		}
		if raw, err = signDKIM(raw, dom.Name, dom.DkimSelector, key); err != nil {
			return res, err
		}
	}
	if len(raw) > MaxMessageBytes+(1<<20) {
		return res, apperr.Invalid("message_too_large", "The message is larger than 25 MB.")
	}

	// Store the bytes, then record everything in one transaction.
	parsed := mailmime.ParseBytes(raw)
	key, sum, err := store.PutRaw(ctx, s.blobs, id.TenantID, raw)
	if err != nil {
		return res, fmt.Errorf("store message: %w", err)
	}
	atts, err := store.PutAttachments(ctx, s.blobs, id.TenantID, parsed)
	if err != nil {
		return res, err
	}
	limits, err := s.limits(ctx, id.TenantID)
	if err != nil {
		return res, err
	}
	jobID := uuid.Must(uuid.NewV7())
	var msgID uuid.UUID
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if err := q.LockTenantSending(ctx, id.TenantID.String()); err != nil {
			return err
		}
		if err := limits.check(ctx, q, &id.UserID, len(envelope)); err != nil {
			return err
		}
		blob, err := q.UpsertBlob(ctx, dbgen.UpsertBlobParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: id.TenantID, StorageKey: key, Size: int64(len(raw)), Sha256: sum,
		})
		if err != nil {
			return err
		}
		msgID, err = store.File(ctx, q, store.Message{
			TenantID: id.TenantID, MailboxID: mailboxID, Role: folders.Sent, Keywords: []string{"$seen"},
			Parsed: parsed, RawBlobID: blob.ID, RawSize: int64(len(raw)), Attachments: atts, ReceivedAt: d.Date,
		})
		if err != nil {
			return err
		}
		userID := id.UserID
		provID := prov.ID
		if _, err := q.CreateOutboundJob(ctx, dbgen.CreateOutboundJobParams{
			ID: jobID, TenantID: id.TenantID, MailboxID: mailboxID, MessageID: &msgID, ProviderID: &provID, UserID: &userID,
			MailFrom: from.Address, Recipients: envelope, RawBlobID: blob.ID, MessageIDHdr: d.MessageID,
			TraceID: trace.SpanContextFromContext(ctx).TraceID().String(),
		}); err != nil {
			return err
		}
		if err := q.RetainBlob(ctx, blob.ID); err != nil { // the job's reference
			return err
		}
		if _, err := tx.Exec(ctx, "RESET ROLE"); err != nil {
			return err
		}
		_, err = s.queue.InsertTx(ctx, tx, SendArgs{TenantID: id.TenantID, JobID: jobID}, sendInsertOpts())
		return err
	})
	if err != nil {
		s.countRefusal(err)
		return res, err
	}
	s.m.Submitted.WithLabelValues("queued").Inc()
	s.logger.InfoContext(ctx, "outbound message queued", "tenant_id", id.TenantID, "job_id", jobID,
		"relay", prov.Kind, "recipients", len(envelope), "suppressed", len(removed), "size", len(raw))
	if removed == nil {
		removed = []Removed{}
	}
	return SendResult{MessageID: msgID, JobID: jobID, Status: "queued", Recipients: envelope, Removed: removed}, nil
}

var errSenderNotAllowed = apperr.New(http.StatusForbidden, "sender_not_allowed",
	"You can only send from addresses of mailboxes you can send from.")

// sentByDelegate reports whether someone other than its owner is sending
// from a personal mailbox: a delegate, who sends on the owner's behalf.
func sentByDelegate(ctx context.Context, q *dbgen.Queries, mailboxID uuid.UUID, perm string) (bool, error) {
	if perm == "owner" {
		return false, nil
	}
	mb, err := q.GetMailbox(ctx, mailboxID)
	if err != nil {
		return false, err
	}
	return mb.Type == "personal", nil
}

// delegateSender is the Sender field naming a delegate (RFC 5322 §3.6.2),
// so recipients see who sent on the owner's behalf.
func delegateSender(id *auth.Identity) string {
	return (&mail.Address{Name: id.DisplayName, Address: id.Email}).String()
}
