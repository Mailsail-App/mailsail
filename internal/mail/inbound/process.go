package inbound

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/folders"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/mail/msgauth"
)

// ProcessArgs is the job that files one accepted delivery.
type ProcessArgs struct {
	TenantID   uuid.UUID `json:"tenant_id"`
	DeliveryID uuid.UUID `json:"delivery_id"`
}

// Kind implements river.JobArgs.
func (ProcessArgs) Kind() string { return "inbound.process" }

// NotifyChannel is the PostgreSQL channel told about new messages.
const NotifyChannel = "mailsail_mail"

// maxSearchText caps how much body text is indexed per message.
const maxSearchText = 256 << 10

// crashHook lets the crash-recovery test kill the process at a chosen
// point. It is nil outside tests.
var crashHook func(stage string)

type processWorker struct {
	river.WorkerDefaults[ProcessArgs]
	svc *Service
}

func (w *processWorker) Work(ctx context.Context, job *river.Job[ProcessArgs]) error {
	return w.svc.process(ctx, job)
}

// prepared is a parsed delivery, ready to be written.
type prepared struct {
	delivery    dbgen.InboundDelivery
	raw         []byte
	msg         *mailmime.Message
	auth        msgauth.Result
	verdict     msgauth.Verdict
	attachments []storedAttachment
}

type storedAttachment struct {
	mailmime.Attachment
	key string
	sum []byte
}

