// Package ai is the mail assistant: a chat panel in the web client that
// answers with a model the workspace chose, using tools that read the
// user's mail and calendars as the user. The model can only read; replies
// and events it suggests are proposals the user confirms in the app.
package ai

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/aitools"
	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/netguard"
	"github.com/mailsail-app/mailsail/internal/secretbox"
)

// Service keeps the AI settings and runs the assistant.
type Service struct {
	store  *db.Store
	box    *secretbox.Box
	tools  *aitools.Toolbox
	logger *slog.Logger
	client *http.Client
	// multiTenant requires https base URLs on public addresses.
	multiTenant bool
	hosted      HostedProvider
	now         func() time.Time
}

// HostedProvider supplies a model for a workspace that has not set its
// own key: the seam where the hosted service can offer one. ok is false
// when it has none for the workspace.
type HostedProvider func(ctx context.Context, tenantID uuid.UUID) (cfg Config, ok bool, err error)

// New creates the service.
func New(store *db.Store, box *secretbox.Box, tools *aitools.Toolbox, logger *slog.Logger) *Service {
	s := &Service{store: store, box: box, tools: tools, logger: logger, now: time.Now}
	s.client = s.httpClient(false)
	return s
}

func (s *Service) httpClient(guard bool) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if guard {
		dialer = netguard.Dialer(10 * time.Second)
	}
	return &http.Client{Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment, DialContext: dialer.DialContext, TLSHandshakeTimeout: 10 * time.Second,
		// The first byte can take a while; the stream after it can run
		// for minutes.
		ResponseHeaderTimeout: 2 * time.Minute, IdleConnTimeout: 90 * time.Second, ForceAttemptHTTP2: true,
	}}
}

// SetMultiTenant makes base URLs https-only and refuses those that
// resolve to private addresses, as on the hosted service.
func (s *Service) SetMultiTenant() {
	s.multiTenant = true
	s.client = s.httpClient(true)
}

// SetHostedProvider sets where a workspace without its own key gets one.
func (s *Service) SetHostedProvider(p HostedProvider) { s.hosted = p }

// SetHTTPClient replaces the client that calls model providers. For tests.
func (s *Service) SetHTTPClient(c *http.Client) { s.client = c }

// SetClock replaces the time source (the day usage is counted on).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// Settings is a workspace's AI configuration, without the key.
type Settings struct {
	// Configured is true when the workspace has its own key.
	Configured bool   `json:"configured"`
	Provider   string `json:"provider,omitempty"`
	Model      string `json:"model,omitempty"`
	BaseURL    string `json:"base_url,omitempty"`
	// KeyHint is the key's last four characters.
	KeyHint   string     `json:"key_hint,omitempty"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	// Hosted is true when the service provides a model for the workspace
	// because it has no key of its own.
	Hosted bool `json:"hosted,omitempty"`
}

// SettingsInput changes the settings. An empty APIKey keeps the stored key
// (when the provider stays the same).
type SettingsInput struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	BaseURL  string `json:"base_url"`
	APIKey   string `json:"api_key"`
}

type settingsRow struct {
	provider, model, baseURL, hint string
	sealed                         []byte
	updatedAt                      time.Time
}

func loadSettings(ctx context.Context, tx pgx.Tx) (*settingsRow, error) {
	var r settingsRow
	err := tx.QueryRow(ctx, `SELECT provider, model, base_url, key_hint, api_key_sealed, updated_at FROM ai_settings`).
		Scan(&r.provider, &r.model, &r.baseURL, &r.hint, &r.sealed, &r.updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

func keyPurpose(tenantID uuid.UUID) string { return "ai-key:" + tenantID.String() }

// Settings returns the workspace's settings.
func (s *Service) Settings(ctx context.Context, id *auth.Identity) (Settings, error) {
	var out Settings
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		r, err := loadSettings(ctx, tx)
		if err != nil || r == nil {
			return err
		}
		at := r.updatedAt
		out = Settings{Configured: true, Provider: r.provider, Model: r.model, BaseURL: r.baseURL, KeyHint: r.hint, UpdatedAt: &at}
		return nil
	})
	if err != nil {
		return out, err
	}
	if !out.Configured && s.hosted != nil {
		_, ok, err := s.hosted(ctx, id.TenantID)
		if err != nil {
			return out, err
		}
		out.Hosted = ok
	}
	return out, nil
}

var modelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,199}$`)

func (s *Service) checkBaseURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", nil
	}
	bad := apperr.Invalid("invalid_base_url", "Enter the provider's address, such as https://api.example.com/v1.")
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(raw) > 500 {
		return "", bad
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && !s.multiTenant:
		// A model server on the local network of a self-hosted install.
	default:
		return "", apperr.Invalid("invalid_base_url", "The provider's address must start with https://.")
	}
	return raw, nil
}

