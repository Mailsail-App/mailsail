// Package relay connects third-party mail relays (an SMTP server, Amazon
// SES, Resend, Postmark) to a workspace. A relay can receive mail for the
// workspace's domains, posting it to a signed webhook that feeds the same
// pipeline as direct SMTP, and it can send the workspace's mail and report
// bounces and complaints back through the same webhook. Relay credentials
// are stored encrypted.
package relay

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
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
	"github.com/mailsail-app/mailsail/internal/mail/outbound/provider"
	"github.com/mailsail-app/mailsail/internal/secretbox"
)

// Provider kinds.
const (
	KindSMTP     = provider.KindSMTP
	KindSES      = provider.KindSES
	KindResend   = provider.KindResend
	KindPostmark = provider.KindPostmark
)

const sealPurpose = "sender_provider.config"

// checkTimeout bounds the connection test when a relay is saved.
const checkTimeout = 20 * time.Second

// Config is a provider's settings, stored encrypted. Which fields are set
// depends on the kind and on whether the relay receives, sends or both.
type Config struct {
	// SES receiving: the SNS topic the receipt rule publishes to.
	TopicARN string `json:"topic_arn,omitempty"`
	// SES sending: API credentials, and optionally a configuration set
	// whose bounce and complaint events go to EventsTopicARN.
	Region           string `json:"region,omitempty"`
	AccessKeyID      string `json:"access_key_id,omitempty"`
	SecretAccessKey  string `json:"secret_access_key,omitempty"`
	ConfigurationSet string `json:"configuration_set,omitempty"`
	EventsTopicARN   string `json:"events_topic_arn,omitempty"`
	// Resend: API key (to send and to download received messages) and the
	// webhook's signing secret.
	APIKey        string `json:"api_key,omitempty"`
	WebhookSecret string `json:"webhook_secret,omitempty"`
	// Postmark: server token, optional account token, message stream, and
	// the password Mailsail made up for Postmark's webhook (basic auth).
	ServerToken   string `json:"server_token,omitempty"`
	AccountToken  string `json:"account_token,omitempty"`
	MessageStream string `json:"message_stream,omitempty"`
	HookPassword  string `json:"hook_password,omitempty"`
	// SMTP relay.
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	TLS      string `json:"tls,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

// View is a provider as the API shows it. Passwords, secret keys and
// tokens are never returned, only their last characters.
type View struct {
	ID        uuid.UUID `json:"id"`
	Kind      string    `json:"kind"`
	Name      string    `json:"name"`
	Inbound   bool      `json:"inbound"`
	Outbound  bool      `json:"outbound"`
	IsDefault bool      `json:"is_default"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	// WebhookURL is where the relay posts received mail and delivery
	// events. For Postmark it carries the basic-auth credentials Postmark
	// must send.
	WebhookURL string `json:"webhook_url,omitempty"`
	// Non-secret settings, shown so admins can tell relays apart.
	TopicARN         string `json:"topic_arn,omitempty"`
	EventsTopicARN   string `json:"events_topic_arn,omitempty"`
	Region           string `json:"region,omitempty"`
	AccessKeyID      string `json:"access_key_id,omitempty"`
	ConfigurationSet string `json:"configuration_set,omitempty"`
	MessageStream    string `json:"message_stream,omitempty"`
	Host             string `json:"host,omitempty"`
	Port             int    `json:"port,omitempty"`
	TLS              string `json:"tls,omitempty"`
	Username         string `json:"username,omitempty"`
	// APIKeyHint is the last characters of the API key or server token.
	APIKeyHint string `json:"api_key_hint,omitempty"`
}

// EventSink receives delivery events (bounces, complaints, deliveries)
// that relays report for sent mail.
type EventSink interface {
	RecordEvents(ctx context.Context, p dbgen.SenderProvider, events []DeliveryEvent) error
}

