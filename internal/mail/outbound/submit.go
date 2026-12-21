package outbound

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/trace"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/folders"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/mail/store"
)

// SubmitInput is a stored message (a draft) to send, as JMAP
// EmailSubmission does it.
type SubmitInput struct {
	MailboxID  uuid.UUID
	MessageID  uuid.UUID // the stored message
	IdentityID *uuid.UUID
	// MailFrom is the envelope sender, one of the mailbox's addresses.
	MailFrom   string
	Recipients []string
	// SendAt delays sending (undo send); nil sends now.
	SendAt *time.Time
}

// SubmitResult says what happened to a submission.
type SubmitResult struct {
	Job        dbgen.OutboundJob
	Recipients []string
	Removed    []Removed
}

// Submit queues a stored message for sending. The Bcc header is removed
// from what is sent; the stored copy keeps it.
func (s *Service) Submit(ctx context.Context, id *auth.Identity, in SubmitInput) (SubmitResult, error) {
	var res SubmitResult
	mailFrom := strings.ToLower(strings.TrimSpace(in.MailFrom))
	if !validAddress(mailFrom) {
		return res, apperr.Invalid("invalid_sender", "Choose one of your addresses to send from.")
	}
	fromDomain := mailFrom[strings.LastIndexByte(mailFrom, '@')+1:]
	var rcpts []string
	seen := map[string]bool{}
	for _, r := range in.Recipients {
		r = normalizeAddress(strings.TrimSpace(r))
		if !validAddress(r) {
			return res, apperr.Invalid("invalid_recipient", "%q is not an email address.", r)
		}
		if !seen[strings.ToLower(r)] {
			seen[strings.ToLower(r)] = true
			rcpts = append(rcpts, r)
		}
	}
	if len(rcpts) == 0 {
		return res, apperr.Invalid("no_recipients", "Add at least one recipient.")
	}
	if len(rcpts) > MaxRecipients {
		return res, apperr.Invalid("too_many_recipients", "A message can have at most %d recipients.", MaxRecipients)
	}

	var (
		dom      dbgen.Domain
		prov     dbgen.SenderProvider
		msg      dbgen.Message
		key      string
		delegate bool
	)
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		perm, err := q.MailboxPermission(ctx, dbgen.MailboxPermissionParams{MailboxID: in.MailboxID, UserID: id.UserID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && perm != "owner" && perm != "write") {
			return errSenderNotAllowed
		}
		if err != nil {
			return err
		}
		if delegate, err = sentByDelegate(ctx, q, in.MailboxID, perm); err != nil {
			return err
		}
		dom, err = q.DomainByName(ctx, fromDomain)
		if errors.Is(err, pgx.ErrNoRows) {
			return errSenderNotAllowed
		}
		if err != nil {
			return err
		}
		mb, err := q.ResolveSender(ctx, dbgen.ResolveSenderParams{DomainID: dom.ID, Address: mailFrom})
		if errors.Is(err, pgx.ErrNoRows) {
			mb, err = q.GroupSenderMailbox(ctx, dbgen.GroupSenderMailboxParams{DomainID: &dom.ID, Address: mailFrom, UserID: id.UserID, MailboxID: &in.MailboxID})
		}
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && mb != in.MailboxID) {
			return errSenderNotAllowed
		}
		if err != nil {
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
		msg, err = q.GetMessage(ctx, in.MessageID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && msg.MailboxID != in.MailboxID) {
			return apperr.ErrNotFound
		}
		if err != nil {
			return err
		}
		blob, err := q.GetBlob(ctx, msg.RawBlobID)
		if err != nil {
			return err
		}
		key = blob.StorageKey
		lower := make([]string, len(rcpts))
		for i, r := range rcpts {
			lower[i] = strings.ToLower(r)
		}
		sup, err := q.SuppressedAmong(ctx, lower)
		if err != nil {
			return err
		}
		for _, sp := range sup {
			res.Removed = append(res.Removed, Removed{Address: sp.Address, Reason: sp.Reason})
		}
		return nil
	})
	if err != nil {
		return res, err
	}
	rcpts = slices.DeleteFunc(rcpts, func(r string) bool {
		return slices.ContainsFunc(res.Removed, func(x Removed) bool { return strings.EqualFold(x.Address, r) })
	})
	if len(rcpts) == 0 {
		return res, apperr.Invalid("all_recipients_suppressed", "Every recipient is on the suppression list, so nothing was sent. An admin can review the list under Admin → Suppressions.")
	}

	raw, err := s.readKey(ctx, key)
	if err != nil {
		return res, err
	}
	if raw, err = withoutHeader(raw, "Bcc"); err != nil {
		return res, apperr.Invalid("unreadable_message", "This message cannot be sent: its header could not be read.")
	}
	if s.contentCheck != nil {
		m := mailmime.ParseBytes(raw)
		out := Outgoing{UserID: id.UserID, Recipients: rcpts, Subject: m.Subject, Text: m.Text + "\n" + m.HTML}
		for _, a := range m.Attachments {
			out.Names = append(out.Names, a.Filename)
		}
		if err := s.contentCheck(ctx, id.TenantID, out); err != nil {
			return res, err
		}
	}
	if delegate {
		if raw, err = withoutHeader(raw, "Sender"); err != nil {
			return res, apperr.Invalid("unreadable_message", "This message cannot be sent: its header could not be read.")
		}
		raw = append([]byte("Sender: "+delegateSender(id)+"\r\n"), raw...)
	}
	if len(raw) > MaxMessageBytes+(1<<20) {
		return res, apperr.Invalid("message_too_large", "The message is larger than 25 MB.")
	}
	sender, err := s.relays.Sender(prov)
	if err != nil {
		return res, err
	}
	if sender.SignsWithOwnKey() {
		pk, err := s.box.Open(dom.DkimPrivateKeyEnc, "dkim:"+dom.ID.String())
		if err != nil {
			return res, fmt.Errorf("dkim key: %w", err)
		}
		if raw, err = signDKIM(raw, dom.Name, dom.DkimSelector, pk); err != nil {
			return res, err
		}
	}
	sendKey, sum, err := store.PutRaw(ctx, s.blobs, id.TenantID, raw)
	if err != nil {
		return res, fmt.Errorf("store message: %w", err)
	}
	limits, err := s.limits(ctx, id.TenantID)
	if err != nil {
		return res, err
	}
	jobID := uuid.Must(uuid.NewV7())
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if err := q.LockTenantSending(ctx, id.TenantID.String()); err != nil {
			return err
		}
		if err := limits.check(ctx, q, &id.UserID, len(rcpts)); err != nil {
			return err
		}
		blob, err := q.UpsertBlob(ctx, dbgen.UpsertBlobParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: id.TenantID, StorageKey: sendKey, Size: int64(len(raw)), Sha256: sum,
		})
		if err != nil {
			return err
		}
		userID, provID, msgID := id.UserID, prov.ID, in.MessageID
		res.Job, err = q.CreateOutboundJob(ctx, dbgen.CreateOutboundJobParams{
			ID: jobID, TenantID: id.TenantID, MailboxID: in.MailboxID, MessageID: &msgID, ProviderID: &provID, UserID: &userID,
			MailFrom: mailFrom, Recipients: rcpts, RawBlobID: blob.ID, MessageIDHdr: msg.MessageIDHdr,
			TraceID: trace.SpanContextFromContext(ctx).TraceID().String(), IdentityID: in.IdentityID, SendAt: in.SendAt,
		})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "RESET ROLE"); err != nil {
			return err
		}
		opts := sendInsertOpts()
		if in.SendAt != nil {
			opts.ScheduledAt = *in.SendAt
		}
		_, err = s.queue.InsertTx(ctx, tx, SendArgs{TenantID: id.TenantID, JobID: jobID}, opts)
		return err
	})
	if err != nil {
		s.countRefusal(err)
		return res, err
	}
	s.m.Submitted.WithLabelValues("queued").Inc()
	s.logger.InfoContext(ctx, "outbound message queued", "tenant_id", id.TenantID, "job_id", jobID,
		"relay", prov.Kind, "recipients", len(rcpts), "suppressed", len(res.Removed), "size", len(raw), "delayed", in.SendAt != nil)
	res.Recipients = rcpts
	if res.Removed == nil {
		res.Removed = []Removed{}
	}
	return res, nil
}

