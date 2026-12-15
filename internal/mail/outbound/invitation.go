package outbound

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"strings"
	"time"

	gomail "github.com/emersion/go-message/mail"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// Invitation is an iCalendar scheduling message (iTIP over email, RFC
// 6047): a meeting request, reply or cancellation.
type Invitation struct {
	TenantID uuid.UUID
	// From is the sending user's address: a mailbox's address in the
	// workspace.
	From     string
	FromName string
	To       []string
	Subject  string
	Text     string
	// Method is the iTIP method: REQUEST, REPLY or CANCEL.
	Method string
	ICS    []byte
}

// SendInvitation queues a scheduling message. It is not filed in Sent;
// suppressed recipients are left out.
func (s *Service) SendInvitation(ctx context.Context, inv Invitation) error {
	from := strings.ToLower(strings.TrimSpace(inv.From))
	var (
		mb    dbgen.Mailbox
		dom   dbgen.Domain
		prov  dbgen.SenderProvider
		rcpts []string
	)
	seen := map[string]bool{}
	for _, r := range inv.To {
		r = normalizeAddress(strings.TrimSpace(r))
		if validAddress(r) && !seen[strings.ToLower(r)] && !strings.EqualFold(r, from) {
			seen[strings.ToLower(r)] = true
			rcpts = append(rcpts, r)
		}
	}
	if len(rcpts) == 0 {
		return ErrNotSent
	}
	err := s.store.TenantTx(ctx, inv.TenantID, func(tx pgx.Tx) error {
		var mbID uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT id FROM mailboxes WHERE address = $1`, from).Scan(&mbID); err != nil {
			return err
		}
		q := dbgen.New(tx)
		var err error
		if mb, err = q.GetMailbox(ctx, mbID); err != nil {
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
		lower := make([]string, len(rcpts))
		for i, r := range rcpts {
			lower[i] = strings.ToLower(r)
		}
		sup, err := q.SuppressedAmong(ctx, lower)
		if err != nil {
			return err
		}
		blocked := map[string]bool{}
		for _, a := range sup {
			blocked[strings.ToLower(a.Address)] = true
		}
		kept := rcpts[:0]
		for _, r := range rcpts {
			if !blocked[strings.ToLower(r)] {
				kept = append(kept, r)
			}
		}
		rcpts = kept
		if len(rcpts) == 0 {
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
	name := inv.FromName
	if name == "" {
		name = mb.DisplayName
	}
	to := make([]*mail.Address, len(rcpts))
	for i, r := range rcpts {
		to[i] = &mail.Address{Address: r}
	}
	msgID := uuid.Must(uuid.NewV7()).String() + "@" + dom.Name
	raw, err := buildInvitation(&mail.Address{Name: name, Address: from}, to, inv, msgID, s.now())
	if err != nil {
		return fmt.Errorf("build invitation: %w", err)
	}
	jobID, err := s.queueRaw(ctx, inv.TenantID, mb, mb.Address, dom, prov, raw, rcpts, msgID)
	if err != nil {
		return err
	}
	s.m.Submitted.WithLabelValues("invitation").Inc()
	s.logger.InfoContext(ctx, "invitation queued", "tenant_id", inv.TenantID, "job_id", jobID, "method", inv.Method, "recipients", len(rcpts))
	return nil
}

// buildInvitation writes the message as calendar programs expect it: the
// text and the calendar as alternatives, and the calendar again as an
// attachment for programs that only look there.
func buildInvitation(from *mail.Address, to []*mail.Address, inv Invitation, msgID string, date time.Time) ([]byte, error) {
	var h gomail.Header
	h.SetDate(date)
	h.SetAddressList("From", []*gomail.Address{{Name: from.Name, Address: from.Address}})
	h.SetAddressList("To", toGomail(to))
	h.SetSubject(strings.NewReplacer("\r", " ", "\n", " ").Replace(inv.Subject))
	h.SetMessageID(msgID)
	h.Set("MIME-Version", "1.0")
	method := strings.ToUpper(inv.Method)

	var buf bytes.Buffer
	mw, err := gomail.CreateWriter(&buf, h)
	if err != nil {
		return nil, err
	}
	iw, err := mw.CreateInline()
	if err != nil {
		return nil, err
	}
	var th gomail.InlineHeader
	th.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
	th.Set("Content-Transfer-Encoding", "quoted-printable")
	pw, err := iw.CreatePart(th)
	if err != nil {
		return nil, err
	}
	if _, err := io.WriteString(pw, normalizeNewlines(inv.Text)); err != nil {
		return nil, err
	}
	if err := pw.Close(); err != nil {
		return nil, err
	}
	var ch gomail.InlineHeader
	ch.SetContentType("text/calendar", map[string]string{"charset": "utf-8", "method": method})
	ch.Set("Content-Transfer-Encoding", "base64")
	cw, err := iw.CreatePart(ch)
	if err != nil {
		return nil, err
	}
	if _, err := cw.Write(inv.ICS); err != nil {
		return nil, err
	}
	if err := cw.Close(); err != nil {
		return nil, err
	}
	if err := iw.Close(); err != nil {
		return nil, err
	}
	var ah gomail.AttachmentHeader
	ah.SetContentType("application/ics", map[string]string{"name": "invite.ics"})
	ah.SetFilename("invite.ics")
	ah.Set("Content-Transfer-Encoding", "base64")
	aw, err := mw.CreateAttachment(ah)
	if err != nil {
		return nil, err
	}
	if _, err := aw.Write(inv.ICS); err != nil {
		return nil, err
	}
	if err := aw.Close(); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
