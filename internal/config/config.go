// Package config loads and validates Mailsail's configuration.
//
// Settings come from environment variables and, optionally, a single YAML
// file. Environment variables win over the file; the file wins over defaults.
// Validation runs at startup and reports every problem at once, naming the
// environment variable and YAML key of each missing or invalid setting.
package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/mail"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// MasterKeySize is the length in bytes of the AES-256-GCM master key.
const MasterKeySize = 32

// Storage kinds.
const (
	StorageLocal = "local"
	StorageS3    = "s3"
)

// Config is the validated runtime configuration.
// SystemMail is the sender for Mailsail's own messages.
type SystemMail struct {
	// From is the From address, such as "Mailsail <no-reply@mailsail.app>",
	// on a domain verified in the Resend account.
	From *mail.Address
	// ResendKey is the Resend API key; a sending-only key is enough.
	ResendKey string
}

// Enabled reports whether system mail has its own sender.
func (s SystemMail) Enabled() bool { return s.From != nil && s.ResendKey != "" }

// PlatformSES is the Amazon SES account a hosted server sends its
// workspaces' mail through.
type PlatformSES struct {
	Region          string
	AccessKeyID     string
	SecretAccessKey string
	// ConfigurationSet's bounce and complaint events go to EventsTopicARN.
	ConfigurationSet string
	EventsTopicARN   string
}

// Enabled reports whether a platform relay is set.
func (p PlatformSES) Enabled() bool { return p.Region != "" }

type Config struct {
	HTTPAddr string
	// PublicURL is the address users open in their browser. Passkeys and
	// the session cookie are bound to it.
	PublicURL *url.URL
	// MailHost is the hostname domains point their MX records at.
	MailHost string
	// ClientHost is the host mail apps connect to for IMAP and SMTP
	// submission, as announced by autoconfiguration and DNS SRV records;
	// it defaults to the SMTP hostname.
	ClientHost string
	// TrustedProxies are the reverse proxies whose X-Forwarded-For header
	// is believed when working out a client's IP address.
	TrustedProxies []netip.Prefix
	DatabaseURL    string
	// MasterKey encrypts secret columns (relay API keys, SMTP passwords, TOTP secrets).
	MasterKey   []byte
	AutoMigrate bool
	MultiTenant bool
	LogLevel    slog.Level
	LogFormat   string // "json" or "text"
	Storage     Storage
	SMTP        SMTP
	IMAP        IMAP
	Submission  Submission
	// SendDailyLimit is the default number of recipients a workspace may
	// send to per UTC day; 0 means no limit.
	SendDailyLimit int
	// SPFInclude is the name domains' SPF records include instead of the
	// relay's own (such as _spf.example.com, which includes the relay):
	// what workspaces publish then names neither the relay nor changes
	// with it.
	SPFInclude string
	// ForwardDailyLimit is how many copies a mailbox's rules may forward
	// per 24 hours; 0 turns forwarding off.
	ForwardDailyLimit int
	// ControlKey signs requests to the control-plane API (/control/v1),
	// which the hosted service's own systems use; nil turns the API off.
	ControlKey []byte
	// HostedDomain is the mail domain whose subdomains the control plane
	// gives new workspaces, such as mailsail.email; empty: none.
	HostedDomain string
	// BillingURL is the hosted service's billing page. When set, workspace
	// owners get a link to it, signed with ControlKey; empty: no billing.
	BillingURL string
	// BlockedWords may not be in a name a workspace is renamed to.
	BlockedWords []string
	// Cloudflare is an OAuth client with which admins whose DNS is on
	// Cloudflare add their domain's records in one step; empty ClientID:
	// not offered.
	Cloudflare CloudflareOAuth
	// SystemMail sends Mailsail's own messages (recovery and password reset
	// links) from one address through Resend, for every workspace. Empty:
	// they go through each workspace's own relay instead.
	SystemMail SystemMail
	// PlatformSES sends the mail of every workspace on a hosted server.
	PlatformSES PlatformSES
	// Abuse holds the limits that protect the relays' reputation.
	Abuse Abuse
	// PushRelays are the push relays devices may register with; previews
	// are only ever posted to these. Empty turns mobile push off.
	PushRelays []string
}

// Abuse limits for new workspaces and automatic pausing of sending. They
// apply by default on multi-tenant installs only.
type Abuse struct {
	// NewDailyPerUser is how many recipients each user of a new workspace
	// may send to per UTC day while it is new (see NewFor); 0: no limit.
	NewDailyPerUser int
	// NewFor is how long a workspace counts as new from its creation.
	NewFor time.Duration
	// AutoPause pauses a workspace's sending when its bounce or complaint
	// rate over the last week passes BounceRate or ComplaintRate, once it
	// has sent to at least MinSent recipients in that week.
	AutoPause     bool
	BounceRate    float64
	ComplaintRate float64
	MinSent       int
}

// DefaultPushRelay is the official push relay, which delivers to the
// official apps without the server holding any Apple or Google keys.
const DefaultPushRelay = "https://push.mailsail.app"