func (s *Service) process(ctx context.Context, job *river.Job[ProcessArgs]) error {
	args := job.Args
	var d dbgen.InboundDelivery
	var blob dbgen.Blob
	err := s.store.Tenant(ctx, args.TenantID, func(q *dbgen.Queries) error {
		var err error
		if d, err = q.GetDelivery(ctx, args.DeliveryID); err != nil {
			return err
		}
		blob, err = q.GetBlob(ctx, d.RawBlobID)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return river.JobCancel(fmt.Errorf("delivery %s not found", args.DeliveryID))
	}
	if err != nil {
		return err
	}
	if d.ProcessedAt != nil {
		return nil // already filed by an earlier attempt
	}
	// Continue the trace started when the message was accepted, so one
	// message can be followed from SMTP or webhook to its mailbox.
	ctx, span := otel.Tracer("mailsail/inbound").Start(withTrace(ctx, d.TraceID), "inbound.process")
	defer span.End()

	p, err := s.prepare(ctx, d, blob)
	if err != nil {
		return err
	}

	var filed []uuid.UUID
	err = s.store.TenantTx(ctx, args.TenantID, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		filed, err = s.file(ctx, q, p)
		if err != nil {
			return err
		}
		if err := q.MarkDeliveryProcessed(ctx, d.ID); err != nil {
			return err
		}
		for _, mailboxID := range filed {
			payload, _ := json.Marshal(map[string]string{"tenant_id": d.TenantID.String(), "mailbox_id": mailboxID.String()})
			if _, err := tx.Exec(ctx, "SELECT pg_notify($1, $2)", NotifyChannel, string(payload)); err != nil {
				return err
			}
		}
		if crashHook != nil {
			crashHook("before-commit")
		}
		if _, err := tx.Exec(ctx, "RESET ROLE"); err != nil {
			return err
		}
		// Completing the job in the same transaction means a crash either
		// loses both (the job runs again) or keeps both (it does not).
		_, err := river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
	if err != nil {
		return err
	}
	if crashHook != nil {
		crashHook("after-commit")
	}

	result := "delivered"
	if p.verdict.Junk {
		result = "junk"
	}
	s.metrics.Messages.WithLabelValues(d.Source, result).Add(float64(len(filed)))
	s.metrics.Latency.WithLabelValues(d.Source).Observe(s.now().Sub(d.ReceivedAt).Seconds())
	s.logger.InfoContext(ctx, "inbound message filed", "delivery_id", d.ID, "tenant_id", d.TenantID,
		"mailboxes", len(filed), "spf", p.auth.SPF, "dkim", p.auth.DKIM, "dmarc", p.auth.DMARC,
		"spam_score", p.verdict.Score, "junk", p.verdict.Junk)
	return nil
}

// prepare does the slow work outside the transaction: read and parse the
// message, run the DNS checks and store attachments.
func (s *Service) prepare(ctx context.Context, d dbgen.InboundDelivery, blob dbgen.Blob) (*prepared, error) {
	rc, err := s.blobs.Get(ctx, blob.StorageKey)
	if err != nil {
		return nil, fmt.Errorf("read message: %w", err)
	}
	raw, err := io.ReadAll(io.LimitReader(rc, blob.Size+1))
	rc.Close()
	if err != nil {
		return nil, fmt.Errorf("read message: %w", err)
	}
	p := &prepared{delivery: d, raw: raw, msg: mailmime.ParseBytes(raw)}

	fromDomain := ""
	if p.msg.From != nil {
		fromDomain = msgauth.DomainOf(p.msg.From.Email)
	}
	signals := msgauth.Signals{
		HasFrom: p.msg.From != nil, HasDate: !p.msg.Date.IsZero(), HasMessageID: p.msg.MessageID != "",
	}
	if len(d.RelayVerdicts) > 0 {
		var rv RelayVerdicts
		if err := json.Unmarshal(d.RelayVerdicts, &rv); err != nil {
			return nil, fmt.Errorf("relay verdicts: %w", err)
		}
		p.auth = rv.Auth
		if p.auth.FromDomain == "" {
			p.auth.FromDomain = fromDomain
		}
		if p.auth.DMARC == msgauth.Fail && p.auth.DMARCPolicy == "" && p.auth.FromDomain != "" {
			p.auth.DMARCPolicy = s.checker.PolicyFor(ctx, p.auth.FromDomain)
		}
		signals.RelaySpam, signals.RelayVirus = rv.Spam, rv.Virus
	} else {
		in := msgauth.Input{HELO: d.Helo, MailFrom: d.MailFrom, FromDomain: fromDomain, Raw: raw}
		if d.RemoteIp != nil {
			in.RemoteIP = net.IP(d.RemoteIp.AsSlice())
		}
		p.auth = s.checker.Check(ctx, in)
	}
	signals.Auth = p.auth
	p.verdict = msgauth.Evaluate(signals)

	for _, a := range p.msg.Attachments {
		sum := sha256.Sum256(a.Data)
		key := BlobKey(d.TenantID, sum[:])
		if err := s.blobs.Put(ctx, key, bytes.NewReader(a.Data), int64(len(a.Data))); err != nil {
			return nil, fmt.Errorf("store attachment: %w", err)
		}
		p.attachments = append(p.attachments, storedAttachment{Attachment: a, key: key, sum: sum[:]})
	}
	return p, nil
}

// file writes one message per recipient mailbox and returns the mailboxes
// that got a new message.
func (s *Service) file(ctx context.Context, q *dbgen.Queries, p *prepared) ([]uuid.UUID, error) {
	var rcpts []Recipient
	if err := json.Unmarshal(p.delivery.Recipients, &rcpts); err != nil {
		return nil, fmt.Errorf("recipients: %w", err)
	}
	var mailboxes []uuid.UUID
	for _, r := range rcpts {
		if !slices.Contains(mailboxes, r.MailboxID) {
			mailboxes = append(mailboxes, r.MailboxID)
		}
	}
	m := p.msg
	authDetails, _ := json.Marshal(map[string]any{"auth": p.auth, "spam": p.verdict, "parse_problems": len(m.Problems)})
	searchText := m.Subject + " " + addressText(m.From) + " " + addressesText(m.To) + " " + addressesText(m.Cc)
	for _, a := range m.Attachments {
		searchText += " " + a.Filename
	}
	body := m.Text
	if len(body) > maxSearchText {
		body = strings.ToValidUTF8(body[:maxSearchText], "")
	}
	searchText = mailmime.SearchText(searchText + " " + body)
	var sentAt *time.Time
	if !m.Date.IsZero() {
		t := m.Date
		sentAt = &t
	}
	fromAddr, fromName := "", ""
	if m.From != nil {
		fromAddr, fromName = m.From.Email, m.From.Name
	}
	hasAttachment := false
	for _, a := range m.Attachments {
		if !a.Inline {
			hasAttachment = true
		}
	}
	role := folders.Inbox
	keywords := []string{}
	if p.verdict.Junk {
		role = folders.Junk
		keywords = append(keywords, "$junk")
	}
	refs := threadRefs(m)

	var filed []uuid.UUID
	for _, mailboxID := range mailboxes {
		deliveryID := p.delivery.ID
		exists, err := q.MessageExists(ctx, dbgen.MessageExistsParams{MailboxID: mailboxID, DeliveryID: &deliveryID})
		if err != nil {
			return nil, err
		}
		if exists {
			continue
		}
		if err := folders.Ensure(ctx, q, p.delivery.TenantID, mailboxID); err != nil {
			return nil, err
		}
		folder, err := q.FolderByRole(ctx, dbgen.FolderByRoleParams{MailboxID: mailboxID, Role: &role})
		if err != nil {
			return nil, fmt.Errorf("folder %s: %w", role, err)
		}
		if err := q.LockMailbox(ctx, mailboxID.String()); err != nil {
			return nil, err
		}
		threadID, err := assignThread(ctx, q, p.delivery.TenantID, mailboxID, m, refs, p.delivery.ReceivedAt)
		if err != nil {
			return nil, err
		}
		msgID, err := q.InsertMessage(ctx, dbgen.InsertMessageParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: p.delivery.TenantID, MailboxID: mailboxID,
			FolderID: folder.ID, ThreadID: threadID, DeliveryID: &deliveryID,
			MessageIDHdr: m.MessageID, InReplyTo: nonNil(m.InReplyTo), ReferencesHdr: nonNil(m.References),
			FromAddr: fromAddr, FromName: fromName,
			ToAddrs: addrJSON(m.To), CcAddrs: addrJSON(m.Cc), ReplyTo: addrJSON(m.ReplyTo),
			Subject: m.Subject, Preview: mailmime.Preview(m.Text, 256), Size: int64(len(p.raw)),
			HasAttachment: hasAttachment, Keywords: keywords, SentAt: sentAt, ReceivedAt: p.delivery.ReceivedAt,
			RawBlobID: p.delivery.RawBlobID,
			Spf:       p.auth.SPF, Dkim: p.auth.DKIM, Dmarc: p.auth.DMARC, DmarcPolicy: p.auth.DMARCPolicy,
			SpamScore: float32(p.verdict.Score), AuthDetails: authDetails, SearchText: searchText,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			continue // filed concurrently
		}
		if err != nil {
			return nil, err
		}
		if err := q.RetainBlob(ctx, p.delivery.RawBlobID); err != nil {
			return nil, err
		}
		for _, a := range p.attachments {
			blob, err := q.UpsertBlob(ctx, dbgen.UpsertBlobParams{
				ID: uuid.Must(uuid.NewV7()), TenantID: p.delivery.TenantID, StorageKey: a.key, Size: int64(len(a.Data)), Sha256: a.sum,
			})
			if err != nil {
				return nil, err
			}
			if err := q.InsertAttachment(ctx, dbgen.InsertAttachmentParams{
				ID: uuid.Must(uuid.NewV7()), TenantID: p.delivery.TenantID, MessageID: msgID, PartID: a.PartID,
				Filename: a.Filename, ContentType: a.ContentType, ContentID: a.ContentID,
				Size: int64(len(a.Data)), BlobID: blob.ID, IsInline: a.Inline,
			}); err != nil {
				return nil, err
			}
		}
		filed = append(filed, mailboxID)
	}
	return filed, nil
}

// threadRefs are the Message-IDs this message replies to.
func threadRefs(m *mailmime.Message) []string {
	var refs []string
	for _, id := range append(slices.Clone(m.InReplyTo), m.References...) {
		if id != "" && id != m.MessageID && !slices.Contains(refs, id) {
			refs = append(refs, id)
		}
	}
	return refs
}

// assignThread puts a message in the thread of the messages it references
// and of earlier-arrived messages that reference it, merging those threads
// if they differ. Threads follow only Message-ID references: two messages
// with the same subject but no references stay apart.
func assignThread(ctx context.Context, q *dbgen.Queries, tenantID, mailboxID uuid.UUID, m *mailmime.Message, refs []string, at time.Time) (uuid.UUID, error) {
	var threads []uuid.UUID
	if len(refs) > 0 {
		ids, err := q.ThreadsReferencedBy(ctx, dbgen.ThreadsReferencedByParams{MailboxID: mailboxID, Ids: refs})
		if err != nil {
			return uuid.Nil, err
		}
		threads = append(threads, ids...)
	}
	if m.MessageID != "" {
		ids, err := q.ThreadsReferencing(ctx, dbgen.ThreadsReferencingParams{MailboxID: mailboxID, MessageID: m.MessageID})
		if err != nil {
			return uuid.Nil, err
		}
		threads = append(threads, ids...)
	}
	slices.SortFunc(threads, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	threads = slices.Compact(threads)
	if len(threads) == 0 {
		id := uuid.Must(uuid.NewV7())
		return id, q.CreateThread(ctx, dbgen.CreateThreadParams{
			ID: id, TenantID: tenantID, MailboxID: mailboxID, SubjectNorm: mailmime.NormalizeSubject(m.Subject), LastMessageAt: at,
		})
	}
	// UUIDv7 sorts by creation time: keep the oldest thread.
	target := threads[0]
	if len(threads) > 1 {
		if err := q.MergeThreads(ctx, dbgen.MergeThreadsParams{Target: target, Sources: threads[1:]}); err != nil {
			return uuid.Nil, err
		}
	}
	return target, q.TouchThread(ctx, dbgen.TouchThreadParams{ID: target, At: at})
}

func addrJSON(list []mailmime.Address) []byte {
	if list == nil {
		list = []mailmime.Address{}
	}
	b, _ := json.Marshal(list)
	return b
}

func addressText(a *mailmime.Address) string {
	if a == nil {
		return ""
	}
	return a.Name + " " + a.Email
}

func addressesText(list []mailmime.Address) string {
	var b strings.Builder
	for i := range list {
		b.WriteString(addressText(&list[i]))
		b.WriteByte(' ')
	}
	return b.String()
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// withTrace makes traceID (hex, as stored on the delivery) the parent of
// spans started from ctx.
func withTrace(ctx context.Context, traceID string) context.Context {
	tid, err := trace.TraceIDFromHex(traceID)
	if err != nil {
		return ctx
	}
	var sid trace.SpanID
	_, _ = rand.Read(sid[:])
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled, Remote: true})
	return trace.ContextWithRemoteSpanContext(ctx, sc)
}
