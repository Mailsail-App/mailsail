package outbound

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/relay"
)

// RecordEvents stores delivery events a relay reported. Hard bounces and
// complaints put the address on the workspace's suppression list. Events
// for messages Mailsail does not know (sent outside it, or long deleted)
// are ignored; repeats of an event are stored once.
func (s *Service) RecordEvents(ctx context.Context, p dbgen.SenderProvider, evs []relay.DeliveryEvent) error {
	byMsg := map[string][]relay.DeliveryEvent{}
	for _, e := range evs {
		byMsg[e.ProviderMessageID] = append(byMsg[e.ProviderMessageID], e)
	}
	reported := map[uuid.UUID]bool{} // workspaces with new bounces or complaints
	type bounce struct {
		job                dbgen.OutboundJob
		rcpt, kind, detail string
		at                 time.Time
	}
	var bounces []bounce
	defer func() {
		for _, b := range bounces {
			s.emitBounce(ctx, b.job, b.rcpt, b.kind, b.detail, b.at)
		}
	}()
	defer func() {
		for t := range reported {
			if err := s.checkReputation(ctx, t); err != nil {
				s.logger.ErrorContext(ctx, "check sending reputation", "tenant_id", t, "error", err)
			}
		}
	}()
	for msgID, list := range byMsg {
		var job dbgen.OutboundJob
		err := s.store.System(ctx, func(q *dbgen.Queries) error {
			var err error
			job, err = q.FindOutboundByProviderMsg(ctx, dbgen.FindOutboundByProviderMsgParams{ProviderID: &p.ID, ProviderMsgID: &msgID})
			return err
		})
		if errors.Is(err, pgx.ErrNoRows) {
			s.logger.DebugContext(ctx, "delivery event for unknown message", "provider_id", p.ID, "events", len(list))
			continue
		}
		if err != nil {
			return err
		}
		if job.TenantID != p.TenantID {
			continue // cannot happen: provider ids are per workspace
		}
		var found []bounce
		err = s.store.Tenant(ctx, job.TenantID, func(q *dbgen.Queries) error {
			found = found[:0]
			for _, e := range list {
				rcpt := strings.ToLower(strings.TrimSpace(e.Recipient))
				if rcpt == "" {
					continue
				}
				var ext *string
				if e.ExternalID != "" {
					ext = &e.ExternalID
				}
				at := e.At
				if at.IsZero() {
					at = s.now()
				}
				n, err := q.InsertDeliveryEvent(ctx, dbgen.InsertDeliveryEventParams{
					ID: uuid.Must(uuid.NewV7()), TenantID: job.TenantID, OutboundJobID: job.ID, Recipient: rcpt,
					Type: e.Type, Detail: truncate(e.Detail), ExternalID: ext, OccurredAt: at,
				})
				if err != nil {
					return err
				}
				if n == 0 {
					continue // a repeat
				}
				s.m.Events.WithLabelValues(e.Type).Inc()
				switch e.Type {
				case relay.EventBouncedHard:
					found = append(found, bounce{job, rcpt, "hard", e.Detail, at})
				case relay.EventBouncedSoft:
					found = append(found, bounce{job, rcpt, "soft", e.Detail, at})
				}
				reason := ""
				switch e.Type {
				case relay.EventBouncedHard:
					reason = "hard_bounce"
				case relay.EventComplaint:
					reason = "complaint"
				}
				if reason != "" {
					reported[job.TenantID] = true
					if _, err := q.AddSuppression(ctx, dbgen.AddSuppressionParams{
						TenantID: job.TenantID, Address: rcpt, Reason: reason, Source: p.Kind, Detail: truncate(e.Detail),
					}); err != nil {
						return err
					}
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		bounces = append(bounces, found...)
	}
	return nil
}

// Suppression is an address the workspace does not send to.
type Suppression struct {
	Address   string    `json:"address"`
	Reason    string    `json:"reason"`
	Source    string    `json:"source"`
	Detail    string    `json:"detail"`
	CreatedAt time.Time `json:"created_at"`
}

// ListSuppressions returns suppressed addresses, newest first, optionally
// those containing query.
func (s *Service) ListSuppressions(ctx context.Context, id *auth.Identity, query string) ([]Suppression, error) {
	out := []Suppression{}
	var q *string
	if query = strings.ToLower(strings.TrimSpace(query)); query != "" {
		q = &query
	}
	err := s.store.Tenant(ctx, id.TenantID, func(qs *dbgen.Queries) error {
		rows, err := qs.ListSuppressions(ctx, dbgen.ListSuppressionsParams{Limit: 500, Query: q})
		for _, r := range rows {
			out = append(out, Suppression{Address: r.Address, Reason: r.Reason, Source: r.Source, Detail: r.Detail, CreatedAt: r.CreatedAt})
		}
		return err
	})
	return out, err
}

// SuppressionInput adds an address by hand.
type SuppressionInput struct {
	Address string `json:"address"`
	Note    string `json:"note"`
}

// AddSuppression puts an address on the list by hand.
func (s *Service) AddSuppression(ctx context.Context, id *auth.Identity, in SuppressionInput, m auth.Meta) (Suppression, error) {
	a, err := mail.ParseAddress(strings.TrimSpace(in.Address))
	if err != nil || !validAddress(a.Address) {
		return Suppression{}, apperr.Invalid("invalid_address", "Enter an email address.")
	}
	addr := strings.ToLower(a.Address)
	note := strings.TrimSpace(in.Note)
	if len(note) > 500 {
		note = note[:500]
	}
	var out Suppression
	err = s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		n, err := q.AddSuppression(ctx, dbgen.AddSuppressionParams{TenantID: id.TenantID, Address: addr, Reason: "manual", Source: "admin", Detail: note})
		if err != nil {
			return err
		}
		if n == 0 {
			return apperr.New(http.StatusConflict, "already_suppressed", "%s is already on the suppression list.", addr)
		}
		out = Suppression{Address: addr, Reason: "manual", Source: "admin", Detail: note, CreatedAt: s.now()}
		return audit.Record(ctx, q, audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.SuppressionAdd, Target: addr, IP: m.IP})
	})
	return out, err
}

// RemoveSuppression takes an address off the list, so mail to it is sent
// again.
func (s *Service) RemoveSuppression(ctx context.Context, id *auth.Identity, address string, m auth.Meta) error {
	addr := strings.ToLower(strings.TrimSpace(address))
	return s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		n, err := q.DeleteSuppression(ctx, addr)
		if err != nil {
			return err
		}
		if n == 0 {
			return apperr.New(http.StatusNotFound, "not_found", "That address is not on the suppression list.")
		}
		return audit.Record(ctx, q, audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.SuppressionRemove, Target: addr, IP: m.IP})
	})
}