// SMTP configures the receiving SMTP server.
type SMTP struct {
	// Addr is the listen address; empty when receiving over SMTP is off.
	Addr string
	// Hostname is announced in the greeting and Received headers.
	Hostname string
	// TLSCertFile and TLSKeyFile enable STARTTLS when both are set.
	TLSCertFile string
	TLSKeyFile  string
	// HTTPSecret, when set, turns on POST /hooks/inbound: mail handed over
	// by HTTP (a Cloudflare Email Worker) where port 25 is out of reach.
	HTTPSecret string
}

// IMAP configures the IMAP server, where mail clients sign in with an
// app password.
type IMAP struct {
	// Addr is the plain listen address (STARTTLS when there is a
	// certificate), TLSAddr the implicit-TLS one (port 993); empty: off.
	Addr    string
	TLSAddr string
	// TLSCertFile and TLSKeyFile default to the SMTP ones; a renewed
	// certificate is picked up without a restart.
	TLSCertFile string
	TLSKeyFile  string
	// InsecureAuth allows signing in without TLS (behind a proxy that
	// terminates it, on a private network).
	InsecureAuth bool
	// MaxConnsPerUser limits each user's open connections.
	MaxConnsPerUser int
}

// Submission configures the SMTP server mail apps send through.
type Submission struct {
	// Addr is the STARTTLS listen address (port 587), TLSAddr the
	// implicit-TLS one (port 465); empty: off.
	Addr    string
	TLSAddr string
	// TLSCertFile and TLSKeyFile default to the IMAP ones (and so to the
	// SMTP ones).
	TLSCertFile string
	TLSKeyFile  string
	// InsecureAuth allows signing in without TLS, behind a TLS proxy.
	InsecureAuth bool
}

// Storage selects and configures the object storage backend.
type Storage struct {
	Kind      string // StorageLocal or StorageS3
	LocalPath string
	S3        S3
}

// S3 configures an S3-compatible backend (AWS S3, MinIO, Cloudflare R2).
type S3 struct {
	Endpoint        string // URL, e.g. https://s3.eu-central-1.amazonaws.com or http://minio:9000
	Region          string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	PathStyle       bool
	CreateBucket    bool
}

// file mirrors the YAML layout. Every leaf is a string so that the same
// parsing and error reporting applies to values from the file and from env.
type file struct {
	HTTP struct {
		Addr           string `yaml:"addr"`
		PublicURL      string `yaml:"public_url"`
		TrustedProxies string `yaml:"trusted_proxies"`
	} `yaml:"http"`
	Mail struct {
		Host       string `yaml:"host"`
		ClientHost string `yaml:"client_host"`
	} `yaml:"mail"`
	SMTP struct {
		Addr        string `yaml:"addr"`
		Hostname    string `yaml:"hostname"`
		TLSCertFile string `yaml:"tls_cert_file"`
		TLSKeyFile  string `yaml:"tls_key_file"`
		HTTPSecret  string `yaml:"http_secret"`
	} `yaml:"smtp"`
	IMAP struct {
		Addr            string `yaml:"addr"`
		TLSAddr         string `yaml:"tls_addr"`
		TLSCertFile     string `yaml:"tls_cert_file"`
		TLSKeyFile      string `yaml:"tls_key_file"`
		InsecureAuth    string `yaml:"insecure_auth"`
		MaxConnsPerUser string `yaml:"max_conns_per_user"`
	} `yaml:"imap"`
	Submission struct {
		Addr         string `yaml:"addr"`
		TLSAddr      string `yaml:"tls_addr"`
		TLSCertFile  string `yaml:"tls_cert_file"`
		TLSKeyFile   string `yaml:"tls_key_file"`
		InsecureAuth string `yaml:"insecure_auth"`
	} `yaml:"submission"`
	Send struct {
		DailyLimit         string `yaml:"daily_limit"`
		ForwardDailyLimit  string `yaml:"forward_daily_limit"`
		SPFInclude         string `yaml:"spf_include"`
		NewDailyPerUser    string `yaml:"new_daily_per_user"`
		NewDays            string `yaml:"new_days"`
		AutoPause          string `yaml:"auto_pause"`
		PauseBounceRate    string `yaml:"pause_bounce_rate"`
		PauseComplaintRate string `yaml:"pause_complaint_rate"`
		PauseMinRecipients string `yaml:"pause_min_recipients"`
	} `yaml:"send"`
	Push struct {
		Relays string `yaml:"relays"`
	} `yaml:"push"`
	Database struct {
		URL string `yaml:"url"`
	} `yaml:"database"`
	MasterKey     string `yaml:"master_key"`
	MasterKeyFile string `yaml:"master_key_file"`
	AutoMigrate   string `yaml:"auto_migrate"`
	MultiTenant   string `yaml:"multi_tenant"`
	SystemMail    struct {
		From          string `yaml:"from"`
		ResendKey     string `yaml:"resend_key"`
		ResendKeyFile string `yaml:"resend_key_file"`
	} `yaml:"system_mail"`
	PlatformSES struct {
		Region              string `yaml:"region"`
		AccessKeyID         string `yaml:"access_key_id"`
		SecretAccessKey     string `yaml:"secret_access_key"`
		SecretAccessKeyFile string `yaml:"secret_access_key_file"`
		ConfigurationSet    string `yaml:"configuration_set"`
		EventsTopicARN      string `yaml:"events_topic_arn"`
	} `yaml:"platform_ses"`
	Control struct {
		Key          string `yaml:"key"`
		KeyFile      string `yaml:"key_file"`
		HostedDomain string `yaml:"hosted_domain"`
		BillingURL   string `yaml:"billing_url"`
		BlockedWords string `yaml:"blocked_words"`
	} `yaml:"control"`
	Cloudflare struct {
		ClientID         string `yaml:"client_id"`
		ClientSecret     string `yaml:"client_secret"`
		ClientSecretFile string `yaml:"client_secret_file"`
		Scopes           string `yaml:"scopes"`
		AuthURL          string `yaml:"auth_url"`
		TokenURL         string `yaml:"token_url"`
	} `yaml:"cloudflare"`
	Log struct {
		Level  string `yaml:"level"`
		Format string `yaml:"format"`
	} `yaml:"log"`
	Storage struct {
		Kind  string `yaml:"kind"`
		Local struct {
			Path string `yaml:"path"`
		} `yaml:"local"`
		S3 struct {
			Endpoint        string `yaml:"endpoint"`
			Region          string `yaml:"region"`
			Bucket          string `yaml:"bucket"`
			AccessKeyID     string `yaml:"access_key_id"`
			SecretAccessKey string `yaml:"secret_access_key"`
			PathStyle       string `yaml:"path_style"`
			CreateBucket    string `yaml:"create_bucket"`
		} `yaml:"s3"`
	} `yaml:"storage"`
}

