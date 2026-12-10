// Package pushrelay is the official push relay: it holds the Apple (APNs)
// and Google (FCM) credentials of the official apps, so that any Mailsail
// server, self-hosted ones included, can notify them without holding keys.
//
// Apps register their platform token here and get back a handle: the token
// sealed with the relay's own key (AES-256-GCM). Apps give servers only the
// handle, and servers post only payloads already encrypted to the device
// (see internal/push). The relay therefore never sees a message preview,
// and servers never see a raw device token.
package pushrelay

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/push"
	"github.com/mailsail-app/mailsail/internal/secretbox"
)

// handlePurpose binds sealed handles to their use.
const handlePurpose = "mailsail pushrelay handle v1"

// handlePrefix versions handles, so the format can change later.
const handlePrefix = "v1."

// MaxPayload is the largest encrypted payload accepted (base64), well
// inside APNs' 4 KB limit with the rest of the notification.
const MaxPayload = 3000

// Apps the relay knows, and the platforms they use.
var appPlatforms = map[string]string{"ios": "apns", "macos": "apns", "android": "fcm"}

// Config configures the relay.
type Config struct {
	// HandleKey is the 32-byte key handles are sealed with. Rotating it
	// makes every handle invalid; apps register again on their next start.
	HandleKey []byte
	// APNs sends to Apple devices; nil refuses them.
	APNs *APNs
	// FCM sends to Android devices; nil refuses them.
	FCM *FCM
	// Topics maps an app (ios, macos) to its APNs topic (bundle ID).
	Topics map[string]string
	// PushesPerHandle limits pushes to one device per minute (default 60).
	PushesPerHandle int
	// RegistrationsPerIP limits registrations per client IP per minute
	// (default 30).
	RegistrationsPerIP int
	// ClientIP works out the caller's address; default the connection's.
	ClientIP func(*http.Request) string
}

// DefaultTopics are the official apps' bundle IDs.
var DefaultTopics = map[string]string{"ios": "app.mailsail.ios", "macos": "app.mailsail.mac"}

// Relay serves the relay's HTTP API.
type Relay struct {
	cfg       Config
	box       *secretbox.Box
	logger    *slog.Logger
	perHandle *auth.Limiter
	perIP     *auth.Limiter
	results   *prometheus.CounterVec
	mux       *http.ServeMux
}

// Target is an opened handle: where a push goes.
type Target struct {
	App         string `json:"a"`
	Platform    string `json:"p"`
	Token       string `json:"t"`
	Environment string `json:"e"`
}

// RegisterRequest is what an app posts to /v1/register.
type RegisterRequest struct {
	// App is ios, macos or android.
	App string `json:"app"`
	// Token is the APNs device token (hex) or FCM registration token.
	Token string `json:"token"`
	// Environment is production or sandbox (APNs development builds).
	Environment string `json:"environment"`
}

// RegisterResponse carries the handle to give servers.
type RegisterResponse struct {
	Handle   string `json:"handle"`
	Platform string `json:"platform"`
}

// Errors the senders return.
var (
	// ErrGone means the device token no longer works: the app was removed
	// or the token replaced.
	ErrGone = errors.New("pushrelay: device token is no longer valid")
)

// New creates the relay. reg may be nil.
func New(cfg Config, logger *slog.Logger, reg prometheus.Registerer) (*Relay, error) {
	box, err := secretbox.New(cfg.HandleKey)
	if err != nil {
		return nil, fmt.Errorf("handle key: %w", err)
	}
	if cfg.Topics == nil {
		cfg.Topics = DefaultTopics
	}
	if cfg.PushesPerHandle <= 0 {
		cfg.PushesPerHandle = 60
	}
	if cfg.RegistrationsPerIP <= 0 {
		cfg.RegistrationsPerIP = 30
	}
	if cfg.ClientIP == nil {
		cfg.ClientIP = func(r *http.Request) string {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				return r.RemoteAddr
			}
			return host
		}
	}
	r := &Relay{
		cfg: cfg, box: box, logger: logger,
		perHandle: auth.NewLimiter(cfg.PushesPerHandle, time.Minute),
		perIP:     auth.NewLimiter(cfg.RegistrationsPerIP, time.Minute),
		results: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mailsail_pushrelay_pushes_total",
			Help: "Pushes by platform and result: sent, gone, rate_limited, failed, invalid.",
		}, []string{"platform", "result"}),
		mux: http.NewServeMux(),
	}
	if reg == nil {
		reg = prometheus.NewRegistry()
	}
	reg.MustRegister(r.results)
	r.mux.HandleFunc("POST /v1/register", r.register)
	r.mux.HandleFunc("POST /v1/push", r.push)
	r.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	if g, ok := reg.(prometheus.Gatherer); ok {
		r.mux.Handle("GET /metrics", promhttp.HandlerFor(g, promhttp.HandlerOpts{}))
	}
	return r, nil
}

