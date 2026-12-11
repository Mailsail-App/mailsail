package outbound

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// Abuse limits protect the relays' reputation, mostly on the hosted
// service: a cap per user while a workspace is new, and pausing a
// workspace's sending when too much of its mail bounces or is reported.
type Abuse struct {
	// NewDailyPerUser caps each user's recipients per UTC day while the
	// workspace is younger than NewFor; 0 means no cap.
	NewDailyPerUser int
	NewFor          time.Duration
	// AutoPause pauses sending when, over ReputationWindow, the share of
	// recipients that bounced for good passes BounceRate or the share
	// that complained passes ComplaintRate, once at least MinSent
	// recipients were sent to in that window.
	AutoPause     bool
	BounceRate    float64
	ComplaintRate float64
	MinSent       int
}

// ReputationWindow is the period bounce and complaint rates cover.
const ReputationWindow = 7 * 24 * time.Hour

// ErrSendingPaused refuses mail while the workspace's sending is paused.
var ErrSendingPaused = apperr.New(http.StatusForbidden, "sending_paused",
	"Sending from this workspace is paused because too many recent messages bounced or were reported as spam. Mail still arrives; contact support to resume sending.")

// sendLimits are the limits in force for one workspace.
type sendLimits struct {
	daily   int // recipients per UTC day for the workspace; 0: none
	perUser int // recipients per UTC day for each user; 0: none
	newDays int
	paused  bool
}

func (s *Service) limits(ctx context.Context, tenantID uuid.UUID) (sendLimits, error) {
	var l sendLimits
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		t, err := q.GetTenant(ctx, tenantID)
		if err != nil {
			return err
		}
		l.daily = s.defaultDailyLimit
		if t.DailySendLimit != nil {
			l.daily = int(*t.DailySendLimit)
		}
		l.paused = t.SendingPausedAt != nil
		if s.abuse.NewDailyPerUser > 0 && s.now().Sub(t.CreatedAt) < s.abuse.NewFor {
			l.perUser = s.abuse.NewDailyPerUser
			l.newDays = int(s.abuse.NewFor.Hours()/24 + 0.5)
		}
		return nil
	})
	return l, err
}

// check is called inside the sending transaction, after LockTenantSending,
// for n more recipients; userID is nil for mail Mailsail sends by itself.
func (l sendLimits) check(ctx context.Context, q *dbgen.Queries, userID *uuid.UUID, n int) error {
	if l.paused {
		return ErrSendingPaused
	}
	if l.daily > 0 {
		used, err := q.RecipientsSentToday(ctx)
		if err != nil {
			return err
		}
		if used+int64(n) > int64(l.daily) {
			return apperr.New(http.StatusTooManyRequests, "daily_send_limit_reached",
				"This workspace has reached its limit of %d recipients a day (%d used). Try again tomorrow (UTC), or ask an admin to raise the limit.", l.daily, used)
		}
	}
	if l.perUser > 0 && userID != nil {
		used, err := q.RecipientsSentTodayByUser(ctx, userID)
		if err != nil {
			return err
		}
		if used+int64(n) > int64(l.perUser) {
			return apperr.New(http.StatusTooManyRequests, "new_workspace_limit",
				"During a workspace's first %d days, each person can send to %d recipients a day (%d used today). Try again tomorrow (UTC).", l.newDays, l.perUser, used)
		}
	}
	return nil
}

// countRefusal records a submission the limits refused.
func (s *Service) countRefusal(err error) {
	switch code := apperr.CodeOf(err); code {
	case "daily_send_limit_reached", "new_workspace_limit":
		s.m.Submitted.WithLabelValues("over_limit").Inc()
	case "sending_paused":
		s.m.Submitted.WithLabelValues("paused").Inc()
	}
}

// checkReputation pauses the workspace's sending when its bounce or
// complaint rate is too high, and raises the alert. Rates are measured
// over the last week, or since sending was last resumed if later.
func (s *Service) checkReputation(ctx context.Context, tenantID uuid.UUID) error {
	if !s.abuse.AutoPause {
		return nil
	}
	return s.store.System(ctx, func(q *dbgen.Queries) error {
		t, err := q.GetTenant(ctx, tenantID)
		if err != nil || t.SendingPausedAt != nil {
			return err
		}
		since := s.now().Add(-ReputationWindow)
		if t.SendingResumedAt != nil && t.SendingResumedAt.After(since) {
			since = *t.SendingResumedAt
		}
		rep, err := q.SendingReputation(ctx, dbgen.SendingReputationParams{TenantID: tenantID, Since: &since})
		if err != nil {
			return err
		}
		if rep.Sent == 0 || rep.Sent < int64(s.abuse.MinSent) {
			return nil
		}
		bounce, complaint := float64(rep.Bounced)/float64(rep.Sent), float64(rep.Complained)/float64(rep.Sent)
		reason := ""
		switch {
		case complaint > s.abuse.ComplaintRate:
			reason = "complaint_rate"
		case bounce > s.abuse.BounceRate:
			reason = "bounce_rate"
		default:
			return nil
		}
		n, err := q.PauseSending(ctx, dbgen.PauseSendingParams{ID: tenantID, Reason: reason})
		if err != nil || n == 0 {
			return err // already paused
		}
		s.m.Paused.WithLabelValues(reason).Inc()
		s.logger.ErrorContext(ctx, "ALERT: workspace sending paused", "tenant_id", tenantID, "reason", reason,
			"sent", rep.Sent, "bounce_rate", bounce, "complaint_rate", complaint)
		return audit.Record(ctx, q, audit.Entry{
			TenantID: tenantID, Action: audit.SendingPaused,
			Detail: map[string]any{"reason": reason, "sent": rep.Sent, "bounced": rep.Bounced, "complained": rep.Complained},
		})
	})
}