// EnvConfigFile names the environment variable that points at the YAML file.
const EnvConfigFile = "MAILSAIL_CONFIG"

// Load reads configuration from getenv and from the YAML file at path. An
// empty path falls back to $MAILSAIL_CONFIG; if that is empty too, only the
// environment is used.
func Load(getenv func(string) string, path string) (*Config, error) {
	if path == "" {
		path = getenv(EnvConfigFile)
	}
	var f file
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read config file: %w", err)
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("parse config file %s: %w", path, err)
		}
	}

	l := &loader{getenv: getenv}
	cfg := &Config{
		HTTPAddr:    l.str("MAILSAIL_HTTP_ADDR", "http.addr", f.HTTP.Addr, ":8080"),
		DatabaseURL: l.required("MAILSAIL_DATABASE_URL", "database.url", f.Database.URL),
		AutoMigrate: l.boolean("MAILSAIL_AUTO_MIGRATE", "auto_migrate", f.AutoMigrate, true),
		MultiTenant: l.boolean("MAILSAIL_MULTI_TENANT", "multi_tenant", f.MultiTenant, false),
		LogFormat:   l.oneOf("MAILSAIL_LOG_FORMAT", "log.format", f.Log.Format, "json", "json", "text"),
	}

	level := l.str("MAILSAIL_LOG_LEVEL", "log.level", f.Log.Level, "info")
	if err := cfg.LogLevel.UnmarshalText([]byte(level)); err != nil {
		l.fail("MAILSAIL_LOG_LEVEL", "log.level", "must be one of debug, info, warn, error")
	}

	if cfg.DatabaseURL != "" {
		if u, err := url.Parse(cfg.DatabaseURL); err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
			// Never echo the value: it contains the database password.
			l.fail("MAILSAIL_DATABASE_URL", "database.url", "must be a postgres:// URL")
		}
	}

	cfg.MasterKey = l.masterKey(f)

	public := l.str("MAILSAIL_PUBLIC_URL", "http.public_url", f.HTTP.PublicURL, "http://localhost:8080")
	if u, err := url.Parse(public); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || strings.Trim(u.Path, "/") != "" {
		l.fail("MAILSAIL_PUBLIC_URL", "http.public_url", "must be an http:// or https:// URL without a path, e.g. https://mail.example.com")
	} else {
		u.Path = ""
		cfg.PublicURL = u
		cfg.MailHost = strings.ToLower(l.str("MAILSAIL_MAIL_HOST", "mail.host", f.Mail.Host, u.Hostname()))
	}
	for _, part := range strings.Split(l.lookup("MAILSAIL_TRUSTED_PROXIES", f.HTTP.TrustedProxies), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(part)
		if err != nil {
			addr, aerr := netip.ParseAddr(part)
			if aerr != nil {
				l.fail("MAILSAIL_TRUSTED_PROXIES", "http.trusted_proxies", "must be a comma-separated list of IP addresses or CIDR ranges")
				break
			}
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		cfg.TrustedProxies = append(cfg.TrustedProxies, prefix)
	}

	cfg.SMTP.Addr = l.str("MAILSAIL_SMTP_ADDR", "smtp.addr", f.SMTP.Addr, ":2525")
	switch strings.ToLower(cfg.SMTP.Addr) {
	case "off", "none", "disabled", "false":
		cfg.SMTP.Addr = ""
	default:
		if _, _, err := net.SplitHostPort(cfg.SMTP.Addr); err != nil {
			l.fail("MAILSAIL_SMTP_ADDR", "smtp.addr", "must be host:port, :port or off")
		}
	}
	cfg.SMTP.Hostname = strings.ToLower(l.str("MAILSAIL_SMTP_HOSTNAME", "smtp.hostname", f.SMTP.Hostname, cfg.MailHost))
	cfg.SMTP.TLSCertFile = l.str("MAILSAIL_SMTP_TLS_CERT_FILE", "smtp.tls_cert_file", f.SMTP.TLSCertFile, "")
	cfg.SMTP.TLSKeyFile = l.str("MAILSAIL_SMTP_TLS_KEY_FILE", "smtp.tls_key_file", f.SMTP.TLSKeyFile, "")
	cfg.SMTP.HTTPSecret = l.str("MAILSAIL_INBOUND_HTTP_SECRET", "smtp.http_secret", f.SMTP.HTTPSecret, "")
	if s := cfg.SMTP.HTTPSecret; s != "" && len(s) < 32 {
		l.fail("MAILSAIL_INBOUND_HTTP_SECRET", "smtp.http_secret", "must be at least 32 characters (try: openssl rand -hex 32)")
	}
	if v := l.str("MAILSAIL_SEND_DAILY_LIMIT", "send.daily_limit", f.Send.DailyLimit, ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			l.fail("MAILSAIL_SEND_DAILY_LIMIT", "send.daily_limit", "must be a whole number of recipients per day (0 for no limit)")
		}
		cfg.SendDailyLimit = n
	}
	cfg.SPFInclude = strings.ToLower(strings.TrimSpace(l.str("MAILSAIL_SEND_SPF_INCLUDE", "send.spf_include", f.Send.SPFInclude, "")))
	if v := cfg.SPFInclude; v != "" && (!strings.Contains(v, ".") || strings.ContainsAny(v, " /:@;")) {
		l.fail("MAILSAIL_SEND_SPF_INCLUDE", "send.spf_include", "must be a domain name, such as _spf.example.com")
	}
	cfg.ForwardDailyLimit = 100
	if v := l.str("MAILSAIL_FORWARD_DAILY_LIMIT", "send.forward_daily_limit", f.Send.ForwardDailyLimit, ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			l.fail("MAILSAIL_FORWARD_DAILY_LIMIT", "send.forward_daily_limit", "must be a whole number of messages per day (0 turns forwarding off)")
		}
		cfg.ForwardDailyLimit = n
	}
	cfg.Abuse = l.abuse(f, cfg.MultiTenant)
	cfg.ControlKey = l.controlKey(f)
	if v := strings.ToLower(strings.TrimSpace(l.str("MAILSAIL_HOSTED_DOMAIN", "control.hosted_domain", f.Control.HostedDomain, ""))); v != "" {
		if !strings.Contains(v, ".") || strings.ContainsAny(v, " /:@") {
			l.fail("MAILSAIL_HOSTED_DOMAIN", "control.hosted_domain", "must be a domain name, such as mailsail.email")
		}
		cfg.HostedDomain = v
	}
	if v := strings.TrimSpace(l.str("MAILSAIL_BILLING_URL", "control.billing_url", f.Control.BillingURL, "")); v != "" {
		u, err := url.Parse(v)
		switch {
		case err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "":
			l.fail("MAILSAIL_BILLING_URL", "control.billing_url", "must be an http(s) address without a query, such as https://mailsail.app/billing")
		case cfg.ControlKey == nil:
			l.fail("MAILSAIL_BILLING_URL", "control.billing_url", "needs MAILSAIL_CONTROL_KEY, which signs the links")
		default:
			cfg.BillingURL = v
		}
	}
	for _, w := range strings.Split(l.str("MAILSAIL_BLOCKED_WORKSPACE_WORDS", "control.blocked_words", f.Control.BlockedWords, ""), ",") {
		if w = strings.TrimSpace(w); w != "" {
			cfg.BlockedWords = append(cfg.BlockedWords, w)
		}
	}
	l.systemMail(f, cfg)
	l.platformSES(f, cfg)
	l.cloudflare(f, cfg)
	switch v := strings.TrimSpace(l.str("MAILSAIL_PUSH_RELAYS", "push.relays", f.Push.Relays, DefaultPushRelay)); strings.ToLower(v) {
	case "off", "none", "disabled", "false", "":
	default:
		for _, r := range strings.Split(v, ",") {
			r = strings.TrimRight(strings.TrimSpace(r), "/")
			u, err := url.Parse(r)
			if err != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname()))) || u.RawQuery != "" {
				l.fail("MAILSAIL_PUSH_RELAYS", "push.relays", "must be a comma-separated list of https:// addresses, or off")
				break
			}
			cfg.PushRelays = append(cfg.PushRelays, r)
		}
	}
	if (cfg.SMTP.TLSCertFile == "") != (cfg.SMTP.TLSKeyFile == "") {
		l.fail("MAILSAIL_SMTP_TLS_CERT_FILE", "smtp.tls_cert_file", "set both the certificate and the key file, or neither")
	}
	l.imap(f, cfg)
	l.submission(f, cfg)
	cfg.ClientHost = strings.ToLower(l.str("MAILSAIL_CLIENT_HOST", "mail.client_host", f.Mail.ClientHost, cfg.SMTP.Hostname))

	cfg.Storage.Kind = l.oneOf("MAILSAIL_STORAGE_KIND", "storage.kind", f.Storage.Kind, StorageLocal, StorageLocal, StorageS3)
	switch cfg.Storage.Kind {
	case StorageLocal:
		cfg.Storage.LocalPath = l.required("MAILSAIL_STORAGE_LOCAL_PATH", "storage.local.path", f.Storage.Local.Path)
	case StorageS3:
		s3 := f.Storage.S3
		cfg.Storage.S3 = S3{
			Endpoint:        l.required("MAILSAIL_STORAGE_S3_ENDPOINT", "storage.s3.endpoint", s3.Endpoint),
			Region:          l.str("MAILSAIL_STORAGE_S3_REGION", "storage.s3.region", s3.Region, "us-east-1"),
			Bucket:          l.required("MAILSAIL_STORAGE_S3_BUCKET", "storage.s3.bucket", s3.Bucket),
			AccessKeyID:     l.required("MAILSAIL_STORAGE_S3_ACCESS_KEY_ID", "storage.s3.access_key_id", s3.AccessKeyID),
			SecretAccessKey: l.required("MAILSAIL_STORAGE_S3_SECRET_ACCESS_KEY", "storage.s3.secret_access_key", s3.SecretAccessKey),
			PathStyle:       l.boolean("MAILSAIL_STORAGE_S3_PATH_STYLE", "storage.s3.path_style", s3.PathStyle, false),
			CreateBucket:    l.boolean("MAILSAIL_STORAGE_S3_CREATE_BUCKET", "storage.s3.create_bucket", s3.CreateBucket, false),
		}
		if e := cfg.Storage.S3.Endpoint; e != "" {
			if u, err := url.Parse(e); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
				l.fail("MAILSAIL_STORAGE_S3_ENDPOINT", "storage.s3.endpoint", "must be an http:// or https:// URL")
			}
		}
	}

	if len(l.errs) > 0 {
		return nil, &ValidationError{Problems: l.errs}
	}
	return cfg, nil
}