// SendingSettings is the workspace's sending limit and today's use.
type SendingSettings struct {
	// DailyLimit is the workspace's own limit (null: the default applies).
	DailyLimit *int `json:"daily_limit"`
	// DefaultLimit is the installation's default (null: none).
	DefaultLimit *int `json:"default_limit"`
	// Effective is the limit in force (null: unlimited).
	Effective *int `json:"effective_limit"`
	// UsedToday counts recipients since midnight UTC.
	UsedToday int64 `json:"used_today"`
	// Editable is false on the hosted service, where the plan sets it.
	Editable bool `json:"editable"`
	// PausedAt is set while sending is paused, for PausedReason
	// (bounce_rate, complaint_rate or operator).
	PausedAt     *time.Time `json:"paused_at"`
	PausedReason string     `json:"paused_reason,omitempty"`
	// NewUserLimit is each user's daily limit while the workspace is new,
	// until NewUntil.
	NewUserLimit *int       `json:"new_user_limit"`
	NewUntil     *time.Time `json:"new_until,omitempty"`
}

// Settings returns the sending limit and today's use.
func (s *Service) Settings(ctx context.Context, id *auth.Identity) (SendingSettings, error) {
	out := SendingSettings{Editable: !s.multiTenant}
	if s.defaultDailyLimit > 0 {
		out.DefaultLimit = ptr(s.defaultDailyLimit)
	}
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		t, err := q.GetTenant(ctx, id.TenantID)
		if err != nil {
			return err
		}
		if t.DailySendLimit != nil {
			out.DailyLimit = ptr(int(*t.DailySendLimit))
		}
		out.PausedAt, out.PausedReason = t.SendingPausedAt, t.SendingPausedReason
		if until := t.CreatedAt.Add(s.abuse.NewFor); s.abuse.NewDailyPerUser > 0 && s.now().Before(until) {
			out.NewUserLimit, out.NewUntil = ptr(s.abuse.NewDailyPerUser), &until
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	switch {
	case out.DailyLimit != nil:
		out.Effective = out.DailyLimit
	case out.DefaultLimit != nil:
		out.Effective = out.DefaultLimit
	}
	err = s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		out.UsedToday, err = q.RecipientsSentToday(ctx)
		return err
	})
	return out, err
}