// ServeHTTP implements http.Handler.
func (r *Relay) ServeHTTP(w http.ResponseWriter, req *http.Request) { r.mux.ServeHTTP(w, req) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

// Seal makes a handle for a target.
func (r *Relay) Seal(t Target) (string, error) {
	raw, _ := json.Marshal(t)
	sealed, err := r.box.Seal(raw, handlePurpose)
	if err != nil {
		return "", err
	}
	return handlePrefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Open reads a handle back.
func (r *Relay) Open(handle string) (Target, error) {
	var t Target
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(handle, handlePrefix))
	if err != nil || !strings.HasPrefix(handle, handlePrefix) {
		return t, secretbox.ErrOpen
	}
	plain, err := r.box.Open(raw, handlePurpose)
	if err != nil {
		return t, err
	}
	err = json.Unmarshal(plain, &t)
	return t, err
}

func (r *Relay) register(w http.ResponseWriter, req *http.Request) {
	ip := r.cfg.ClientIP(req)
	if r.perIP.Exceeded(ip) {
		w.Header().Set("Retry-After", "60")
		fail(w, http.StatusTooManyRequests, "rate_limited", "Too many registrations; try again in a minute.")
		return
	}
	r.perIP.Add(ip)
	var in RegisterRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 8<<10)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "invalid_json", "The body must be JSON.")
		return
	}
	platform, ok := appPlatforms[in.App]
	if !ok {
		fail(w, http.StatusBadRequest, "invalid_app", "The app must be ios, macos or android.")
		return
	}
	if in.Environment == "" {
		in.Environment = "production"
	}
	if !slices.Contains([]string{"production", "sandbox"}, in.Environment) {
		fail(w, http.StatusBadRequest, "invalid_environment", "The environment must be production or sandbox.")
		return
	}
	in.Token = strings.TrimSpace(in.Token)
	if !validToken(platform, in.Token) {
		fail(w, http.StatusBadRequest, "invalid_token", "That is not a device token.")
		return
	}
	if (platform == "apns" && r.cfg.APNs == nil) || (platform == "fcm" && r.cfg.FCM == nil) {
		fail(w, http.StatusServiceUnavailable, "platform_unavailable", "This relay does not deliver to that platform.")
		return
	}
	handle, err := r.Seal(Target{App: in.App, Platform: platform, Token: in.Token, Environment: in.Environment})
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal_error", "Something went wrong.")
		return
	}
	writeJSON(w, http.StatusOK, RegisterResponse{Handle: handle, Platform: platform})
}

// validToken checks a token's shape: APNs tokens are hex, FCM tokens a
// URL-safe string.
func validToken(platform, token string) bool {
	if len(token) < 32 || len(token) > 1024 {
		return false
	}
	for _, c := range token {
		ok := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if platform == "fcm" {
			ok = ok || (c >= 'g' && c <= 'z') || (c >= 'G' && c <= 'Z') || c == '-' || c == '_' || c == ':'
		}
		if !ok {
			return false
		}
	}
	return true
}

func (r *Relay) push(w http.ResponseWriter, req *http.Request) {
	var in push.RelayRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 16<<10)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "invalid_json", "The body must be JSON.")
		return
	}
	t, err := r.Open(in.Handle)
	if err != nil {
		// A handle this relay cannot open will never work: the server
		// should forget it.
		r.results.WithLabelValues("unknown", "invalid").Inc()
		fail(w, http.StatusGone, "unknown_handle", "This relay does not know that handle.")
		return
	}
	if in.Payload == "" || len(in.Payload) > MaxPayload {
		r.results.WithLabelValues(t.Platform, "invalid").Inc()
		fail(w, http.StatusBadRequest, "invalid_payload", fmt.Sprintf("The payload must be 1 to %d characters of base64.", MaxPayload))
		return
	}
	if _, err := base64.StdEncoding.DecodeString(in.Payload); err != nil {
		r.results.WithLabelValues(t.Platform, "invalid").Inc()
		fail(w, http.StatusBadRequest, "invalid_payload", "The payload must be base64.")
		return
	}
	if len(in.CollapseID) > 64 {
		in.CollapseID = in.CollapseID[:64]
	}
	if in.TTL <= 0 || in.TTL > 28*24*3600 {
		in.TTL = 24 * 3600
	}
	// Per device, not per handle: each registration seals a new handle.
	key := t.Platform + ":" + t.Token
	if r.perHandle.Exceeded(key) {
		r.results.WithLabelValues(t.Platform, "rate_limited").Inc()
		w.Header().Set("Retry-After", "60")
		fail(w, http.StatusTooManyRequests, "rate_limited", "Too many pushes to this device; try again in a minute.")
		return
	}
	r.perHandle.Add(key)

	msg := Message{Payload: in.Payload, CollapseID: in.CollapseID, TTL: time.Duration(in.TTL) * time.Second}
	switch t.Platform {
	case "apns":
		if r.cfg.APNs == nil {
			err = errors.New("APNs is not configured")
		} else {
			topic := r.cfg.Topics[t.App]
			err = r.cfg.APNs.Send(req.Context(), t, topic, msg)
		}
	case "fcm":
		if r.cfg.FCM == nil {
			err = errors.New("FCM is not configured")
		} else {
			err = r.cfg.FCM.Send(req.Context(), t, msg)
		}
	default:
		err = fmt.Errorf("unknown platform %q", t.Platform)
	}
	switch {
	case errors.Is(err, ErrGone):
		r.results.WithLabelValues(t.Platform, "gone").Inc()
		fail(w, http.StatusGone, "device_gone", "The device no longer receives pushes.")
	case err != nil:
		r.results.WithLabelValues(t.Platform, "failed").Inc()
		r.logger.WarnContext(req.Context(), "push failed", "platform", t.Platform, "app", t.App, "error", err)
		fail(w, http.StatusBadGateway, "upstream_failed", "The push service did not take the push; try again later.")
	default:
		r.results.WithLabelValues(t.Platform, "sent").Inc()
		w.WriteHeader(http.StatusAccepted)
	}
}

// Message is a push on its way to a platform.
type Message struct {
	Payload    string
	CollapseID string
	TTL        time.Duration
}