// ValidationError lists every configuration problem found at startup.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	return "invalid configuration:\n  - " + strings.Join(e.Problems, "\n  - ")
}

type loader struct {
	getenv func(string) string
	errs   []string
}

// imap reads the IMAP server's settings.
// optionalAddr reads a listen address that is off when empty or "off".
func (l *loader) optionalAddr(env, key, val string) string {
	a := l.str(env, key, val, "")
	if strings.EqualFold(a, "off") {
		return ""
	}
	if a != "" {
		if _, _, err := net.SplitHostPort(a); err != nil {
			l.fail(env, key, "must be host:port, :port or off")
		}
	}
	return a
}

func (l *loader) imap(f file, cfg *Config) {
	addr := l.optionalAddr
	c := &cfg.IMAP
	c.Addr = addr("MAILSAIL_IMAP_ADDR", "imap.addr", f.IMAP.Addr)
	c.TLSAddr = addr("MAILSAIL_IMAP_TLS_ADDR", "imap.tls_addr", f.IMAP.TLSAddr)
	c.TLSCertFile = l.str("MAILSAIL_IMAP_TLS_CERT_FILE", "imap.tls_cert_file", f.IMAP.TLSCertFile, "")
	c.TLSKeyFile = l.str("MAILSAIL_IMAP_TLS_KEY_FILE", "imap.tls_key_file", f.IMAP.TLSKeyFile, "")
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		l.fail("MAILSAIL_IMAP_TLS_CERT_FILE", "imap.tls_cert_file", "set both the certificate and the key file, or neither")
	}
	if c.TLSCertFile == "" {
		c.TLSCertFile, c.TLSKeyFile = cfg.SMTP.TLSCertFile, cfg.SMTP.TLSKeyFile
	}
	c.InsecureAuth = l.boolean("MAILSAIL_IMAP_INSECURE_AUTH", "imap.insecure_auth", f.IMAP.InsecureAuth, false)
	c.MaxConnsPerUser = 20
	if v := l.str("MAILSAIL_IMAP_MAX_CONNS_PER_USER", "imap.max_conns_per_user", f.IMAP.MaxConnsPerUser, ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			l.fail("MAILSAIL_IMAP_MAX_CONNS_PER_USER", "imap.max_conns_per_user", "must be a positive number")
		}
		c.MaxConnsPerUser = n
	}
	if c.TLSAddr != "" && c.TLSCertFile == "" {
		l.fail("MAILSAIL_IMAP_TLS_ADDR", "imap.tls_addr", "needs a certificate (MAILSAIL_IMAP_TLS_CERT_FILE or MAILSAIL_SMTP_TLS_CERT_FILE)")
	}
	if c.Addr != "" && c.TLSCertFile == "" && !c.InsecureAuth {
		l.fail("MAILSAIL_IMAP_ADDR", "imap.addr", "needs a certificate for STARTTLS, or MAILSAIL_IMAP_INSECURE_AUTH=true behind a TLS proxy")
	}
}