// SettingsInput changes the daily limit; null returns to the default.
// Resume turns paused sending back on.
type SettingsInput struct {
	DailyLimit *int `json:"daily_limit"`
	Resume     bool `json:"resume,omitempty"`
}

// UpdateSettings changes the workspace's daily limit.
func (s *Service) UpdateSettings(ctx context.Context, id *auth.Identity, in SettingsInput, m auth.Meta) (SendingSettings, error) {
	if s.multiTenant {
		return SendingSettings{}, apperr.New(http.StatusForbidden, "limit_set_by_plan", "On the hosted service the daily limit comes with the plan.")
	}
	var limit *int32
	if in.DailyLimit != nil {
		if *in.DailyLimit < 1 || *in.DailyLimit > 1_000_000 {
			return SendingSettings{}, apperr.Invalid("invalid_limit", "Enter a daily limit between 1 and 1,000,000, or leave it empty for no workspace limit.")
		}
		limit = ptr(int32(*in.DailyLimit))
	}
	resumed := int64(0)
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		if in.Resume {
			var err error
			if resumed, err = q.ResumeSending(ctx, id.TenantID); err != nil {
				return err
			}
		}
		return q.SetDailySendLimit(ctx, dbgen.SetDailySendLimitParams{ID: id.TenantID, DailySendLimit: limit})
	})
	if err != nil {
		return SendingSettings{}, err
	}
	err = s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		if resumed > 0 {
			if err := audit.Record(ctx, q, audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.SendingResumed, IP: m.IP}); err != nil {
				return err
			}
		}
		detail := map[string]any{"daily_limit": in.DailyLimit}
		return audit.Record(ctx, q, audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.SendingLimit, Detail: detail, IP: m.IP})
	})
	if err != nil {
		return SendingSettings{}, err
	}
	return s.Settings(ctx, id)
}

// RecipientStatus is where one recipient's copy of a sent message stands.
type RecipientStatus struct {
	Address string `json:"address"`
	// Status is queued, sending, sent (handed to the relay), delivered,
	// deferred, bounced_soft, bounced_hard, complaint or failed.
	Status string     `json:"status"`
	Detail string     `json:"detail,omitempty"`
	At     *time.Time `json:"at,omitempty"`
}

// Delivery is the sending status of a message in a Sent folder.
type Delivery struct {
	JobID      uuid.UUID         `json:"job_id"`
	Status     string            `json:"status"`
	Attempts   int32             `json:"attempts"`
	LastError  string            `json:"last_error,omitempty"`
	NextTry    *time.Time        `json:"next_attempt_at,omitempty"`
	SentAt     *time.Time        `json:"sent_at,omitempty"`
	Recipients []RecipientStatus `json:"recipients"`
}

// DeliveryStatus returns the sending status of a message the user can
// read. Messages that were not sent from Mailsail have none.
func (s *Service) DeliveryStatus(ctx context.Context, id *auth.Identity, messageID uuid.UUID) ([]Delivery, error) {
	out := []Delivery{}
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		msg, err := q.GetMessage(ctx, messageID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.New(http.StatusNotFound, "not_found", "No such message.")
		}
		if err != nil {
			return err
		}
		if _, err := q.MailboxPermission(ctx, dbgen.MailboxPermissionParams{MailboxID: msg.MailboxID, UserID: id.UserID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return apperr.New(http.StatusNotFound, "not_found", "No such message.")
			}
			return err
		}
		jobs, err := q.OutboundJobsForMessage(ctx, &messageID)
		if err != nil {
			return err
		}
		for _, j := range jobs {
			d := Delivery{JobID: j.ID, Status: j.Status, Attempts: j.Attempts, LastError: j.LastError, NextTry: j.NextAttemptAt, SentAt: j.SentAt}
			evs, err := q.DeliveryEventsForJob(ctx, j.ID)
			if err != nil {
				return err
			}
			latest := map[string]dbgen.DeliveryEvent{}
			for _, e := range evs {
				latest[e.Recipient] = e // ordered by time: the last one wins
			}
			for _, r := range j.Recipients {
				rs := RecipientStatus{Address: r, Status: j.Status}
				if e, ok := latest[strings.ToLower(r)]; ok {
					at := e.OccurredAt
					rs.Status, rs.Detail, rs.At = e.Type, e.Detail, &at
				}
				d.Recipients = append(d.Recipients, rs)
			}
			out = append(out, d)
		}
		return nil
	})
	return out, err
}
