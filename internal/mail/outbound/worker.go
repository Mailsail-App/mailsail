package outbound

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/events"
	"github.com/mailsail-app/mailsail/internal/mail/folders"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/mail/outbound/provider"
	"github.com/mailsail-app/mailsail/internal/mail/store"
)

// SendArgs is the job that sends one outbound message.
type SendArgs struct {
	TenantID uuid.UUID `json:"tenant_id"`
	JobID    uuid.UUID `json:"job_id"`
}

// Kind implements river.JobArgs.
func (SendArgs) Kind() string { return "outbound.send" }

func sendInsertOpts() *river.InsertOpts {
	// Retries are scheduled by snoozing (which does not use up attempts);
	// the attempt limit only bounds jobs that keep crashing.
	return &river.InsertOpts{MaxAttempts: 25}
}

// leaseFor is how long one send attempt holds the job. It is longer than
// the worker's timeout, so a live attempt is never overtaken.
const (
	sendTimeout = 3 * time.Minute
	leaseFor    = 5 * time.Minute
)

// crashHook lets tests stop a worker between sending and recording it.
var crashHook func(stage string)

type sendWorker struct {
	river.WorkerDefaults[SendArgs]
	svc *Service
}

func (w *sendWorker) Timeout(*river.Job[SendArgs]) time.Duration { return sendTimeout }

func (w *sendWorker) Work(ctx context.Context, job *river.Job[SendArgs]) error {
	return w.svc.attempt(ctx, job.Args.TenantID, job.Args.JobID)
}

// backoff is the wait before retry n (n ≥ 1): 1, 2, 4 … minutes, at most
// an hour.
func backoff(n int) time.Duration {
	d := time.Minute
	for i := 1; i < n && d < time.Hour; i++ {
		d *= 2
	}
	return min(d, time.Hour)
}

// attempt makes one send attempt for an outbound job. It is safe to run
// any number of times, also concurrently: only the attempt that claims the
// job sends, and a sent job is never claimed again.
func (s *Service) attempt(ctx context.Context, tenantID, jobID uuid.UUID) error {
	var job dbgen.OutboundJob
	err := s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) error {
		var err error
		job, err = q.ClaimOutboundJob(ctx, dbgen.ClaimOutboundJobParams{ID: jobID, LeaseUntil: ptr(s.now().Add(leaseFor))})
		if errors.Is(err, pgx.ErrNoRows) {
			current, gerr := q.GetOutboundJob(ctx, jobID)
			if errors.Is(gerr, pgx.ErrNoRows) {
				return river.JobCancel(fmt.Errorf("outbound job %s not found", jobID))
			}
			if gerr != nil {
				return gerr
			}
			if current.Status == "queued" && current.SendAt != nil && current.SendAt.After(s.now()) {
				// Held for undo send.
				return river.JobSnooze(time.Until(*current.SendAt) + time.Second)
			}
			if current.Status == "sending" && current.LeaseUntil != nil {
				// Another attempt is in progress; look again when its
				// lease runs out.
				return river.JobSnooze(time.Until(*current.LeaseUntil) + time.Second)
			}
			return errFinished
		}
		return err
	})
	if errors.Is(err, errFinished) {
		return nil
	}
	if err != nil {
		return err
	}

	prov, sender, err := s.senderFor(ctx, job)
	if err != nil {
		return s.retryOrFail(ctx, job, err)
	}
	raw, err := s.readBlob(ctx, job.TenantID, job.RawBlobID)
	if err != nil {
		return s.release(ctx, job, err)
	}

	start := s.now()
	providerMsgID, err := sender.Send(ctx, provider.Message{
		MailFrom: job.MailFrom, Recipients: job.Recipients, Raw: raw, IdempotencyKey: job.ID.String(),
	})
	s.m.SendLatency.WithLabelValues(prov.Kind).Observe(s.now().Sub(start).Seconds())
	if err != nil {
		s.m.RelayErrors.WithLabelValues(prov.Kind, errorKind(err)).Inc()
		if provider.IsPermanent(err) {
			return s.fail(ctx, job, prov.Kind, provider.RelayMessage(err))
		}
		return s.retryOrFail(ctx, job, err)
	}
	if crashHook != nil {
		crashHook("after-send")
	}
	err = s.store.TenantTx(ctx, job.TenantID, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if job.ProviderID == nil || *job.ProviderID != prov.ID {
			if err := q.SetOutboundProvider(ctx, dbgen.SetOutboundProviderParams{ID: job.ID, ProviderID: &prov.ID}); err != nil {
				return err
			}
		}
		if err := q.MarkOutboundSent(ctx, dbgen.MarkOutboundSentParams{ID: job.ID, ProviderMsgID: &providerMsgID}); err != nil {
			return err
		}
		if err := markAnswered(ctx, tx, job.MessageID); err != nil {
			return err
		}
		return leaveScheduled(ctx, tx, job.MessageID, folders.Sent)
	})
	if err != nil {
		return err
	}
	s.m.Sent.WithLabelValues(prov.Kind, "sent").Inc()
	events.Emit(ctx, s.events, job.TenantID, events.Event{Type: events.MessageSent, MailboxID: &job.MailboxID, Data: map[string]any{
		"mailbox_id": job.MailboxID, "message_id": job.MessageID, "outbound_id": job.ID, "message_id_header": job.MessageIDHdr,
		"from": job.MailFrom, "recipients": job.Recipients, "sent_at": s.now().UTC(),
	}})
	s.logger.InfoContext(ctx, "outbound message sent", "tenant_id", job.TenantID, "job_id", job.ID,
		"relay", prov.Kind, "attempt", job.Attempts, "recipients", len(job.Recipients))
	return nil
}