// submission reads the settings of the SMTP server for mail apps.
func (l *loader) submission(f file, cfg *Config) {
	c := &cfg.Submission
	fs := f.Submission
	c.Addr = l.optionalAddr("MAILSAIL_SUBMISSION_ADDR", "submission.addr", fs.Addr)
	c.TLSAddr = l.optionalAddr("MAILSAIL_SUBMISSION_TLS_ADDR", "submission.tls_addr", fs.TLSAddr)
	c.TLSCertFile = l.str("MAILSAIL_SUBMISSION_TLS_CERT_FILE", "submission.tls_cert_file", fs.TLSCertFile, "")
	c.TLSKeyFile = l.str("MAILSAIL_SUBMISSION_TLS_KEY_FILE", "submission.tls_key_file", fs.TLSKeyFile, "")
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		l.fail("MAILSAIL_SUBMISSION_TLS_CERT_FILE", "submission.tls_cert_file", "set both the certificate and the key file, or neither")
	}
	if c.TLSCertFile == "" {
		c.TLSCertFile, c.TLSKeyFile = cfg.IMAP.TLSCertFile, cfg.IMAP.TLSKeyFile
	}
	c.InsecureAuth = l.boolean("MAILSAIL_SUBMISSION_INSECURE_AUTH", "submission.insecure_auth", fs.InsecureAuth, false)
	if c.TLSAddr != "" && c.TLSCertFile == "" {
		l.fail("MAILSAIL_SUBMISSION_TLS_ADDR", "submission.tls_addr", "needs a certificate (MAILSAIL_SUBMISSION_TLS_CERT_FILE, or the IMAP or SMTP one)")
	}
	if c.Addr != "" && c.TLSCertFile == "" && !c.InsecureAuth {
		l.fail("MAILSAIL_SUBMISSION_ADDR", "submission.addr", "needs a certificate for STARTTLS, or MAILSAIL_SUBMISSION_INSECURE_AUTH=true behind a TLS proxy")
	}
}

