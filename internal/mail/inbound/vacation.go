package inbound

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
)

// AutoReply is an automatic answer (vacation response) from a mailbox.
type AutoReply struct {
	TenantID, MailboxID uuid.UUID
	To                  string
	Subject             string
	Text, HTML          string
	// InReplyTo and References thread the reply with the message it
	// answers (ids without brackets).
	InReplyTo  string
	References []string
}

// ErrNotSent means an auto-reply was skipped: the mailbox cannot send now
// (domain not ready, no relay, the recipient is suppressed, the daily
// limit is reached).
var ErrNotSent = errors.New("auto-reply not sent")

// AutoReplier sends vacation responses.
type AutoReplier interface {
	SendAutoReply(ctx context.Context, r AutoReply) error
}

// SetAutoReplier enables vacation responses.
func (s *Service) SetAutoReplier(r AutoReplier) { s.replier = r }

// ReplyInterval is how often one sender gets the same auto-reply.
const ReplyInterval = 4 * 24 * time.Hour

// wantsAutoReply follows RFC 3834: never answer automatic mail, lists,
// bounces or messages without a sender.
func wantsAutoReply(env string, m *mailmime.Message) bool {
	if env == "" || m.From == nil || m.From.Email == "" {
		return false
	}
	local := strings.ToLower(m.From.Email)
	if i := strings.IndexByte(local, '@'); i >= 0 {
		local = local[:i]
	}
	for _, p := range []string{"mailer-daemon", "postmaster", "noreply", "no-reply", "donotreply", "do-not-reply", "bounce"} {
		if strings.HasPrefix(local, p) {
			return false
		}
	}
	h := m.Header
	if v := strings.ToLower(strings.TrimSpace(h.Get("Auto-Submitted"))); v != "" && v != "no" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(h.Get("Precedence"))) {
	case "bulk", "list", "junk", "auto_reply":
		return false
	}
	for _, f := range []string{"List-Id", "List-Unsubscribe", "List-Post", "X-Auto-Response-Suppress", "Feedback-ID"} {
		if h.Has(f) {
			return false
		}
	}
	return true
}

// autoReply answers a delivered message for each mailbox with an active
// auto-reply. Failures are logged; the message is already filed.
func (s *Service) autoReply(ctx context.Context, p *prepared, mailboxes []uuid.UUID) {
	if !wantsAutoReply(p.delivery.MailFrom, p.msg) {
		return
	}
	sender := strings.ToLower(p.msg.From.Email)
	now := s.now()
	for _, mb := range mailboxes {
		var (
			subject, text, html *string
			address             string
			send                bool
		)
		err := s.store.TenantTx(ctx, p.delivery.TenantID, func(tx pgx.Tx) error {
			err := tx.QueryRow(ctx, `SELECT v.subject, v.text_body, v.html_body, m.address FROM vacation_responses v
				JOIN mailboxes m ON m.id = v.mailbox_id
				WHERE v.mailbox_id = $1 AND v.is_enabled AND (v.from_date IS NULL OR v.from_date <= $2) AND (v.to_date IS NULL OR v.to_date > $2)`,
				mb, now).Scan(&subject, &text, &html, &address)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			if sender == address {
				return nil
			}
			// Once per sender per interval.
			tag, err := tx.Exec(ctx, `INSERT INTO vacation_replies (mailbox_id, address, tenant_id, sent_at) VALUES ($1, $2, $3, $4)
				ON CONFLICT (mailbox_id, address) DO UPDATE SET sent_at = EXCLUDED.sent_at WHERE vacation_replies.sent_at < $5`,
				mb, sender, p.delivery.TenantID, now, now.Add(-ReplyInterval))
			if err != nil {
				return err
			}
			send = tag.RowsAffected() == 1
			return nil
		})
		if err != nil {
			s.logger.WarnContext(ctx, "auto-reply lookup failed", "mailbox_id", mb, "error", err)
			continue
		}
		if !send {
			continue
		}
		subj := "Auto: " + p.msg.Subject
		if subject != nil && strings.TrimSpace(*subject) != "" {
			subj = *subject
		}
		r := AutoReply{TenantID: p.delivery.TenantID, MailboxID: mb, To: sender, Subject: subj,
			InReplyTo: p.msg.MessageID, References: append(append([]string{}, p.msg.References...), p.msg.MessageID)}
		if p.msg.MessageID == "" {
			r.References = nil
		}
		if text != nil {
			r.Text = *text
		}
		if html != nil {
			r.HTML = *html
			if r.Text == "" {
				r.Text = mailmime.HTMLToText(*html)
			}
		}
		if err := s.replier.SendAutoReply(ctx, r); err != nil && !errors.Is(err, ErrNotSent) {
			s.logger.WarnContext(ctx, "auto-reply failed", "mailbox_id", mb, "error", err)
		}
	}
}