var errFinished = errors.New("outbound job already finished")

func ptr[T any](v T) *T { return &v }

func errorKind(err error) string {
	if provider.IsPermanent(err) {
		return "permanent"
	}
	return "temporary"
}

// senderFor picks the job's relay, or the workspace's current default
// when that relay was deleted or disabled.
func (s *Service) senderFor(ctx context.Context, job dbgen.OutboundJob) (dbgen.SenderProvider, provider.Sender, error) {
	var p dbgen.SenderProvider
	err := s.store.Tenant(ctx, job.TenantID, func(q *dbgen.Queries) error {
		var err error
		if job.ProviderID != nil {
			p, err = q.GetProvider(ctx, *job.ProviderID)
			if err == nil && p.Outbound && p.Status == "active" {
				return nil
			}
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		p, err = q.DefaultSender(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("the workspace has no relay for sending mail")
		}
		return err
	})
	if err != nil {
		return p, nil, err
	}
	snd, err := s.relays.Sender(p)
	return p, snd, err
}

func (s *Service) readBlob(ctx context.Context, tenantID, blobID uuid.UUID) ([]byte, error) {
	var b dbgen.Blob
	err := s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) error {
		var err error
		b, err = q.GetBlob(ctx, blobID)
		return err
	})
	if err != nil {
		return nil, err
	}
	rc, err := s.blobs.Get(ctx, b.StorageKey)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, b.Size+1))
}

// release gives the job back after a failure on our side (database or
// storage), for River to retry.
func (s *Service) release(ctx context.Context, job dbgen.OutboundJob, cause error) error {
	err := s.store.Tenant(ctx, job.TenantID, func(q *dbgen.Queries) error {
		return q.MarkOutboundRetry(ctx, dbgen.MarkOutboundRetryParams{ID: job.ID, LastError: truncate(cause.Error()), NextAttemptAt: ptr(s.now())})
	})
	return errors.Join(cause, err)
}

// retryOrFail schedules the next attempt after a temporary failure, or
// gives up once the retry window has passed.
func (s *Service) retryOrFail(ctx context.Context, job dbgen.OutboundJob, cause error) error {
	msg := provider.RelayMessage(cause)
	if s.now().Sub(job.CreatedAt) >= RetryWindow {
		return s.fail(ctx, job, "", "Gave up after 72 hours of temporary failures. Last error: "+msg)
	}
	wait := backoff(int(job.Attempts))
	err := s.store.Tenant(ctx, job.TenantID, func(q *dbgen.Queries) error {
		return q.MarkOutboundRetry(ctx, dbgen.MarkOutboundRetryParams{ID: job.ID, LastError: truncate(msg), NextAttemptAt: ptr(s.now().Add(wait))})
	})
	if err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "outbound message deferred", "tenant_id", job.TenantID, "job_id", job.ID,
		"attempt", job.Attempts, "retry_in", wait.String(), "error", msg)
	return river.JobSnooze(wait)
}

// fail marks the job failed, records a failure event per recipient and
// puts a bounce notice in the sender's inbox, in one transaction.
func (s *Service) fail(ctx context.Context, job dbgen.OutboundJob, relayKind, reason string) error {
	notice, err := s.bounceNotice(ctx, job, reason)
	if err != nil {
		return err
	}
	err = s.store.TenantTx(ctx, job.TenantID, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if err := q.MarkOutboundFailed(ctx, dbgen.MarkOutboundFailedParams{ID: job.ID, LastError: truncate(reason)}); err != nil {
			return err
		}
		if err := leaveScheduled(ctx, tx, job.MessageID, folders.Sent); err != nil {
			return err
		}
		for _, r := range job.Recipients {
			if _, err := q.InsertDeliveryEvent(ctx, dbgen.InsertDeliveryEventParams{
				ID: uuid.Must(uuid.NewV7()), TenantID: job.TenantID, OutboundJobID: job.ID, Recipient: r,
				Type: "failed", Detail: truncate(reason), ExternalID: ptr("failed:" + strings.ToLower(r)), OccurredAt: s.now(),
			}); err != nil {
				return err
			}
		}
		blob, err := q.UpsertBlob(ctx, dbgen.UpsertBlobParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: job.TenantID, StorageKey: notice.key, Size: int64(len(notice.raw)), Sha256: notice.sum,
		})
		if err != nil {
			return err
		}
		_, err = store.File(ctx, q, store.Message{
			TenantID: job.TenantID, MailboxID: job.MailboxID, Role: folders.Inbox,
			Parsed: mailmime.ParseBytes(notice.raw), RawBlobID: blob.ID, RawSize: int64(len(notice.raw)), ReceivedAt: s.now(),
		})
		return err
	})
	if err != nil {
		return err
	}
	if relayKind == "" {
		relayKind = "unknown"
	}
	s.m.Sent.WithLabelValues(relayKind, "failed").Inc()
	for _, r := range job.Recipients {
		s.emitBounce(ctx, job, r, "failed", reason, s.now())
	}
	s.logger.WarnContext(ctx, "outbound message failed", "tenant_id", job.TenantID, "job_id", job.ID,
		"attempts", job.Attempts, "reason", truncate(reason))
	return nil
}

