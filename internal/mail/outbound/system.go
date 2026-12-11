package outbound

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/outbound/provider"
)

// SystemMail is a message Mailsail itself sends to a user, such as a
// password reset link, to an address outside the workspace.
type SystemMail struct {
	TenantID uuid.UUID
	// UserID picks the mailbox it goes out under (theirs, if any).
	UserID  uuid.UUID
	To      string
	Subject string
	Text    string
}

// SendSystem sends a system message. With a system sender set it goes out
// through that at once. Otherwise it is queued through the workspace's
// default relay from no-reply@ one of its verified domains, so it needs
// both; without them it returns ErrNotSent. It is not filed in Sent.
func (s *Service) SendSystem(ctx context.Context, m SystemMail) error {
	to := normalizeAddress(strings.TrimSpace(m.To))
	if !validAddress(to) {
		return ErrNotSent
	}
	subject := strings.NewReplacer("\r", " ", "\n", " ").Replace(m.Subject)
	if s.system != nil {
		return s.sendSystemDirect(ctx, m, to, subject)
	}
	var (
		mb   dbgen.Mailbox
		dom  dbgen.Domain
		prov dbgen.SenderProvider
	)
	err := s.store.Tenant(ctx, m.TenantID, func(q *dbgen.Queries) error {
		var err error
		if mb, err = q.SystemMailbox(ctx, m.UserID); err != nil {
			return err
		}
		if dom, err = q.SystemDomain(ctx); err != nil {
			return err
		}
		prov, err = q.DefaultSender(ctx)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotSent
	}
	if err != nil {
		return err
	}
	d := draft{
		From: &mail.Address{Name: "Mailsail", Address: "no-reply@" + dom.Name}, To: []*mail.Address{{Address: to}},
		Subject: subject, Text: m.Text, Date: s.now(),
		MessageID: uuid.Must(uuid.NewV7()).String() + "@" + dom.Name,
		Extra:     [][2]string{{"Auto-Submitted", "auto-generated"}, {"X-Auto-Response-Suppress", "All"}},
	}
	raw, err := d.build()
	if err != nil {
		return fmt.Errorf("build system mail: %w", err)
	}
	jobID, err := s.queueRaw(ctx, m.TenantID, mb, "no-reply@"+dom.Name, dom, prov, raw, []string{to}, d.MessageID)
	if err != nil {
		return err
	}
	s.m.Submitted.WithLabelValues("system").Inc()
	s.logger.InfoContext(ctx, "system mail queued", "tenant_id", m.TenantID, "job_id", jobID, "relay", prov.Kind)
	return nil
}

// systemSendTimeout bounds one direct send, so a slow relay does not hold
// up the request that asked for it.
const systemSendTimeout = 20 * time.Second

func (s *Service) sendSystemDirect(ctx context.Context, m SystemMail, to, subject string) error {
	domain := s.systemFrom.Address[strings.LastIndex(s.systemFrom.Address, "@")+1:]
	id := uuid.Must(uuid.NewV7()).String()
	d := draft{
		From: s.systemFrom, To: []*mail.Address{{Address: to}}, Subject: subject, Text: m.Text, Date: s.now(),
		MessageID: id + "@" + domain,
		Extra:     [][2]string{{"Auto-Submitted", "auto-generated"}, {"X-Auto-Response-Suppress", "All"}},
	}
	raw, err := d.build()
	if err != nil {
		return fmt.Errorf("build system mail: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, systemSendTimeout)
	defer cancel()
	ref, err := s.system.Send(ctx, provider.Message{MailFrom: s.systemFrom.Address, Recipients: []string{to}, Raw: raw, IdempotencyKey: id})
	if err != nil {
		s.m.Submitted.WithLabelValues("system_failed").Inc()
		return fmt.Errorf("send system mail: %w", err)
	}
	s.m.Submitted.WithLabelValues("system").Inc()
	s.logger.InfoContext(ctx, "system mail sent", "tenant_id", m.TenantID, "relay_id", ref)
	return nil
}