// DeliveryEvent is one relay report about one recipient of a sent message.
type DeliveryEvent struct {
	// ProviderMessageID is the relay's id for the message, as returned when
	// it was sent.
	ProviderMessageID string
	Recipient         string
	// Type is delivered, bounced_hard, bounced_soft, complaint or deferred.
	Type   string
	Detail string
	// ExternalID is the relay's id for the event, used to ignore repeats.
	ExternalID string
	At         time.Time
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
	events    EventSink
	helo      string
	// platform is the server's own sending relay (nil: none).
	platform *Config

	// resendAPI is the Resend API base URL (overridden in tests).
	resendAPI string
	// sendEndpoints overrides the sending APIs per kind (tests).
	sendEndpoints map[string]string
	// smtpTLS overrides the TLS settings for SMTP relays (tests).
	smtpTLS *tls.Config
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

		sendEndpoints: map[string]string{},
	}
}

// SetEventSink sets where delivery events go.
func (s *Service) SetEventSink(e EventSink) { s.events = e }

// SetHELO sets the name Mailsail greets SMTP relays with.
func (s *Service) SetHELO(name string) { s.helo = name }

// WebhookURL is where the provider must post.
func (s *Service) WebhookURL(kind string, id uuid.UUID) string {
	return s.hookURL(kind, id.String())
}

func (s *Service) hookURL(kind, id string) string {
	return strings.TrimSuffix(s.publicURL.String(), "/") + "/hooks/provider/" + kind + "/" + id
}

// postmarkHookUser is the basic-auth user name in Postmark webhook URLs.
const postmarkHookUser = "postmark"

func (s *Service) view(p dbgen.SenderProvider) View {
	v := View{ID: p.ID, Kind: p.Kind, Name: p.Name, Inbound: p.Inbound, Outbound: p.Outbound, IsDefault: p.IsDefault,
		Status: p.Status, CreatedAt: p.CreatedAt}
	if p.Platform {
		return v // the settings are the server's, not the workspace's
	}
	cfg, err := s.open(p)
	if err != nil {
		return v
	}
	hasHook := p.Inbound || cfg.EventsTopicARN != "" || cfg.WebhookSecret != "" || cfg.HookPassword != ""
	if hasHook {
		v.WebhookURL = s.WebhookURL(p.Kind, p.ID)
		if p.Kind == KindPostmark {
			u := *s.publicURL
			u.User = url.UserPassword(postmarkHookUser, cfg.HookPassword)
			u.Path = strings.TrimSuffix(u.Path, "/") + "/hooks/provider/postmark/" + p.ID.String()
			v.WebhookURL = u.String()
		}
	}
	v.TopicARN, v.EventsTopicARN = cfg.TopicARN, cfg.EventsTopicARN
	v.Region, v.AccessKeyID, v.ConfigurationSet = cfg.Region, cfg.AccessKeyID, cfg.ConfigurationSet
	v.MessageStream = cfg.MessageStream
	v.Host, v.Port, v.TLS, v.Username = cfg.Host, cfg.Port, cfg.TLS, cfg.Username
	key := cfg.APIKey
	if key == "" {
		key = cfg.ServerToken
	}
	if len(key) > 8 {
		v.APIKeyHint = "…" + key[len(key)-4:]
	}
	return v
}

func (s *Service) open(p dbgen.SenderProvider) (Config, error) {
	var cfg Config
	if p.Platform {
		if s.platform == nil {
			return cfg, errNoPlatform
		}
		return *s.platform, nil
	}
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

// CreateInput describes a new relay. Which fields are needed depends on
// the kind and on Receive / Send.
type CreateInput struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Receive bool   `json:"receive"`
	Send    bool   `json:"send"`

	TopicARN         string `json:"topic_arn"`
	EventsTopicARN   string `json:"events_topic_arn"`
	Region           string `json:"region"`
	AccessKeyID      string `json:"access_key_id"`
	SecretAccessKey  string `json:"secret_access_key"`
	ConfigurationSet string `json:"configuration_set"`

	APIKey        string `json:"api_key"`
	WebhookSecret string `json:"webhook_secret"`

	ServerToken   string `json:"server_token"`
	AccountToken  string `json:"account_token"`
	MessageStream string `json:"message_stream"`

	Host     string `json:"host"`
	Port     int    `json:"port"`
	TLS      string `json:"tls"`
	Username string `json:"username"`
	Password string `json:"password"`
}