type storedNotice struct {
	raw []byte
	key string
	sum []byte
}

// bounceNotice writes the "could not deliver" message for a failed job
// and stores it.
func (s *Service) bounceNotice(ctx context.Context, job dbgen.OutboundJob, reason string) (storedNotice, error) {
	original := ""
	if raw, err := s.readBlob(ctx, job.TenantID, job.RawBlobID); err == nil {
		m := mailmime.ParseBytes(raw)
		original = m.Subject
	}
	domain := job.MailFrom[strings.LastIndexByte(job.MailFrom, '@')+1:]
	var body strings.Builder
	body.WriteString("Your message could not be delivered to these recipients:\n\n")
	for _, r := range job.Recipients {
		body.WriteString("    " + r + "\n")
	}
	body.WriteString("\nThe relay's answer was:\n\n    " + reason + "\n")
	body.WriteString("\nThe message is still in your Sent folder.\n")
	subject := "Undelivered: " + original
	if original == "" {
		subject = "Undelivered message"
	}
	d := draft{
		From:      &mail.Address{Name: "Mail Delivery System", Address: "mailer-daemon@" + domain},
		To:        []*mail.Address{{Address: job.MailFrom}},
		Subject:   subject,
		Text:      body.String(),
		MessageID: uuid.Must(uuid.NewV7()).String() + "@" + domain,
		Date:      s.now(),
	}
	if job.MessageIDHdr != "" {
		d.InReplyTo = job.MessageIDHdr
		d.References = []string{job.MessageIDHdr}
	}
	raw, err := d.build()
	if err != nil {
		return storedNotice{}, err
	}
	key, sum, err := store.PutRaw(ctx, s.blobs, job.TenantID, raw)
	if err != nil {
		return storedNotice{}, err
	}
	return storedNotice{raw: raw, key: key, sum: sum}, nil
}

func truncate(s string) string {
	if len(s) > 1000 {
		return strings.ToValidUTF8(s[:1000], "") + "…"
	}
	return s
}

// emitBounce reports one recipient the message did not reach: kind is
// "hard" or "soft" (the relay's report) or "failed" (Mailsail gave up).
func (s *Service) emitBounce(ctx context.Context, job dbgen.OutboundJob, rcpt, kind, detail string, at time.Time) {
	events.Emit(ctx, s.events, job.TenantID, events.Event{Type: events.MessageBounced, MailboxID: &job.MailboxID, Data: map[string]any{
		"mailbox_id": job.MailboxID, "message_id": job.MessageID, "outbound_id": job.ID, "message_id_header": job.MessageIDHdr,
		"recipient": rcpt, "bounce_type": kind, "detail": truncate(detail), "occurred_at": at.UTC(),
	}})
}

// leaveScheduled moves a message waiting in the Scheduled folder to the
// folder with role: Sent once its send is over, or Drafts (as a draft
// again) when the send is cancelled. A message the user has moved
// elsewhere stays where it is.
// markAnswered sets $answered on the messages in the sender's mailbox that
// the sent message replies to, as mail clients do (RFC 8621 §2.6).
func markAnswered(ctx context.Context, tx pgx.Tx, messageID *uuid.UUID) error {
	if messageID == nil {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE messages m SET keywords = ARRAY(SELECT DISTINCT k FROM unnest(m.keywords || '{$answered}'::text[]) AS k ORDER BY k)
		FROM messages s
		WHERE s.id = $1 AND m.mailbox_id = s.mailbox_id AND m.id <> s.id AND m.message_id_hdr <> ''
		  AND m.message_id_hdr = ANY(s.in_reply_to) AND NOT m.keywords @> '{$answered}'::text[]`, *messageID)
	return err
}

func leaveScheduled(ctx context.Context, tx pgx.Tx, messageID *uuid.UUID, role string) error {
	if messageID == nil {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE messages m SET folder_id = t.id,
			keywords = CASE WHEN $2 = 'drafts' THEN ARRAY(SELECT DISTINCT k FROM unnest(m.keywords || '{$draft}'::text[]) AS k ORDER BY k) ELSE m.keywords END
		FROM folders f, folders t
		WHERE m.id = $1 AND f.id = m.folder_id AND f.role = 'scheduled' AND t.mailbox_id = m.mailbox_id AND t.role = $2`, *messageID, role)
	return err
}
