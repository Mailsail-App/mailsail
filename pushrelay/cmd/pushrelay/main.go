// Command pushrelay runs the Mailsail push relay. See pushrelay/README.md.
package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/mailsail-app/mailsail/pushrelay"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(logger, os.Getenv); err != nil {
		logger.Error("pushrelay stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, env func(string) string) error {
	cfg, addr, err := load(env)
	if err != nil {
		return err
	}
	reg := prometheus.NewRegistry()
	relay, err := pushrelay.New(cfg, logger, reg)
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: addr, Handler: relay, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
	logger.Info("pushrelay listening", "addr", addr, "apns", cfg.APNs != nil, "fcm", cfg.FCM != nil)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// load reads the configuration from the environment.
func load(env func(string) string) (pushrelay.Config, string, error) {
	var cfg pushrelay.Config
	addr := env("PUSHRELAY_ADDR")
	if addr == "" {
		addr = ":8090"
	}
	key, err := base64.StdEncoding.DecodeString(env("PUSHRELAY_HANDLE_KEY"))
	if err != nil || len(key) != 32 {
		return cfg, "", errors.New("PUSHRELAY_HANDLE_KEY must be 32 random bytes, base64 (openssl rand -base64 32)")
	}
	cfg.HandleKey = key
	if raw, err := secret(env, "PUSHRELAY_APNS_KEY"); err != nil {
		return cfg, "", err
	} else if raw != nil {
		k, err := pushrelay.ParseP8(raw)
		if err != nil {
			return cfg, "", err
		}
		if env("PUSHRELAY_APNS_TEAM_ID") == "" || env("PUSHRELAY_APNS_KEY_ID") == "" {
			return cfg, "", errors.New("set PUSHRELAY_APNS_TEAM_ID and PUSHRELAY_APNS_KEY_ID with the APNs key")
		}
		cfg.APNs = &pushrelay.APNs{TeamID: env("PUSHRELAY_APNS_TEAM_ID"), KeyID: env("PUSHRELAY_APNS_KEY_ID"), Key: k}
	}
	if v := env("PUSHRELAY_APNS_TOPICS"); v != "" {
		cfg.Topics = map[string]string{}
		for _, pair := range strings.Split(v, ",") {
			app, topic, ok := strings.Cut(strings.TrimSpace(pair), "=")
			if !ok {
				return cfg, "", fmt.Errorf("PUSHRELAY_APNS_TOPICS: %q is not app=bundle.id", pair)
			}
			cfg.Topics[app] = topic
		}
	}
	if raw, err := secret(env, "PUSHRELAY_FCM_SERVICE_ACCOUNT"); err != nil {
		return cfg, "", err
	} else if raw != nil {
		if cfg.FCM, err = pushrelay.FCMFromServiceAccount(raw); err != nil {
			return cfg, "", err
		}
	}
	if cfg.APNs == nil && cfg.FCM == nil {
		return cfg, "", errors.New("configure APNs (PUSHRELAY_APNS_*) or FCM (PUSHRELAY_FCM_SERVICE_ACCOUNT or _FILE), or both")
	}
	if env("PUSHRELAY_BEHIND_PROXY") == "true" {
		cfg.ClientIP = func(r *http.Request) string {
			if f := r.Header.Get("X-Forwarded-For"); f != "" {
				parts := strings.Split(f, ",")
				return strings.TrimSpace(parts[len(parts)-1])
			}
			host, _, _ := net.SplitHostPort(r.RemoteAddr)
			return host
		}
	}
	return cfg, addr, nil
}

// secret reads a credential from NAME (its contents, or base64 of them, for
// platforms that only set variables) or from the file NAME_FILE; nil when
// neither is set.
func secret(env func(string) string, name string) ([]byte, error) {
	if v := strings.TrimSpace(env(name)); v != "" {
		if strings.HasPrefix(v, "-----") || strings.HasPrefix(v, "{") {
			return []byte(v), nil
		}
		raw, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return nil, fmt.Errorf("%s must be the file's contents or base64 of them", name)
		}
		return raw, nil
	}
	if f := env(name + "_FILE"); f != "" {
		return os.ReadFile(f)
	}
	return nil, nil
}