var (
	topicARN  = regexp.MustCompile(`^arn:aws(-[a-z]+)*:sns:[a-z0-9-]+:\d{12}:[A-Za-z0-9_-]{1,256}(\.fifo)?$`)
	awsRegion = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-\d{1,2}$`)
	hostName  = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	setName   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// configFrom validates the input and returns the settings to store.
func configFrom(in *CreateInput) (Config, error) {
	trim := func(v *string) { *v = strings.TrimSpace(*v) }
	for _, v := range []*string{&in.Name, &in.TopicARN, &in.EventsTopicARN, &in.Region, &in.AccessKeyID, &in.SecretAccessKey,
		&in.ConfigurationSet, &in.APIKey, &in.WebhookSecret, &in.ServerToken, &in.AccountToken, &in.MessageStream,
		&in.Host, &in.TLS, &in.Username} {
		trim(v)
	}
	if in.Name == "" || len(in.Name) > 100 {
		return Config{}, apperr.Invalid("invalid_name", "Give the relay a name of up to 100 characters.")
	}
	switch in.Kind {
	case KindSES, KindResend:
	case KindSMTP, KindPostmark:
		if in.Receive {
			return Config{}, apperr.Invalid("receive_unsupported", "Mailsail can receive mail only through Amazon SES or Resend.")
		}
	default:
		return Config{}, apperr.Invalid("invalid_kind", "Choose SMTP, Amazon SES, Resend or Postmark.")
	}
	if !in.Receive && !in.Send {
		return Config{}, apperr.Invalid("invalid_direction", "Choose whether the relay receives mail, sends it, or both.")
	}

	var cfg Config
	switch in.Kind {
	case KindSES:
		if in.Receive {
			if !topicARN.MatchString(in.TopicARN) {
				return cfg, apperr.Invalid("invalid_topic_arn", "Enter the SNS topic ARN, such as arn:aws:sns:us-east-1:123456789012:mailsail-inbound.")
			}
			cfg.TopicARN = in.TopicARN
		}
		if in.Send {
			if !awsRegion.MatchString(in.Region) {
				return cfg, apperr.Invalid("invalid_region", "Enter the AWS region you send from, such as eu-west-1.")
			}
			if in.AccessKeyID == "" || in.SecretAccessKey == "" {
				return cfg, apperr.Invalid("invalid_access_key", "Enter the access key ID and secret access key of an IAM user allowed to send with SES.")
			}
			if in.ConfigurationSet != "" && !setName.MatchString(in.ConfigurationSet) {
				return cfg, apperr.Invalid("invalid_configuration_set", "The configuration set name can only contain letters, digits, - and _.")
			}
			if in.EventsTopicARN != "" && !topicARN.MatchString(in.EventsTopicARN) {
				return cfg, apperr.Invalid("invalid_topic_arn", "Enter the SNS topic ARN, such as arn:aws:sns:us-east-1:123456789012:mailsail-events.")
			}
			cfg.Region, cfg.AccessKeyID, cfg.SecretAccessKey = in.Region, in.AccessKeyID, in.SecretAccessKey
			cfg.ConfigurationSet, cfg.EventsTopicARN = in.ConfigurationSet, in.EventsTopicARN
		}
	case KindResend:
		if !strings.HasPrefix(in.APIKey, "re_") {
			return cfg, apperr.Invalid("invalid_api_key", "Enter a Resend API key (it starts with re_).")
		}
		cfg.APIKey = in.APIKey
		// Receiving needs the webhook secret; sending uses it for bounces.
		if in.Receive || in.WebhookSecret != "" {
			if _, err := svixKey(in.WebhookSecret); err != nil {
				return cfg, apperr.Invalid("invalid_webhook_secret", "Enter the webhook signing secret (it starts with whsec_).")
			}
			cfg.WebhookSecret = in.WebhookSecret
		}
	case KindPostmark:
		if in.ServerToken == "" {
			return cfg, apperr.Invalid("invalid_server_token", "Enter the server API token from your Postmark server's API Tokens page.")
		}
		if in.MessageStream != "" && !setName.MatchString(in.MessageStream) {
			return cfg, apperr.Invalid("invalid_message_stream", "The message stream ID can only contain letters, digits, - and _.")
		}
		cfg.ServerToken, cfg.AccountToken, cfg.MessageStream = in.ServerToken, in.AccountToken, in.MessageStream
		cfg.HookPassword = randomToken()
	case KindSMTP:
		if !hostName.MatchString(in.Host) {
			return cfg, apperr.Invalid("invalid_host", "Enter the relay's host name, such as smtp.example.com.")
		}
		if in.Port == 0 {
			in.Port = 587
		}
		if in.Port < 1 || in.Port > 65535 {
			return cfg, apperr.Invalid("invalid_port", "Enter a port between 1 and 65535 (usually 587 or 465).")
		}
		if in.TLS == "" {
			in.TLS = provider.TLSStartTLS
		}
		if in.TLS != provider.TLSStartTLS && in.TLS != provider.TLSImplicit && in.TLS != provider.TLSNone {
			return cfg, apperr.Invalid("invalid_tls", "Choose STARTTLS, TLS or none.")
		}
		if (in.Username == "") != (in.Password == "") {
			return cfg, apperr.Invalid("invalid_credentials_pair", "Enter both a user name and a password, or neither.")
		}
		cfg.Host, cfg.Port, cfg.TLS, cfg.Username, cfg.Password = strings.ToLower(in.Host), in.Port, in.TLS, in.Username, in.Password
	}
	return cfg, nil
}

func randomToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// sender builds the sending client for a relay's settings.
func (s *Service) sender(kind string, cfg Config) provider.Sender {
	ep := s.sendEndpoints[kind]
	switch kind {
	case KindSES:
		return provider.NewSES(provider.SESConfig{Region: cfg.Region, AccessKeyID: cfg.AccessKeyID, SecretAccessKey: cfg.SecretAccessKey, ConfigurationSet: cfg.ConfigurationSet}, ep, s.client)
	case KindResend:
		if ep == "" {
			ep = s.resendAPI
		}
		return provider.NewResend(provider.ResendConfig{APIKey: cfg.APIKey}, ep, s.client)
	case KindPostmark:
		return provider.NewPostmark(provider.PostmarkConfig{ServerToken: cfg.ServerToken, AccountToken: cfg.AccountToken, MessageStream: cfg.MessageStream}, ep, s.client)
	default:
		return provider.NewSMTPWithTLS(provider.SMTPConfig{Host: cfg.Host, Port: cfg.Port, TLS: cfg.TLS, Username: cfg.Username, Password: cfg.Password, HELO: s.helo}, s.smtpTLS)
	}
}

// Sender returns the client that sends through p.
func (s *Service) Sender(p dbgen.SenderProvider) (provider.Sender, error) {
	if !p.Outbound {
		return nil, errors.New("relay: provider does not send")
	}
	cfg, err := s.open(p)
	if err != nil {
		return nil, err
	}
	return s.sender(p.Kind, cfg), nil
}

// RelayDomain asks a sending relay what it knows of a domain: the records
// it wants and whether it has verified them. It returns nil when the relay
// keeps no such list (SMTP, SES) or cannot be asked (Postmark without an
// account token).
func (s *Service) RelayDomain(ctx context.Context, p dbgen.SenderProvider, name string) (*provider.DomainStatus, error) {
	snd, err := s.Sender(p)
	if err != nil {
		return nil, err
	}
	dc, ok := snd.(provider.DomainChecker)
	if !ok {
		return nil, nil
	}
	return dc.Domain(ctx, name)
}

// RegisterDomain registers a domain with a relay that sends only for
// registered domains but carries Mailsail's DKIM signature (SES), with the
// domain's own key. It returns nil for other relays.
func (s *Service) RegisterDomain(ctx context.Context, p dbgen.SenderProvider, name, selector string, pkcs8Key []byte) (*provider.DomainStatus, bool, error) {
	snd, err := s.Sender(p)
	if err != nil {
		return nil, false, err
	}
	dr, ok := snd.(provider.DomainRegistrar)
	if !ok {
		return nil, false, nil
	}
	return dr.RegisterDomain(ctx, name, selector, pkcs8Key)
}

// RemoveDomain removes a domain RegisterDomain added.
func (s *Service) RemoveDomain(ctx context.Context, p dbgen.SenderProvider, name string) error {
	snd, err := s.Sender(p)
	if err != nil {
		return err
	}
	if dr, ok := snd.(provider.DomainRegistrar); ok {
		return dr.RemoveDomain(ctx, name)
	}
	return nil
}

// Create adds a relay. Settings that let Mailsail talk to the relay (for
// sending, or Resend's API for receiving) are tried first; if the relay
// refuses them nothing is saved and its answer is returned.
func (s *Service) Create(ctx context.Context, id *auth.Identity, in CreateInput, m auth.Meta) (View, error) {
	cfg, err := configFrom(&in)
	if err != nil {
		return View{}, err
	}
	if in.Send || in.Kind == KindResend {
		cctx, cancel := context.WithTimeout(ctx, checkTimeout)
		err := s.sender(in.Kind, cfg).Check(cctx)
		cancel()
		if err != nil {
			s.logger.InfoContext(ctx, "relay check failed", "kind", in.Kind, "error", err)
			return View{}, apperr.Invalid("relay_check_failed", "The relay refused these settings: %s", provider.RelayMessage(err))
		}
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
			ID: uuid.Must(uuid.NewV7()), TenantID: id.TenantID, Kind: in.Kind, Name: in.Name, ConfigEnc: sealed,
			Inbound: in.Receive, Outbound: in.Send,
		})
		if err != nil {
			return err
		}
		// The first sending relay becomes the default.
		if p.Outbound {
			if _, err := q.DefaultSender(ctx); errors.Is(err, pgx.ErrNoRows) {
				if _, err := q.SetDefaultSender(ctx, p.ID); err != nil {
					return err
				}
				p.IsDefault = true
			} else if err != nil {
				return err
			}
		}
		out = s.view(p)
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.RelayCreate,
			Target: p.Name, Detail: map[string]any{"kind": p.Kind, "receive": p.Inbound, "send": p.Outbound}, IP: m.IP,
		})
	})
	return out, err
}

// SetDefault makes a sending relay the one the workspace sends through.
func (s *Service) SetDefault(ctx context.Context, id *auth.Identity, providerID uuid.UUID, m auth.Meta) (View, error) {
	var out View
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		p, err := q.GetProvider(ctx, providerID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.New(http.StatusNotFound, "not_found", "No such relay.")
		}
		if err != nil {
			return err
		}
		if !p.Outbound {
			return apperr.Invalid("relay_does_not_send", "This relay only receives mail; add one that sends.")
		}
		if err := q.ClearDefaultSender(ctx); err != nil {
			return err
		}
		if _, err := q.SetDefaultSender(ctx, p.ID); err != nil {
			return err
		}
		p.IsDefault = true
		out = s.view(p)
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.RelayDefault,
			Target: p.Name, Detail: map[string]any{"kind": p.Kind}, IP: m.IP,
		})
	})
	return out, err
}

// Delete removes a relay. Its webhook stops working at once; mail queued
// for it goes out through the default relay instead.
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
