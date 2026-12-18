package inbound

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/bulk"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/mail/msgauth"
	"github.com/mailsail-app/mailsail/internal/mail/rules"
)

// ForwardedHeader lists the mailboxes a message was forwarded by, so a
// forward that comes back is not sent again.
const ForwardedHeader = "X-Mailsail-Forwarded-For"

// MaxForwardHops is how many forwards a message may already have been
// through and still be forwarded.
const MaxForwardHops = 3

// MaxForwardSize is the largest message rules forward.
const MaxForwardSize = 25 << 20

// DefaultForwardLimit is how many messages a mailbox forwards per 24 hours
// unless SetForwardLimit says otherwise.
const DefaultForwardLimit = 100

// Forward is a copy of a received message a rule sends on.
type Forward struct {
	TenantID, MailboxID uuid.UUID
	To                  string
	Msg                 *mailmime.Message
	// Hops are the mailboxes that forwarded it before, then this one.
	Hops []string
}

// Forwarder sends forwarded copies through the workspace's relay.
type Forwarder interface {
	SendForward(ctx context.Context, f Forward) error
}

// SetForwarder enables the forward rule action.
func (s *Service) SetForwarder(f Forwarder) { s.forwarder = f }

// SetForwardLimit sets how many messages one mailbox may forward per 24
// hours; 0 turns forwarding off.
func (s *Service) SetForwardLimit(n int) { s.forwardLimit = n }

// pendingForward is a forward decided while filing, sent after commit.
type pendingForward struct {
	eventID, mailboxID uuid.UUID
	address, to, rule  string
}

// forwardHops reads the mailboxes a message was already forwarded by.
func forwardHops(m *mailmime.Message) []string {
	var hops []string
	for _, v := range m.Header.Values(ForwardedHeader) {
		for _, a := range strings.Split(v, ",") {
			if a = strings.ToLower(strings.TrimSpace(a)); a != "" {
				hops = append(hops, a)
			}
		}
	}
	return hops
}

// forwardable says why a message may not be forwarded at all, or "".
// Reasons of skipped forwards are codes the apps translate.
// Forwarding sends mail out under the workspace's name, so only mail whose
// sender is proven (and not junk, which never reaches the rules) goes on.
func (p *prepared) forwardable() string {
	a := p.auth
	authenticated := a.DMARC == msgauth.Pass || (a.DMARC != msgauth.Fail && (a.DKIM == msgauth.Pass || a.SPF == msgauth.Pass))
	switch {
	case p.msg.From == nil || p.msg.From.Email == "":
		return "no_sender"
	case !authenticated:
		return "unauthenticated"
	case len(p.raw) > MaxForwardSize:
		return "too_large"
	case len(forwardHops(p.msg)) >= MaxForwardHops:
		return "too_many_hops"
	}
	return ""
}

