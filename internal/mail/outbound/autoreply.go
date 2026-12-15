package outbound

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/trace"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/inbound"
	"github.com/mailsail-app/mailsail/internal/mail/store"
)

// ErrNotSent is inbound.ErrNotSent.
var ErrNotSent = inbound.ErrNotSent

// SendAutoReply queues an automatic reply. It is not filed in Sent.
func (s *Service) SendAutoReply(ctx context.Context, r inbound.AutoReply) error {
	to := normalizeAddress(strings.TrimSpace(r.To))
	if !validAddress(to) {
		return ErrNotSent
	}
	mb, dom, prov, err := s.sendingAs(ctx, r.TenantID, r.MailboxID, to)
	if err != nil {
		return err
	}
	d := draft{
		From: &mail.Address{Name: mb.DisplayName, Address: mb.Address}, To: []*mail.Address{{Address: to}},
		Subject: strings.NewReplacer("\r", " ", "\n", " ").Replace(r.Subject), Text: r.Text, HTML: r.HTML, Date: s.now(),
		MessageID: uuid.Must(uuid.NewV7()).String() + "@" + dom.Name, InReplyTo: r.InReplyTo, References: r.References,
		Extra: [][2]string{{"Auto-Submitted", "auto-replied"}, {"X-Auto-Response-Suppress", "All"}, {"Precedence", "bulk"}},
	}
	raw, err := d.build()
	if err != nil {
		return fmt.Errorf("build auto-reply: %w", err)
	}
	jobID, err := s.queueRaw(ctx, r.TenantID, mb, mb.Address, dom, prov, raw, []string{to}, d.MessageID)
	if err != nil {
		return err
	}
	s.m.Submitted.WithLabelValues("auto_reply").Inc()
	s.logger.InfoContext(ctx, "auto-reply queued", "tenant_id", r.TenantID, "job_id", jobID, "relay", prov.Kind)
	return nil
}

// sendingAs loads what a system message sent on a mailbox's behalf needs:
// an active domain, the default relay and a recipient that is not
// suppressed. It returns ErrNotSent when any is missing.
func (s *Service) sendingAs(ctx context.Context, tenantID, mailboxID uuid.UUID, to string) (dbgen.Mailbox, dbgen.Domain, dbgen.SenderProvider, error) {
	var (
		mb   dbgen.Mailbox
		dom  dbgen.Domain
		prov dbgen.SenderProvider
	)
	err := s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) error {
		var err error
		if mb, err = q.GetMailbox(ctx, mailboxID); err != nil {
			return err
		}
		if dom, err = q.GetDomain(ctx, mb.DomainID); err != nil {
			return err
		}
		if dom.Status != "active" || dom.VerifiedAt == nil || s.cannotSend(dom) {
			return ErrNotSent
		}
		if prov, err = q.DefaultSender(ctx); err != nil {
			return ErrNotSent
		}
		sup, err := q.SuppressedAmong(ctx, []string{strings.ToLower(to)})
		if err != nil {
			return err
		}
		if len(sup) > 0 {
			return ErrNotSent
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotSent
	}
	return mb, dom, prov, err
}

// queueRaw signs and queues a message the system sends on a mailbox's
// behalf (auto-replies, invitations): not filed in Sent, counted against
// the daily limit. mailFrom is the envelope sender, on dom.
func (s *Service) queueRaw(ctx context.Context, tenantID uuid.UUID, mb dbgen.Mailbox, mailFrom string, dom dbgen.Domain, prov dbgen.SenderProvider, raw []byte, rcpts []string, messageID string) (uuid.UUID, error) {
	sender, err := s.relays.Sender(prov)
	if err != nil {
		return uuid.Nil, err
	}
	if sender.SignsWithOwnKey() {
		key, err := s.box.Open(dom.DkimPrivateKeyEnc, "dkim:"+dom.ID.String())
		if err != nil {
			return uuid.Nil, fmt.Errorf("dkim key: %w", err)
		}
		if raw, err = signDKIM(raw, dom.Name, dom.DkimSelector, key); err != nil {
			return uuid.Nil, err
		}
	}
	key, sum, err := store.PutRaw(ctx, s.blobs, tenantID, raw)
	if err != nil {
		return uuid.Nil, err
	}
	limits, err := s.limits(ctx, tenantID)
	if err != nil {
		return uuid.Nil, err
	}
	jobID := uuid.Must(uuid.NewV7())
	err = s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if err := q.LockTenantSending(ctx, tenantID.String()); err != nil {
			return err
		}
		if err := limits.check(ctx, q, nil, len(rcpts)); err != nil {
			if apperr.CodeOf(err) != "" {
				return ErrNotSent // over a limit or paused: skip quietly
			}
			return err
		}
		blob, err := q.UpsertBlob(ctx, dbgen.UpsertBlobParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, StorageKey: key, Size: int64(len(raw)), Sha256: sum,
		})
		if err != nil {
			return err
		}
		provID := prov.ID
		if _, err := q.CreateOutboundJob(ctx, dbgen.CreateOutboundJobParams{
			ID: jobID, TenantID: tenantID, MailboxID: mb.ID, ProviderID: &provID,
			MailFrom: mailFrom, Recipients: rcpts, RawBlobID: blob.ID, MessageIDHdr: messageID,
			TraceID: trace.SpanContextFromContext(ctx).TraceID().String(),
		}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "RESET ROLE"); err != nil {
			return err
		}
		_, err = s.queue.InsertTx(ctx, tx, SendArgs{TenantID: tenantID, JobID: jobID}, sendInsertOpts())
		return err
	})
	return jobID, err
}
