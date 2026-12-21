package inbound

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/events"
	"github.com/mailsail-app/mailsail/internal/mail/blocklist"
	"github.com/mailsail-app/mailsail/internal/mail/bulk"
	"github.com/mailsail-app/mailsail/internal/mail/folders"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/mail/msgauth"
	"github.com/mailsail-app/mailsail/internal/mail/rules"
	"github.com/mailsail-app/mailsail/internal/mail/store"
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
	attachments []store.Attachment
	// blocked are the mailboxes that block the sender.
	blocked map[uuid.UUID]bool
	// pushes are the new inbox messages apps should hear about.
	pushes []pushItem
	// bulk is what the headers say about newsletters and unsubscribing.
	bulk bulk.Info
	// forwards are the copies rules asked for, sent after commit.
	forwards []pendingForward
	// received are all messages filed, for webhooks.
	received []events.Event
	// reportAddrs are the recipients that are a domain's report address;
	// reports are what was read for them.
	reportAddrs []Recipient
	reports     parsedReports
	// toMailboxes is false when the delivery went only to report addresses.
	toMailboxes bool
}

type pushItem struct{ mailboxID, messageID uuid.UUID }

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
	newReports := 0
	err = s.store.TenantTx(ctx, args.TenantID, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		filed, err = s.file(ctx, tx, p)
		if err != nil {
			return err
		}
		if newReports, err = fileReports(ctx, q, d.TenantID, p.reportAddrs, p.reports); err != nil {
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
		if s.events != nil {
			if err := s.events.EmitTx(ctx, tx, d.TenantID, p.received...); err != nil {
				return err
			}
		}
		if s.pusher != nil {
			for _, it := range p.pushes {
				if err := s.pusher.EnqueueTx(ctx, tx, d.TenantID, it.mailboxID, it.messageID, d.TraceID); err != nil {
					return err
				}
			}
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
	if len(p.reportAddrs) > 0 {
		s.metrics.Messages.WithLabelValues(d.Source, "report").Inc()
		s.logger.InfoContext(ctx, "inbound reports filed", "delivery_id", d.ID, "tenant_id", d.TenantID,
			"dmarc", len(p.reports.dmarc), "tls", len(p.reports.tls), "new", newReports)
		if !p.toMailboxes {
			return nil
		}
	}
	var wanted []uuid.UUID // filed and not blocked
	for _, mb := range filed {
		if !p.blocked[mb] {
			wanted = append(wanted, mb)
		}
	}
	if len(p.forwards) > 0 && s.forwarder != nil {
		s.sendForwards(ctx, p)
	}
	if !p.verdict.Junk && s.replier != nil {
		s.autoReply(ctx, p, wanted)
	}
	if !p.verdict.Junk && s.sched != nil && p.auth.DMARC != msgauth.Fail && p.msg.From != nil && len(wanted) > 0 {
		s.schedule(ctx, p, wanted)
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
	var rcpts []Recipient
	if err := json.Unmarshal(d.Recipients, &rcpts); err != nil {
		return nil, fmt.Errorf("recipients: %w", err)
	}
	var mailboxes []Recipient
	mailboxes, p.reportAddrs = reportRecipients(rcpts)
	p.toMailboxes = len(mailboxes) > 0
	if len(p.reportAddrs) > 0 {
		p.reports = s.readReports(ctx, d.ID, raw)
		if !p.toMailboxes {
			return p, nil // reports only: nothing to check or file as mail
		}
	}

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
	p.classify()

	if p.attachments, err = store.PutAttachments(ctx, s.blobs, d.TenantID, p.msg); err != nil {
		return nil, err
	}
	return p, nil
}

// file writes one message per recipient mailbox and returns the mailboxes
// that got a new message.
func (s *Service) file(ctx context.Context, tx pgx.Tx, p *prepared) ([]uuid.UUID, error) {
	q := dbgen.New(tx)
	var rcpts []Recipient
	if err := json.Unmarshal(p.delivery.Recipients, &rcpts); err != nil {
		return nil, fmt.Errorf("recipients: %w", err)
	}
	var mailboxes []uuid.UUID
	for _, r := range rcpts {
		if r.Report != "" {
			continue // a report address: read as reports, not filed
		}
		if r.GroupID != uuid.Nil {
			members, err := s.groupMailboxes(ctx, tx, p, r.GroupID)
			if err != nil {
				return nil, err
			}
			for _, mb := range members {
				if !slices.Contains(mailboxes, mb) {
					mailboxes = append(mailboxes, mb)
				}
			}
			continue
		}
		if !slices.Contains(mailboxes, r.MailboxID) {
			mailboxes = append(mailboxes, r.MailboxID)
		}
	}
	base := map[string]any{"auth": p.auth, "spam": p.verdict, "parse_problems": len(p.msg.Problems)}
	details, _ := json.Marshal(base)
	role := folders.Inbox
	keywords := []string{}
	if p.verdict.Junk {
		role = folders.Junk
		keywords = append(keywords, "$junk")
	}
	deliveryID := p.delivery.ID
	var filed []uuid.UUID
	p.blocked = map[uuid.UUID]bool{}
	for _, mailboxID := range mailboxes {
		role, keywords := role, keywords
		if !p.verdict.Junk && p.msg.From != nil {
			blocked, err := blocklist.Blocked(ctx, tx, mailboxID, p.msg.From.Email)
			if err != nil {
				return nil, err
			}
			if blocked {
				p.blocked[mailboxID] = true
				role, keywords = folders.Junk, []string{"$junk"}
			}
		}
		msg := store.Message{
			TenantID: p.delivery.TenantID, MailboxID: mailboxID, Role: role, Keywords: keywords,
			Parsed: p.msg, RawBlobID: p.delivery.RawBlobID, RawSize: int64(len(p.raw)), Attachments: p.attachments,
			DeliveryID: &deliveryID, ReceivedAt: p.delivery.ReceivedAt,
			Auth: store.Auth{SPF: p.auth.SPF, DKIM: p.auth.DKIM, DMARC: p.auth.DMARC, DMARCPolicy: p.auth.DMARCPolicy,
				SpamScore: float32(p.verdict.Score), Details: details},
		}
		if !p.verdict.Junk && !p.blocked[mailboxID] {
			// The mailbox's own rules file mail that is not junk.
			list, err := rules.ForMailbox(ctx, tx, mailboxID)
			if err != nil {
				return nil, err
			}
			out := rules.Evaluate(list, p.msg)
			if len(out.Matched) > 0 {
				if out.FolderID != nil {
					msg.FolderID = *out.FolderID
				}
				msg.Keywords = append(slices.Clone(keywords), out.Keywords...)
			}
			if err := s.decideForwards(ctx, tx, p, mailboxID, out.Forwards); err != nil {
				return nil, err
			}
			if out.Reject != nil {
				reason := "rejected by rule"
				if out.Reject.Reason != "" {
					reason = out.Reject.Reason
				}
				if _, err := p.ruleEvent(ctx, tx, mailboxID, "reject", "rejected", out.Reject.Rule, "", reason); err != nil {
					return nil, err
				}
				continue
			}
			promo, err := p.promotionFor(ctx, tx, mailboxID)
			if err != nil {
				return nil, err
			}
			if len(promo.Signals) > 0 || promo.Because != "" {
				withPromo := maps.Clone(base)
				withPromo["promotion"] = promo
				msg.Auth.Details, _ = json.Marshal(withPromo)
			}
			if promo.Promotion {
				// The built-in rule: newsletters and promotions are labelled,
				// and filed in Promotions unless a rule chose a folder.
				msg.Keywords = append(slices.Clone(msg.Keywords), bulk.Keyword)
				if msg.FolderID == uuid.Nil {
					folder, ok, err := promotionsFolder(ctx, tx, p.delivery.TenantID, mailboxID)
					if err != nil {
						return nil, err
					}
					if ok {
						msg.FolderID = folder
					}
				}
			}
			slices.Sort(msg.Keywords)
			msg.Keywords = slices.Compact(msg.Keywords)
		}
		msgID, err := store.File(ctx, q, msg)
		if errors.Is(err, store.ErrAlreadyFiled) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !p.verdict.Junk && !p.blocked[mailboxID] {
			if err := p.recordSubscription(ctx, tx, mailboxID); err != nil {
				return nil, err
			}
		}
		filed = append(filed, mailboxID)
		p.received = append(p.received, receivedEvent(p, mailboxID, msgID, msg))
		if msg.Role == folders.Inbox && msg.FolderID == uuid.Nil {
			p.pushes = append(p.pushes, pushItem{mailboxID: mailboxID, messageID: msgID})
		}
	}
	return filed, nil
}

// schedule hands a calendar message to scheduling, for the addresses it
// was delivered to in the given mailboxes.
func (s *Service) schedule(ctx context.Context, p *prepared, mailboxes []uuid.UUID) {
	var rcpts []Recipient
	if err := json.Unmarshal(p.delivery.Recipients, &rcpts); err != nil {
		return
	}
	var addrs []string
	for _, r := range rcpts {
		if slices.Contains(mailboxes, r.MailboxID) && !slices.Contains(addrs, strings.ToLower(r.Address)) {
			addrs = append(addrs, strings.ToLower(r.Address))
		}
	}
	s.sched.Received(ctx, p.delivery.TenantID, addrs, p.msg.From.Email, p.msg)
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

// receivedEvent describes a filed message for webhooks: ids and headers,
// never the body.
func receivedEvent(p *prepared, mailboxID, messageID uuid.UUID, msg store.Message) events.Event {
	to := make([]string, 0, len(p.msg.To))
	for _, a := range p.msg.To {
		to = append(to, a.Email)
	}
	from := ""
	if p.msg.From != nil {
		from = p.msg.From.Email
	}
	folder := msg.Role
	if msg.FolderID != uuid.Nil {
		folder = "" // filed by a rule into the user's own folder
	}
	return events.Event{Type: events.MessageReceived, MailboxID: &mailboxID, Data: map[string]any{
		"mailbox_id":        mailboxID,
		"message_id":        messageID,
		"message_id_header": p.msg.MessageID,
		"from":              from,
		"to":                to,
		"subject":           p.msg.Subject,
		"size":              msg.RawSize,
		"has_attachments":   len(p.attachments) > 0,
		"folder":            folder,
		"junk":              slices.Contains(msg.Keywords, "$junk"),
		"received_at":       p.delivery.ReceivedAt.UTC(),
	}}
}