func (l *loader) fail(env, key, msg string) {
	l.errs = append(l.errs, fmt.Sprintf("%s (config file key %q): %s", env, key, msg))
}

func (l *loader) lookup(env, fileVal string) string {
	if v := strings.TrimSpace(l.getenv(env)); v != "" {
		return v
	}
	return strings.TrimSpace(fileVal)
}

func (l *loader) str(env, key, fileVal, def string) string {
	if v := l.lookup(env, fileVal); v != "" {
		return v
	}
	return def
}

func (l *loader) required(env, key, fileVal string) string {
	v := l.lookup(env, fileVal)
	if v == "" {
		l.fail(env, key, "is required but not set")
	}
	return v
}

func (l *loader) boolean(env, key, fileVal string, def bool) bool {
	v := l.lookup(env, fileVal)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		l.fail(env, key, "must be true or false")
		return def
	}
	return b
}

func (l *loader) oneOf(env, key, fileVal, def string, allowed ...string) string {
	v := strings.ToLower(l.str(env, key, fileVal, def))
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	l.fail(env, key, "must be one of "+strings.Join(allowed, ", "))
	return def
}

// masterKey resolves the key from MAILSAIL_MASTER_KEY or, failing that, from
// the file named by MAILSAIL_MASTER_KEY_FILE.
func (l *loader) masterKey(f file) []byte {
	const env, key = "MAILSAIL_MASTER_KEY", "master_key"
	encoded := l.lookup(env, f.MasterKey)
	if encoded == "" {
		path := l.lookup("MAILSAIL_MASTER_KEY_FILE", f.MasterKeyFile)
		if path == "" {
			l.fail(env, key, "is required but not set (alternatively set MAILSAIL_MASTER_KEY_FILE; generate a key with `mailsail admin genkey`)")
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			l.fail("MAILSAIL_MASTER_KEY_FILE", "master_key_file", "cannot be read: "+err.Error())
			return nil
		}
		encoded = strings.TrimSpace(string(data))
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) != MasterKeySize {
		// Never echo the value.
		l.fail(env, key, fmt.Sprintf("must be %d random bytes, base64-encoded (generate one with `mailsail admin genkey`)", MasterKeySize))
		return nil
	}
	return raw
}

// isLoopback allows plain http for a push relay on this machine (tests and
// development only).
func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

