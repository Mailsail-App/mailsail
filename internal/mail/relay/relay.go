// Package relay connects third-party mail relays (Amazon SES, Resend) to a
// workspace. In this milestone it covers receiving: the relay accepts mail
// for the workspace's domains and posts it to a signed webhook, which hands
// it to the same pipeline as direct SMTP. Relay credentials are stored
// encrypted.
package relay

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/inbound"
	"github.com/mailsail-app/mailsail/internal/secretbox"
)

// Provider kinds that can receive.
const (
	KindSES    = "ses"
	KindResend = "resend"
)

const sealPurpose = "sender_provider.config"

// Config is a provider's settings, stored encrypted.
type Config struct {
	// SES: the SNS topic the receipt rule publishes to.
	TopicARN string `json:"topic_arn,omitempty"`
	// Resend: API key (to download received messages) and the webhook's
	// signing secret.
	APIKey        string `json:"api_key,omitempty"`
	WebhookSecret string `json:"webhook_secret,omitempty"`
}

// View is a provider as the API shows it. Secrets are never returned.
type View struct {
	ID         uuid.UUID `json:"id"`
	Kind       string    `json:"kind"`
	Name       string    `json:"name"`
	Inbound    bool      `json:"inbound"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
	WebhookURL string    `json:"webhook_url"`
	// TopicARN is shown for SES; APIKeyHint is the key's last characters.
	TopicARN   string `json:"topic_arn,omitempty"`
	APIKeyHint string `json:"api_key_hint,omitempty"`
}

// Service manages providers and handles their webhooks.
type Service struct {
	store     *db.Store
	box       *secretbox.Box
	inbound   *inbound.Service
	metrics   *inbound.Metrics
	logger    *slog.Logger
	publicURL *url.URL
	limiter   *auth.Limiter
	client    *http.Client
	now       func() time.Time

	// resendAPI is the Resend API base URL (overridden in tests).
	resendAPI string
	// certHost decides which hosts SNS signing certificates and
	// subscription URLs may come from (overridden in tests).
	certHost *regexp.Regexp
	// allowHTTPDownload permits plain-HTTP raw downloads (tests only).
	allowHTTPDownload bool

	certMu sync.Mutex
	certs  map[string]cachedCert
}

// New creates the service.
func New(store *db.Store, box *secretbox.Box, in *inbound.Service, metrics *inbound.Metrics, publicURL *url.URL, logger *slog.Logger) *Service {
	return &Service{
		store: store, box: box, inbound: in, metrics: metrics, logger: logger, publicURL: publicURL,
		limiter:   auth.NewLimiter(600, time.Minute),
		client:    &http.Client{Timeout: 30 * time.Second},
		now:       time.Now,
		resendAPI: "https://api.resend.com",
		certHost:  regexp.MustCompile(`^sns\.[a-z0-9-]+\.amazonaws\.com(\.cn)?$`),
		certs:     map[string]cachedCert{},
	}
}

// WebhookURL is where the provider must post.
func (s *Service) WebhookURL(kind string, id uuid.UUID) string {
	return strings.TrimSuffix(s.publicURL.String(), "/") + "/hooks/provider/" + kind + "/" + id.String()
}

func (s *Service) view(p dbgen.SenderProvider) View {
	v := View{ID: p.ID, Kind: p.Kind, Name: p.Name, Inbound: p.Inbound, Status: p.Status, CreatedAt: p.CreatedAt,
		WebhookURL: s.WebhookURL(p.Kind, p.ID)}
	if cfg, err := s.open(p); err == nil {
		v.TopicARN = cfg.TopicARN
		if k := cfg.APIKey; len(k) > 4 {
			v.APIKeyHint = "…" + k[len(k)-4:]
		}
	}
	return v
}

func (s *Service) open(p dbgen.SenderProvider) (Config, error) {
	var cfg Config
	plain, err := s.box.Open(p.ConfigEnc, sealPurpose)
	if err != nil {
		return cfg, err
	}
	return cfg, json.Unmarshal(plain, &cfg)
}

// List returns the workspace's relays.
func (s *Service) List(ctx context.Context, id *auth.Identity) ([]View, error) {
	out := []View{}
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		ps, err := q.ListProviders(ctx)
		for _, p := range ps {
			out = append(out, s.view(p))
		}
		return err
	})
	return out, err
}

// CreateInput describes a new relay.
type CreateInput struct {
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	TopicARN      string `json:"topic_arn"`
	APIKey        string `json:"api_key"`
	WebhookSecret string `json:"webhook_secret"`
}

var topicARN = regexp.MustCompile(`^arn:aws(-[a-z]+)*:sns:[a-z0-9-]+:\d{12}:[A-Za-z0-9_-]{1,256}(\.fifo)?$`)

// Create adds a relay that receives mail for the workspace.
func (s *Service) Create(ctx context.Context, id *auth.Identity, in CreateInput, m auth.Meta) (View, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		return View{}, apperr.Invalid("invalid_name", "Give the relay a name of up to 100 characters.")
	}
	var cfg Config
	switch in.Kind {
	case KindSES:
		cfg.TopicARN = strings.TrimSpace(in.TopicARN)
		if !topicARN.MatchString(cfg.TopicARN) {
			return View{}, apperr.Invalid("invalid_topic_arn", "Enter the SNS topic ARN, such as arn:aws:sns:us-east-1:123456789012:mailsail-inbound.")
		}
	case KindResend:
		cfg.APIKey, cfg.WebhookSecret = strings.TrimSpace(in.APIKey), strings.TrimSpace(in.WebhookSecret)
		if !strings.HasPrefix(cfg.APIKey, "re_") {
			return View{}, apperr.Invalid("invalid_api_key", "Enter a Resend API key (it starts with re_).")
		}
		if _, err := svixKey(cfg.WebhookSecret); err != nil {
			return View{}, apperr.Invalid("invalid_webhook_secret", "Enter the webhook signing secret (it starts with whsec_).")
		}
	default:
		return View{}, apperr.Invalid("invalid_kind", "Choose Amazon SES or Resend.")
	}
	plain, err := json.Marshal(cfg)
	if err != nil {
		return View{}, err
	}
	sealed, err := s.box.Seal(plain, sealPurpose)
	if err != nil {
		return View{}, err
	}
	var out View
	err = s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		p, err := q.CreateProvider(ctx, dbgen.CreateProviderParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: id.TenantID, Kind: in.Kind, Name: in.Name, ConfigEnc: sealed, Inbound: true,
		})
		if err != nil {
			return err
		}
		out = s.view(p)
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.RelayCreate,
			Target: p.Name, Detail: map[string]any{"kind": p.Kind}, IP: m.IP,
		})
	})
	return out, err
}

// Delete removes a relay. Its webhook stops working at once.
func (s *Service) Delete(ctx context.Context, id *auth.Identity, providerID uuid.UUID, m auth.Meta) error {
	return s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		p, err := q.GetProvider(ctx, providerID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.New(http.StatusNotFound, "not_found", "No such relay.")
		}
		if err != nil {
			return err
		}
		if _, err := q.DeleteProvider(ctx, providerID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.RelayDelete,
			Target: p.Name, Detail: map[string]any{"kind": p.Kind}, IP: m.IP,
		})
	})
}
