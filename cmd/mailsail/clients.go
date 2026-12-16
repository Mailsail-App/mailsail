package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"

	"github.com/emersion/go-smtp"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/config"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/imap"
	"github.com/mailsail-app/mailsail/internal/jmap"
	"github.com/mailsail-app/mailsail/internal/mailapps"
	"github.com/mailsail-app/mailsail/internal/submission"
	"github.com/mailsail-app/mailsail/internal/tlsreload"
)

// startIMAP starts the IMAP server on the configured addresses; nil when
// IMAP is off.
func startIMAP(ctx context.Context, cfg config.IMAP, store *db.Store, mail *jmap.Server, authSvc *auth.Service, logger *slog.Logger) (*imap.Server, error) {
	if cfg.Addr == "" && cfg.TLSAddr == "" {
		return nil, nil
	}
	var tlsCfg *tls.Config
	if cfg.TLSCertFile != "" {
		var err error
		if tlsCfg, err = tlsreload.Config(cfg.TLSCertFile, cfg.TLSKeyFile); err != nil {
			return nil, err
		}
	}
	srv := imap.New(imap.Options{
		Store: store, JMAP: mail, Auth: authSvc, Logger: logger, TLS: tlsCfg,
		InsecureAuth: cfg.InsecureAuth, MaxConnsPerUser: cfg.MaxConnsPerUser,
	})
	serve := func(addr string, implicitTLS bool) error {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return fmt.Errorf("listen on %s: %w", addr, err)
		}
		ln = imap.IdleTimeout(ln)
		if implicitTLS {
			ln = tls.NewListener(ln, tlsCfg)
		}
		go func() {
			if err := srv.Serve(ln); err != nil {
				logger.Error("imap server", "addr", addr, "error", err)
			}
		}()
		logger.InfoContext(ctx, "imap serving", "addr", ln.Addr().String(), "tls", implicitTLS, "starttls", !implicitTLS && tlsCfg != nil)
		return nil
	}
	if cfg.Addr != "" {
		if err := serve(cfg.Addr, false); err != nil {
			return nil, err
		}
	}
	if cfg.TLSAddr != "" {
		if err := serve(cfg.TLSAddr, true); err != nil {
			_ = srv.Close()
			return nil, err
		}
	}
	return srv, nil
}

// startSubmission starts the SMTP server mail apps send through; nil when
// it is off.
func startSubmission(ctx context.Context, cfg config.Submission, hostname string, mail *jmap.Server, authSvc *auth.Service, logger *slog.Logger) (*smtp.Server, error) {
	if cfg.Addr == "" && cfg.TLSAddr == "" {
		return nil, nil
	}
	var tlsCfg *tls.Config
	if cfg.TLSCertFile != "" {
		var err error
		if tlsCfg, err = tlsreload.Config(cfg.TLSCertFile, cfg.TLSKeyFile); err != nil {
			return nil, err
		}
	}
	srv := submission.New(submission.Options{
		JMAP: mail, Auth: authSvc, Logger: logger, Hostname: hostname, TLS: tlsCfg, InsecureAuth: cfg.InsecureAuth,
	})
	for _, l := range []struct {
		addr        string
		implicitTLS bool
	}{{cfg.Addr, false}, {cfg.TLSAddr, true}} {
		if l.addr == "" {
			continue
		}
		ln, err := net.Listen("tcp", l.addr)
		if err != nil {
			_ = srv.Close()
			return nil, fmt.Errorf("listen on %s: %w", l.addr, err)
		}
		if l.implicitTLS {
			ln = tls.NewListener(ln, tlsCfg)
		}
		go func() {
			if err := srv.Serve(ln); err != nil && !errors.Is(err, smtp.ErrServerClosed) {
				logger.Error("submission server", "addr", l.addr, "error", err)
			}
		}()
		logger.InfoContext(ctx, "smtp submission serving", "addr", ln.Addr().String(), "tls", l.implicitTLS, "starttls", !l.implicitTLS && tlsCfg != nil)
	}
	return srv, nil
}

// mailAppSettings is what mail apps are told about this server: the
// standard ports of the listeners that are on, at the client host.
func mailAppSettings(cfg *config.Config) mailapps.Settings {
	return mailapps.Settings{
		Host:    cfg.ClientHost,
		IMAPTLS: cfg.IMAP.TLSAddr != "", IMAPStartTLS: cfg.IMAP.Addr != "",
		SubmissionTLS: cfg.Submission.TLSAddr != "", SubmissionStartTLS: cfg.Submission.Addr != "",
	}
}