// mailboxAddress is the mailbox's own address.
func mailboxAddress(ctx context.Context, tx pgx.Tx, mailboxID uuid.UUID) (string, error) {
	var addr string
	err := tx.QueryRow(ctx, `SELECT address FROM mailboxes WHERE id = $1`, mailboxID).Scan(&addr)
	return addr, err
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// ruleEvent records what a rule did with mail that did not simply land in
// the mailbox.
func (p *prepared) ruleEvent(ctx context.Context, tx pgx.Tx, mailboxID uuid.UUID, kind, status, rule, target, reason string) (uuid.UUID, error) {
	id := uuid.Must(uuid.NewV7())
	sender := ""
	if p.msg.From != nil {
		sender = strings.ToLower(p.msg.From.Email)
	}
	deliveryID := p.delivery.ID
	_, err := tx.Exec(ctx, `INSERT INTO mail_rule_events (id, tenant_id, mailbox_id, delivery_id, kind, status, rule_name, target, sender, subject, reason)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		id, p.delivery.TenantID, mailboxID, deliveryID, kind, status, clip(rule, 100), target, clip(sender, 254), clip(p.msg.Subject, 300), clip(reason, 300))
	return id, err
}

// decideForwards checks each forward a mailbox's rules asked for against
// loops and the daily cap, records it, and keeps the ones to send.
func (s *Service) decideForwards(ctx context.Context, tx pgx.Tx, p *prepared, mailboxID uuid.UUID, list []rules.Forward) error {
	if len(list) == 0 {
		return nil
	}
	q := dbgen.New(tx)
	if err := q.LockMailbox(ctx, mailboxID.String()); err != nil {
		return err
	}
	address, err := mailboxAddress(ctx, tx, mailboxID)
	if err != nil {
		return err
	}
	var sent int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM mail_rule_events WHERE mailbox_id = $1 AND kind = 'forward' AND status = 'forwarded'
		AND created_at > $2`, mailboxID, s.now().Add(-24*time.Hour)).Scan(&sent); err != nil {
		return err
	}
	general := p.forwardable()
	for _, f := range list {
		reason := general
		switch {
		case reason != "":
		case s.forwarder == nil || s.forwardLimit == 0:
			reason = "off"
		case f.To == address:
			reason = "self"
		case containsFold(forwardHops(p.msg), address) || containsFold(forwardHops(p.msg), f.To):
			reason = "loop"
		case sent >= s.forwardLimit:
			reason = "daily_limit"
		}
		status := "forwarded"
		if reason != "" {
			status = "skipped"
		}
		id, err := p.ruleEvent(ctx, tx, mailboxID, "forward", status, f.Rule, f.To, reason)
		if err != nil {
			return err
		}
		if reason == "" {
			sent++
			p.forwards = append(p.forwards, pendingForward{eventID: id, mailboxID: mailboxID, address: address, to: f.To, rule: f.Rule})
		}
	}
	return nil
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

// sendForwards sends the forwards decided while filing. A forward the relay
// cannot take is marked skipped; one that went out is audited.
func (s *Service) sendForwards(ctx context.Context, p *prepared) {
	for _, f := range p.forwards {
		err := s.forwarder.SendForward(ctx, Forward{TenantID: p.delivery.TenantID, MailboxID: f.mailboxID, To: f.to, Msg: p.msg,
			Hops: append(forwardHops(p.msg), f.address)})
		var reason string
		switch {
		case errors.Is(err, ErrNotSent):
			reason = "cannot_send"
		case err != nil:
			s.logger.WarnContext(ctx, "forward failed", "mailbox_id", f.mailboxID, "error", err)
			reason = "send_failed"
		}
		werr := s.store.TenantTx(ctx, p.delivery.TenantID, func(tx pgx.Tx) error {
			if reason != "" {
				_, err := tx.Exec(ctx, `UPDATE mail_rule_events SET status = 'skipped', reason = $2 WHERE id = $1`, f.eventID, reason)
				return err
			}
			sender := ""
			if p.msg.From != nil {
				sender = strings.ToLower(p.msg.From.Email)
			}
			return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: p.delivery.TenantID, Action: audit.MailForwarded,
				Target: f.mailboxID.String(), Detail: map[string]any{"rule": f.rule, "to": f.to, "from": sender, "delivery_id": p.delivery.ID}})
		})
		if werr != nil {
			s.logger.WarnContext(ctx, "recording forward failed", "mailbox_id", f.mailboxID, "error", werr)
		}
	}
}

// promotionsFolder is where the built-in rule files newsletters and
// promotions for a mailbox; ok is false when the mailbox turned it off.
func promotionsFolder(ctx context.Context, tx pgx.Tx, tenantID, mailboxID uuid.UUID) (uuid.UUID, bool, error) {
	var on bool
	var folder *uuid.UUID
	err := tx.QueryRow(ctx, `SELECT promotions, promotions_folder_id FROM mailbox_sorting WHERE mailbox_id = $1`, mailboxID).Scan(&on, &folder)
	if errors.Is(err, pgx.ErrNoRows) {
		on = true
	} else if err != nil {
		return uuid.Nil, false, err
	}
	if !on {
		return uuid.Nil, false, nil
	}
	if folder != nil {
		return *folder, true, nil
	}
	id, err := EnsurePromotionsFolder(ctx, tx, tenantID, mailboxID)
	return id, err == nil, err
}

// PromotionsFolderName is the folder newsletters and promotions go to.
const PromotionsFolderName = "Promotions"

// EnsurePromotionsFolder finds or makes the mailbox's Promotions folder and
// remembers it. A top-level folder already named Promotions is reused.
func EnsurePromotionsFolder(ctx context.Context, tx pgx.Tx, tenantID, mailboxID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM folders WHERE mailbox_id = $1 AND parent_id IS NULL AND role IS NULL AND lower(name) = lower($2)
		ORDER BY created_at LIMIT 1`, mailboxID, PromotionsFolderName).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		id = uuid.Must(uuid.NewV7())
		_, err = tx.Exec(ctx, `INSERT INTO folders (id, tenant_id, mailbox_id, name, sort_order) VALUES ($1, $2, $3, $4, 10)`,
			id, tenantID, mailboxID, PromotionsFolderName)
	}
	if err != nil {
		return uuid.Nil, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO mailbox_sorting (mailbox_id, tenant_id, promotions_folder_id) VALUES ($1, $2, $3)
		ON CONFLICT (mailbox_id) DO UPDATE SET promotions_folder_id = EXCLUDED.promotions_folder_id, updated_at = now()`, mailboxID, tenantID, id)
	return id, err
}