func (l *loader) abuse(f file, multiTenant bool) Abuse {
	a := Abuse{BounceRate: 0.05, ComplaintRate: 0.001, MinSent: 200, NewFor: 7 * 24 * time.Hour}
	if multiTenant {
		a.NewDailyPerUser = 50
	}
	whole := func(env, key, fileVal string, def int) int {
		v := l.str(env, key, fileVal, "")
		if v == "" {
			return def
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			l.fail(env, key, "must be a whole number (0 for none)")
		}
		return n
	}
	rate := func(env, key, fileVal string, def float64) float64 {
		v := l.str(env, key, fileVal, "")
		if v == "" {
			return def
		}
		r, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
		if strings.HasSuffix(v, "%") {
			r /= 100
		}
		if err != nil || r <= 0 || r >= 1 {
			l.fail(env, key, "must be a rate between 0 and 1, such as 0.05 or 5%")
		}
		return r
	}
	a.NewDailyPerUser = whole("MAILSAIL_SEND_NEW_DAILY_PER_USER", "send.new_daily_per_user", f.Send.NewDailyPerUser, a.NewDailyPerUser)
	a.NewFor = time.Duration(whole("MAILSAIL_SEND_NEW_DAYS", "send.new_days", f.Send.NewDays, 7)) * 24 * time.Hour
	a.AutoPause = l.boolean("MAILSAIL_SEND_AUTO_PAUSE", "send.auto_pause", f.Send.AutoPause, multiTenant)
	a.BounceRate = rate("MAILSAIL_SEND_PAUSE_BOUNCE_RATE", "send.pause_bounce_rate", f.Send.PauseBounceRate, a.BounceRate)
	a.ComplaintRate = rate("MAILSAIL_SEND_PAUSE_COMPLAINT_RATE", "send.pause_complaint_rate", f.Send.PauseComplaintRate, a.ComplaintRate)
	a.MinSent = whole("MAILSAIL_SEND_PAUSE_MIN_RECIPIENTS", "send.pause_min_recipients", f.Send.PauseMinRecipients, a.MinSent)
	return a
}

// ControlKeyMin is the shortest control-plane key accepted, in bytes.
const ControlKeyMin = 32

func (l *loader) controlKey(f file) []byte {
	const env, key = "MAILSAIL_CONTROL_KEY", "control.key"
	encoded := l.lookup(env, f.Control.Key)
	if encoded == "" {
		path := l.lookup("MAILSAIL_CONTROL_KEY_FILE", f.Control.KeyFile)
		if path == "" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			l.fail("MAILSAIL_CONTROL_KEY_FILE", "control.key_file", "cannot be read: "+err.Error())
			return nil
		}
		encoded = strings.TrimSpace(string(data))
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) < ControlKeyMin {
		l.fail(env, key, fmt.Sprintf("must be at least %d random bytes, base64-encoded (generate one with `mailsail admin genkey`)", ControlKeyMin))
		return nil
	}
	return raw
}

// CloudflareOAuth is a Cloudflare OAuth client (MAILSAIL_CLOUDFLARE_*).
type CloudflareOAuth struct {
	ClientID, ClientSecret, Scopes string
	// AuthURL and TokenURL override Cloudflare's endpoints; empty: the defaults.
	AuthURL, TokenURL string
}

// cloudflare reads the Cloudflare OAuth client: id and secret, or neither.
func (l *loader) cloudflare(f file, cfg *Config) {
	c := CloudflareOAuth{
		ClientID:     l.lookup("MAILSAIL_CLOUDFLARE_CLIENT_ID", f.Cloudflare.ClientID),
		ClientSecret: l.lookup("MAILSAIL_CLOUDFLARE_CLIENT_SECRET", f.Cloudflare.ClientSecret),
		Scopes:       l.lookup("MAILSAIL_CLOUDFLARE_SCOPES", f.Cloudflare.Scopes),
		AuthURL:      l.lookup("MAILSAIL_CLOUDFLARE_AUTH_URL", f.Cloudflare.AuthURL),
		TokenURL:     l.lookup("MAILSAIL_CLOUDFLARE_TOKEN_URL", f.Cloudflare.TokenURL),
	}
	if c.ClientSecret == "" {
		if path := l.lookup("MAILSAIL_CLOUDFLARE_CLIENT_SECRET_FILE", f.Cloudflare.ClientSecretFile); path != "" {
			data, err := os.ReadFile(path)
			if err != nil {
				l.fail("MAILSAIL_CLOUDFLARE_CLIENT_SECRET_FILE", "cloudflare.client_secret_file", "cannot be read: "+err.Error())
				return
			}
			c.ClientSecret = strings.TrimSpace(string(data))
		}
	}
	switch {
	case c.ClientID == "" && c.ClientSecret == "":
		return
	case c.ClientID == "" || c.ClientSecret == "":
		l.fail("MAILSAIL_CLOUDFLARE_CLIENT_ID", "cloudflare.client_id", "needs MAILSAIL_CLOUDFLARE_CLIENT_SECRET too: set both or neither")
		return
	}
	for _, u := range []struct{ env, key, v string }{{"MAILSAIL_CLOUDFLARE_AUTH_URL", "cloudflare.auth_url", c.AuthURL}, {"MAILSAIL_CLOUDFLARE_TOKEN_URL", "cloudflare.token_url", c.TokenURL}} {
		if p, err := url.Parse(u.v); u.v != "" && (err != nil || p.Scheme != "https" || p.Host == "") {
			l.fail(u.env, u.key, "must be an https address")
		}
	}
	cfg.Cloudflare = c
}

