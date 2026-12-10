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
	var (
		mb   dbgen.Mailbox
		dom  dbgen.Domain
		prov dbgen.SenderProvider
	)
	err := s.store.Tenant(ctx, r.TenantID, func(q *dbgen.Queries) error {
		var err error
		if mb, err = q.GetMailbox(ctx, r.MailboxID); err != nil {
			return err
		}
		if dom, err = q.GetDomain(ctx, mb.DomainID); err != nil {
			return err
		}
		if dom.Status != "active" || dom.VerifiedAt == nil {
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
		return ErrNotSent
	}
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
	sender, err := s.relays.Sender(prov)
	if err != nil {
		return err
	}
	if sender.SignsWithOwnKey() {
		key, err := s.box.Open(dom.DkimPrivateKeyEnc, "dkim:"+dom.ID.String())
		if err != nil {
			return fmt.Errorf("dkim key: %w", err)
		}
		if raw, err = signDKIM(raw, dom.Name, dom.DkimSelector, key); err != nil {
			return err
		}
	}
	key, sum, err := store.PutRaw(ctx, s.blobs, r.TenantID, raw)
	if err != nil {
		return err
	}
	limit, err := s.dailyLimit(ctx, r.TenantID)
	if err != nil {
		return err
	}
	jobID := uuid.Must(uuid.NewV7())
	err = s.store.TenantTx(ctx, r.TenantID, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if err := q.LockTenantSending(ctx, r.TenantID.String()); err != nil {
			return err
		}
		if limit > 0 {
			used, err := q.RecipientsSentToday(ctx)
			if err != nil {
				return err
			}
			if used+1 > int64(limit) {
				return ErrNotSent
			}
		}
		blob, err := q.UpsertBlob(ctx, dbgen.UpsertBlobParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: r.TenantID, StorageKey: key, Size: int64(len(raw)), Sha256: sum,
		})
		if err != nil {
			return err
		}
		provID := prov.ID
		if _, err := q.CreateOutboundJob(ctx, dbgen.CreateOutboundJobParams{
			ID: jobID, TenantID: r.TenantID, MailboxID: r.MailboxID, ProviderID: &provID,
			MailFrom: mb.Address, Recipients: []string{to}, RawBlobID: blob.ID, MessageIDHdr: d.MessageID,
			TraceID: trace.SpanContextFromContext(ctx).TraceID().String(),
		}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "RESET ROLE"); err != nil {
			return err
		}
		_, err = s.queue.InsertTx(ctx, tx, SendArgs{TenantID: r.TenantID, JobID: jobID}, sendInsertOpts())
		return err
	})
	if err != nil {
		return err
	}
	s.m.Submitted.WithLabelValues("auto_reply").Inc()
	s.logger.InfoContext(ctx, "auto-reply queued", "tenant_id", r.TenantID, "job_id", jobID, "relay", prov.Kind)
	return nil
}
