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
	if f := env("PUSHRELAY_APNS_KEY_FILE"); f != "" {
		raw, err := os.ReadFile(f)
		if err != nil {
			return cfg, "", err
		}
		k, err := pushrelay.ParseP8(raw)
		if err != nil {
			return cfg, "", err
		}
		if env("PUSHRELAY_APNS_TEAM_ID") == "" || env("PUSHRELAY_APNS_KEY_ID") == "" {
			return cfg, "", errors.New("set PUSHRELAY_APNS_TEAM_ID and PUSHRELAY_APNS_KEY_ID with PUSHRELAY_APNS_KEY_FILE")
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
	if f := env("PUSHRELAY_FCM_SERVICE_ACCOUNT_FILE"); f != "" {
		raw, err := os.ReadFile(f)
		if err != nil {
			return cfg, "", err
		}
		if cfg.FCM, err = pushrelay.FCMFromServiceAccount(raw); err != nil {
			return cfg, "", err
		}
	}
	if cfg.APNs == nil && cfg.FCM == nil {
		return cfg, "", errors.New("configure APNs (PUSHRELAY_APNS_*) or FCM (PUSHRELAY_FCM_SERVICE_ACCOUNT_FILE), or both")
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
