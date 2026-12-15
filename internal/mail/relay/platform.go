package relay

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// PlatformHookID stands in for a relay's id in the webhook URL of the
// platform relay: /hooks/provider/ses/platform.
const PlatformHookID = "platform"

var errNoPlatform = errors.New("relay: this workspace sends through the server's own relay, but none is configured (MAILSAIL_PLATFORM_SES_REGION)")

// Platform is the Amazon SES account a hosted server sends its workspaces'
// mail through. Its settings stay with the server: workspaces only hold a
// reference to it and never see them.
type Platform struct {
	Region           string
	AccessKeyID      string
	SecretAccessKey  string
	ConfigurationSet string
	EventsTopicARN   string
}

// SetPlatform sets the server's own sending relay.
func (s *Service) SetPlatform(p Platform) error {
	cfg, err := configFrom(&CreateInput{Kind: KindSES, Name: "Platform", Send: true, Region: p.Region,
		AccessKeyID: p.AccessKeyID, SecretAccessKey: p.SecretAccessKey,
		ConfigurationSet: p.ConfigurationSet, EventsTopicARN: p.EventsTopicARN})
	if err != nil {
		return err
	}
	s.platform = &cfg
	return nil
}

// PlatformWebhookURL is where the platform relay reports bounces and
// complaints for every workspace.
func (s *Service) PlatformWebhookURL() string {
	return s.hookURL(KindSES, PlatformHookID)
}

// AttachPlatform gives hosted workspaces without it the platform relay: one
// workspace, or all of them when tenantID is uuid.Nil. It becomes the
// default of a workspace that has none. It returns how many got it, and
// does nothing without a platform relay.
func (s *Service) AttachPlatform(ctx context.Context, tenantID uuid.UUID) (int64, error) {
	if s.platform == nil {
		return 0, nil
	}
	in := dbgen.AttachPlatformRelayParams{Kind: KindSES}
	if tenantID != uuid.Nil {
		in.TenantID = &tenantID
	}
	var n int64
	err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		n, err = q.AttachPlatformRelay(ctx, in)
		return err
	})
	return n, err
}

// recordPlatformEvents passes on events about mail sent through the
// platform relay, as the relay of the workspace that sent each message.
func (s *Service) recordPlatformEvents(ctx context.Context, evs []DeliveryEvent) (int, string) {
	if len(evs) == 0 {
		return s.recordEvents(ctx, dbgen.SenderProvider{}, nil)
	}
	// One notification is about one message.
	msgID := evs[0].ProviderMessageID
	var p dbgen.SenderProvider
	err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		p, err = q.PlatformRelayOfMessage(ctx, &msgID)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		s.logger.DebugContext(ctx, "relay webhook: event for unknown message", "events", len(evs))
		return http.StatusOK, "ignored"
	}
	if err != nil {
		s.logger.ErrorContext(ctx, "relay webhook: find message", "error", err)
		return http.StatusServiceUnavailable, "error"
	}
	return s.recordEvents(ctx, p, evs)
}