// ErrTooLate means a submission can no longer be cancelled.
var ErrTooLate = errors.New("outbound: already sending")

// Cancel cancels a delayed submission of a mailbox before it is sent. A
// message waiting in the Scheduled folder goes back to Drafts.
func (s *Service) Cancel(ctx context.Context, tenantID, mailboxID, jobID uuid.UUID) error {
	return s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		job, err := q.GetOutboundJob(ctx, jobID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && job.MailboxID != mailboxID) {
			return apperr.ErrNotFound
		}
		if err != nil {
			return err
		}
		if job.Status == "cancelled" {
			return nil
		}
		if _, err := q.CancelOutboundJob(ctx, jobID); errors.Is(err, pgx.ErrNoRows) {
			return ErrTooLate
		} else if err != nil {
			return err
		}
		s.m.Submitted.WithLabelValues("cancelled").Inc()
		return leaveScheduled(ctx, tx, job.MessageID, folders.Drafts)
	})
}

func (s *Service) readKey(ctx context.Context, key string) ([]byte, error) {
	r, err := s.blobs.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var buf bytes.Buffer
	_, err = buf.ReadFrom(r)
	return buf.Bytes(), err
}

// withoutHeader removes a header field from a raw message, keeping the
// rest byte for byte.
func withoutHeader(raw []byte, name string) ([]byte, error) {
	end := bytes.Index(raw, []byte("\r\n\r\n"))
	sep := 4
	if end < 0 {
		end = bytes.Index(raw, []byte("\n\n"))
		sep = 2
	}
	if end < 0 {
		return raw, nil
	}
	head := raw[:end+sep/2]
	var out bytes.Buffer
	out.Grow(len(raw))
	skipping := false
	for len(head) > 0 {
		i := bytes.IndexByte(head, '\n')
		line := head
		if i >= 0 {
			line = head[:i+1]
		}
		head = head[len(line):]
		if line[0] == ' ' || line[0] == '\t' {
			if !skipping {
				out.Write(line)
			}
			continue
		}
		field, _, _ := bytes.Cut(line, []byte(":"))
		skipping = strings.EqualFold(strings.TrimSpace(string(field)), name)
		if !skipping {
			out.Write(line)
		}
	}
	out.Write(raw[end+sep/2:])
	return out.Bytes(), nil
}