// platformSES reads the hosted service's own sending relay: region and
// access key together, or nothing.
func (l *loader) platformSES(f file, cfg *Config) {
	p := PlatformSES{
		Region:           l.lookup("MAILSAIL_PLATFORM_SES_REGION", f.PlatformSES.Region),
		AccessKeyID:      l.lookup("MAILSAIL_PLATFORM_SES_ACCESS_KEY_ID", f.PlatformSES.AccessKeyID),
		SecretAccessKey:  l.lookup("MAILSAIL_PLATFORM_SES_SECRET_ACCESS_KEY", f.PlatformSES.SecretAccessKey),
		ConfigurationSet: l.lookup("MAILSAIL_PLATFORM_SES_CONFIGURATION_SET", f.PlatformSES.ConfigurationSet),
		EventsTopicARN:   l.lookup("MAILSAIL_PLATFORM_SES_EVENTS_TOPIC_ARN", f.PlatformSES.EventsTopicARN),
	}
	if p.SecretAccessKey == "" {
		if path := l.lookup("MAILSAIL_PLATFORM_SES_SECRET_ACCESS_KEY_FILE", f.PlatformSES.SecretAccessKeyFile); path != "" {
			data, err := os.ReadFile(path)
			if err != nil {
				l.fail("MAILSAIL_PLATFORM_SES_SECRET_ACCESS_KEY_FILE", "platform_ses.secret_access_key_file", "cannot be read: "+err.Error())
				return
			}
			p.SecretAccessKey = strings.TrimSpace(string(data))
		}
	}
	if p == (PlatformSES{}) {
		return
	}
	switch {
	case !cfg.MultiTenant:
		l.fail("MAILSAIL_PLATFORM_SES_REGION", "platform_ses.region", "is for hosted servers (MAILSAIL_MULTI_TENANT=true); add your relay under Admin → Relays instead")
	case p.Region == "" || p.AccessKeyID == "" || p.SecretAccessKey == "":
		l.fail("MAILSAIL_PLATFORM_SES_REGION", "platform_ses.region", "needs MAILSAIL_PLATFORM_SES_REGION, MAILSAIL_PLATFORM_SES_ACCESS_KEY_ID and MAILSAIL_PLATFORM_SES_SECRET_ACCESS_KEY together")
	case (p.ConfigurationSet == "") != (p.EventsTopicARN == ""):
		l.fail("MAILSAIL_PLATFORM_SES_CONFIGURATION_SET", "platform_ses.configuration_set", "set both MAILSAIL_PLATFORM_SES_CONFIGURATION_SET and MAILSAIL_PLATFORM_SES_EVENTS_TOPIC_ARN, or neither")
	default:
		cfg.PlatformSES = p
	}
}

// systemMail reads the sender for Mailsail's own messages: both settings
// or neither.
func (l *loader) systemMail(f file, cfg *Config) {
	from := l.lookup("MAILSAIL_SYSTEM_MAIL_FROM", f.SystemMail.From)
	key := l.lookup("MAILSAIL_SYSTEM_MAIL_RESEND_KEY", f.SystemMail.ResendKey)
	if key == "" {
		if path := l.lookup("MAILSAIL_SYSTEM_MAIL_RESEND_KEY_FILE", f.SystemMail.ResendKeyFile); path != "" {
			data, err := os.ReadFile(path)
			if err != nil {
				l.fail("MAILSAIL_SYSTEM_MAIL_RESEND_KEY_FILE", "system_mail.resend_key_file", "cannot be read: "+err.Error())
				return
			}
			key = strings.TrimSpace(string(data))
		}
	}
	switch {
	case from == "" && key == "":
		return
	case from == "":
		l.fail("MAILSAIL_SYSTEM_MAIL_RESEND_KEY", "system_mail.resend_key", "needs MAILSAIL_SYSTEM_MAIL_FROM too, such as Mailsail <no-reply@example.com>")
		return
	case key == "":
		l.fail("MAILSAIL_SYSTEM_MAIL_FROM", "system_mail.from", "needs MAILSAIL_SYSTEM_MAIL_RESEND_KEY too")
		return
	}
	a, err := mail.ParseAddress(from)
	if err != nil {
		l.fail("MAILSAIL_SYSTEM_MAIL_FROM", "system_mail.from", "must be an address, such as Mailsail <no-reply@example.com>")
		return
	}
	a.Address = strings.ToLower(a.Address)
	cfg.SystemMail = SystemMail{From: a, ResendKey: key}
}