// recordSubscription remembers a sender that offers a way to unsubscribe.
func (p *prepared) recordSubscription(ctx context.Context, tx pgx.Tx, mailboxID uuid.UUID) error {
	u := p.bulk.Unsubscribe
	if !u.Any() || p.msg.From == nil || p.msg.From.Email == "" {
		return nil
	}
	// RFC 8058: a one-click POST is only safe when a valid DKIM signature
	// vouches for the headers that ask for it.
	oneClick := u.OneClick && p.auth.DKIM == msgauth.Pass
	_, err := tx.Exec(ctx, `INSERT INTO mail_subscriptions (id, tenant_id, mailbox_id, sender, sender_name, list_id, unsubscribe_url, unsubscribe_mail,
			one_click, last_subject, last_seen_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (mailbox_id, sender) DO UPDATE SET sender_name = EXCLUDED.sender_name, list_id = EXCLUDED.list_id,
			unsubscribe_url = EXCLUDED.unsubscribe_url, unsubscribe_mail = EXCLUDED.unsubscribe_mail, one_click = EXCLUDED.one_click,
			last_subject = EXCLUDED.last_subject, last_seen_at = greatest(mail_subscriptions.last_seen_at, EXCLUDED.last_seen_at),
			messages = mail_subscriptions.messages + 1`,
		uuid.Must(uuid.NewV7()), p.delivery.TenantID, mailboxID, clip(strings.ToLower(p.msg.From.Email), 254), clip(p.msg.From.Name, 200),
		clip(strings.TrimSpace(p.msg.Header.Get("List-Id")), 300), u.URL, u.Mail, oneClick, clip(p.msg.Subject, 300), p.delivery.ReceivedAt)
	return err
}

// classify reads the bulk-mail headers once per message.
func (p *prepared) classify() { p.bulk = bulk.Classify(p.msg) }

// Promotion is the built-in rule's decision for one mailbox, kept with the
// message (auth_details "promotion") so a misfiled message can be
// explained.
type Promotion struct {
	Promotion bool `json:"promotion"`
	// Signals are the bulk-mail headers the message has.
	Signals []string `json:"signals,omitempty"`
	// Because names what decided against the headers, if anything:
	// learned (someone moved this sender's mail before), contact (the
	// sender is in a member's contacts), written-to (the mailbox has sent
	// them mail), reply (the message answers one the mailbox sent) or
	// auto-reply.
	Because string `json:"because,omitempty"`
}

// maxRefs bounds the message ids a reply is matched against.
const maxRefs = 20

// promotionFor decides whether the message is a promotion for mailboxID:
// what people taught the mailbox first, then the headers, except for
// mail from people the mailbox knows.
func (p *prepared) promotionFor(ctx context.Context, tx pgx.Tx, mailboxID uuid.UUID) (Promotion, error) {
	d := Promotion{Signals: p.bulk.Reasons}
	from := ""
	if p.msg.From != nil {
		from = strings.ToLower(p.msg.From.Email)
	}
	if from != "" {
		var learned bool
		err := tx.QueryRow(ctx, `SELECT promotions FROM sender_sorting WHERE mailbox_id = $1 AND address = $2`, mailboxID, from).Scan(&learned)
		switch {
		case err == nil:
			d.Promotion, d.Because = learned, "learned"
			return d, nil
		case !errors.Is(err, pgx.ErrNoRows):
			return d, err
		}
	}
	if p.bulk.AutoReply {
		d.Because = "auto-reply"
		return d, nil
	}
	if !p.bulk.Bulk {
		return d, nil
	}
	if from != "" {
		var because string
		err := tx.QueryRow(ctx, `SELECT CASE
				WHEN EXISTS (SELECT 1 FROM sent_recipients WHERE mailbox_id = $1 AND address = $2) THEN 'written-to'
				WHEN EXISTS (SELECT 1 FROM contacts c JOIN addressbooks a ON a.id = c.addressbook_id
					JOIN mailbox_members mm ON mm.user_id = a.owner_id AND mm.mailbox_id = $1 AND mm.permission IN ('owner', 'write')
					WHERE c.emails @> ARRAY[$2]::text[]) THEN 'contact'
				ELSE '' END`, mailboxID, from).Scan(&because)
		if err != nil {
			return d, err
		}
		if because != "" {
			d.Because = because
			return d, nil
		}
	}
	if refs := p.replyRefs(); len(refs) > 0 {
		var reply bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM messages m JOIN folders f ON f.id = m.folder_id AND f.role = 'sent'
			WHERE m.mailbox_id = $1 AND m.message_id_hdr = ANY ($2::text[]))`, mailboxID, refs).Scan(&reply)
		if err != nil {
			return d, err
		}
		if reply {
			d.Because = "reply"
			return d, nil
		}
	}
	d.Promotion = true
	return d, nil
}

// replyRefs are the message ids the message answers: In-Reply-To and the
// most recent References.
func (p *prepared) replyRefs() []string {
	refs := append([]string(nil), p.msg.InReplyTo...)
	r := p.msg.References
	if len(r) > maxRefs {
		r = r[len(r)-maxRefs:]
	}
	for _, id := range r {
		if id != "" && !slices.Contains(refs, id) {
			refs = append(refs, id)
		}
	}
	return refs
}