// SaveSettings sets the provider, model and key (admins only).
func (s *Service) SaveSettings(ctx context.Context, id *auth.Identity, in SettingsInput, m auth.Meta) (Settings, error) {
	in.Provider = strings.TrimSpace(in.Provider)
	if in.Provider != ProviderAnthropic && in.Provider != ProviderOpenAI {
		return Settings{}, apperr.Invalid("invalid_provider", "Choose Anthropic or an OpenAI-compatible provider.")
	}
	in.Model = strings.TrimSpace(in.Model)
	if in.Model == "" && in.Provider == ProviderAnthropic {
		in.Model = DefaultAnthropicModel
	}
	if !modelRe.MatchString(in.Model) {
		return Settings{}, apperr.Invalid("invalid_model", "Enter the model's name, such as %s.", DefaultAnthropicModel)
	}
	base, err := s.checkBaseURL(in.BaseURL)
	if err != nil {
		return Settings{}, err
	}
	key := strings.TrimSpace(in.APIKey)
	if key != "" && (len(key) < 8 || len(key) > 1000 || strings.ContainsAny(key, " \t\r\n")) {
		return Settings{}, apperr.Invalid("invalid_ai_key", "The key does not look right. Paste it again.")
	}
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		cur, err := loadSettings(ctx, tx)
		if err != nil {
			return err
		}
		var sealed []byte
		hint := ""
		switch {
		case key != "":
			if sealed, err = s.box.Seal([]byte(key), keyPurpose(id.TenantID)); err != nil {
				return err
			}
			hint = key[len(key)-4:]
		case cur != nil && cur.provider == in.Provider:
			sealed, hint = cur.sealed, cur.hint
		default:
			return apperr.Invalid("ai_key_required", "Enter the provider's API key.")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO ai_settings (tenant_id, provider, model, base_url, api_key_sealed, key_hint, updated_by, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, now())
			ON CONFLICT (tenant_id) DO UPDATE SET provider = $2, model = $3, base_url = $4, api_key_sealed = $5, key_hint = $6, updated_by = $7, updated_at = now()`,
			id.TenantID, in.Provider, in.Model, base, sealed, hint, id.UserID); err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.AISettingsChange,
			Detail: map[string]any{"provider": in.Provider, "model": in.Model, "base_url": base, "new_key": key != ""}, IP: m.IP})
	})
	if err != nil {
		return Settings{}, err
	}
	return s.Settings(ctx, id)
}

// RemoveSettings deletes the workspace's key; the assistant is hidden
// again (unless the service provides a model).
func (s *Service) RemoveSettings(ctx context.Context, id *auth.Identity, m auth.Meta) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM ai_settings`)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.AISettingsRemove, IP: m.IP})
	})
}

// config returns how to reach the workspace's model; ok is false when
// there is none.
func (s *Service) config(ctx context.Context, tenantID uuid.UUID) (Config, bool, error) {
	var r *settingsRow
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) (err error) {
		r, err = loadSettings(ctx, tx)
		return err
	})
	if err != nil {
		return Config{}, false, err
	}
	if r == nil {
		if s.hosted != nil {
			cfg, ok, err := s.hosted(ctx, tenantID)
			cfg.Hosted = true
			return cfg, ok, err
		}
		return Config{}, false, nil
	}
	key, err := s.box.Open(r.sealed, keyPurpose(tenantID))
	if err != nil {
		return Config{}, false, err
	}
	return Config{Provider: r.provider, Model: r.model, BaseURL: r.baseURL, APIKey: string(key)}, true, nil
}

// Status says whether the assistant is available to the caller.
type Status struct {
	Enabled bool `json:"enabled"`
}

// Status reports whether the workspace has a model for the assistant.
func (s *Service) Status(ctx context.Context, id *auth.Identity) (Status, error) {
	_, ok, err := s.config(ctx, id.TenantID)
	return Status{Enabled: ok}, err
}

// UsageRow is one user's use of the assistant on one day (UTC).
type UsageRow struct {
	Day          string    `json:"day"`
	UserID       uuid.UUID `json:"user_id"`
	Email        string    `json:"email"`
	DisplayName  string    `json:"display_name"`
	Requests     int       `json:"requests"`
	ModelCalls   int       `json:"model_calls"`
	InputTokens  int64     `json:"input_tokens"`
	OutputTokens int64     `json:"output_tokens"`
}

// MaxUsageDays is the longest period the usage view covers.
const MaxUsageDays = 366

// Usage lists use per user per day over the last days days, newest first
// (admins only).
func (s *Service) Usage(ctx context.Context, id *auth.Identity, days int) ([]UsageRow, error) {
	if days <= 0 || days > MaxUsageDays {
		days = 30
	}
	since := s.now().UTC().AddDate(0, 0, -(days - 1)).Format(time.DateOnly)
	out := []UsageRow{}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT to_char(u.day, 'YYYY-MM-DD'), u.user_id, us.email, us.display_name, u.requests, u.model_calls, u.input_tokens, u.output_tokens
			FROM ai_usage u JOIN users us ON us.id = u.user_id
			WHERE u.day >= $1::date ORDER BY u.day DESC, us.email`, since)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (UsageRow, error) {
			var u UsageRow
			err := r.Scan(&u.Day, &u.UserID, &u.Email, &u.DisplayName, &u.Requests, &u.ModelCalls, &u.InputTokens, &u.OutputTokens)
			return u, err
		})
		if out == nil {
			out = []UsageRow{}
		}
		return err
	})
	return out, err
}

// record adds to the caller's usage for today.
func (s *Service) record(ctx context.Context, id *auth.Identity, requests, calls int, u Usage) error {
	day := s.now().UTC().Format(time.DateOnly)
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO ai_usage (tenant_id, user_id, day, requests, model_calls, input_tokens, output_tokens)
			VALUES ($1, $2, $3::date, $4, $5, $6, $7)
			ON CONFLICT (tenant_id, user_id, day) DO UPDATE SET requests = ai_usage.requests + $4, model_calls = ai_usage.model_calls + $5,
				input_tokens = ai_usage.input_tokens + $6, output_tokens = ai_usage.output_tokens + $7`,
			id.TenantID, id.UserID, day, requests, calls, u.InputTokens, u.OutputTokens)
		return err
	})
}
