// Command mailsail is the Mailsail server: one binary that serves REST,
// JMAP, CalDAV/CardDAV and inbound SMTP, and runs the background queue.
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/emersion/go-smtp"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/api"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/calendar/itip"
	"github.com/mailsail-app/mailsail/internal/config"
	"github.com/mailsail-app/mailsail/internal/contacts"
	"github.com/mailsail-app/mailsail/internal/control"
	"github.com/mailsail-app/mailsail/internal/dav"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/domain"
	"github.com/mailsail-app/mailsail/internal/drive"
	"github.com/mailsail-app/mailsail/internal/export"
	"github.com/mailsail-app/mailsail/internal/jmap"
	"github.com/mailsail-app/mailsail/internal/mail/blocklist"
	"github.com/mailsail-app/mailsail/internal/mail/directory"
	"github.com/mailsail-app/mailsail/internal/mail/importer"
	"github.com/mailsail-app/mailsail/internal/mail/inbound"
	"github.com/mailsail-app/mailsail/internal/mail/msgauth"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
	"github.com/mailsail-app/mailsail/internal/mail/reader"
	"github.com/mailsail-app/mailsail/internal/mail/relay"
	"github.com/mailsail-app/mailsail/internal/mail/rules"
	"github.com/mailsail-app/mailsail/internal/obs"
	"github.com/mailsail-app/mailsail/internal/push"
	"github.com/mailsail-app/mailsail/internal/queue"
	"github.com/mailsail-app/mailsail/internal/secretbox"
	"github.com/mailsail-app/mailsail/internal/storage"
	"github.com/mailsail-app/mailsail/internal/tenant"
	"github.com/mailsail-app/mailsail/internal/version"
	"github.com/mailsail-app/mailsail/internal/webui"
)

const usage = `Usage: mailsail <command> [flags]

Commands:
  serve                 Run the server (applies pending migrations first)
  migrate up            Apply pending database migrations
  migrate status        List migrations and whether they are applied
  admin genkey          Generate a master key (MAILSAIL_MASTER_KEY)
  healthcheck           Probe a running server's /readyz (for container health checks)
  version               Print the version

Configuration comes from MAILSAIL_* environment variables and, optionally, a
YAML file given with --config or $MAILSAIL_CONFIG. See docs/configuration.md.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// env bundles the process surroundings so commands can be tested.
type env struct {
	getenv func(string) string
	stdout io.Writer
	stderr io.Writer
	// onListen, when set, receives the HTTP listener's address once serving.
	onListen func(net.Addr)
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	return runEnv(ctx, args, &env{getenv: getenv, stdout: stdout, stderr: stderr})
}

func runEnv(ctx context.Context, args []string, e *env) int {
	if len(args) == 0 {
		fmt.Fprint(e.stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "serve":
		err = e.cmdServe(ctx, args[1:])
	case "migrate":
		err = e.cmdMigrate(ctx, args[1:])
	case "admin":
		err = e.cmdAdmin(args[1:])
	case "healthcheck":
		err = e.cmdHealthcheck(ctx, args[1:])
	case "version":
		fmt.Fprintln(e.stdout, version.Version)
	case "help", "-h", "--help":
		fmt.Fprint(e.stdout, usage)
	default:
		fmt.Fprintf(e.stderr, "mailsail: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 2
		}
		fmt.Fprintf(e.stderr, "mailsail: %v\n", err)
		return 1
	}
	return 0
}

func (e *env) flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("mailsail "+name, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	return fs
}

func (e *env) loadConfig(fs *flag.FlagSet, args []string) (*config.Config, error) {
	path := fs.String("config", "", "path to a YAML config file (default $MAILSAIL_CONFIG)")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	return config.Load(e.getenv, *path)
}

func (e *env) cmdServe(ctx context.Context, args []string) error {
	cfg, err := e.loadConfig(e.flags("serve"), args)
	if err != nil {
		return err
	}
	logger := obs.NewLogger(e.stderr, cfg.LogLevel, cfg.LogFormat)

	shutdownTracing, err := obs.SetupTracing(ctx, version.Version, e.getenv)
	if err != nil {
		return fmt.Errorf("set up tracing: %w", err)
	}
	defer func() { _ = shutdownTracing(context.WithoutCancel(ctx)) }()

	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if cfg.AutoMigrate {
		if err := db.Migrate(ctx, pool); err != nil {
			return err
		}
		logger.InfoContext(ctx, "database schema is up to date")
	}

	store, err := storage.Open(ctx, cfg.Storage)
	if err != nil {
		return err
	}

	box, err := secretbox.New(cfg.MasterKey)
	if err != nil {
		return err
	}
	dbStore := db.NewStore(pool)
	authSvc, err := auth.New(dbStore, box, cfg.PublicURL)
	if err != nil {
		return fmt.Errorf("set up sign-in: %w", err)
	}
	tenants := tenant.New(dbStore)
	domains := domain.New(dbStore, box, net.DefaultResolver, cfg.MailHost, logger)
	mailboxes := directory.New(dbStore)

	reg := obs.NewRegistry()
	inboundMetrics := inbound.NewMetrics(reg)
	receiver := inbound.New(dbStore, store, msgauth.New(net.DefaultResolver), inboundMetrics, logger)
	relays := relay.New(dbStore, box, receiver, inboundMetrics, cfg.PublicURL, logger)
	relays.SetHELO(cfg.SMTP.Hostname)
	domains.SetRelays(relays)
	sender := outbound.New(dbStore, store, box, relays, outbound.NewMetrics(reg), logger,
		outbound.Options{DefaultDailyLimit: cfg.SendDailyLimit, MultiTenant: cfg.MultiTenant, Abuse: outbound.Abuse{
			NewDailyPerUser: cfg.Abuse.NewDailyPerUser, NewFor: cfg.Abuse.NewFor, AutoPause: cfg.Abuse.AutoPause,
			BounceRate: cfg.Abuse.BounceRate, ComplaintRate: cfg.Abuse.ComplaintRate, MinSent: cfg.Abuse.MinSent,
		}})
	relays.SetEventSink(sender)
	receiver.SetAutoReplier(sender)
	imports := importer.New(dbStore, store, box, logger)
	files := drive.New(dbStore, store, box, logger)
	cals := calendar.New(dbStore, logger)
	cards := contacts.New(dbStore)
	davHandler := dav.New(dbStore, cals, cards, logger)
	mailReader := reader.New(dbStore, store)
	sched := itip.New(cals, sender, logger)
	sched.SetMessages(mailReader)
	receiver.SetScheduling(sched)
	pusher := push.New(dbStore, cfg.PushRelays, logger, reg)
	receiver.SetPusher(pusher)
	ctl := control.New(dbStore, domains, mailboxes, relays, cfg.HostedDomain, logger)
	ctl.SetStorage(store)
	exports := export.New(dbStore, store, logger)
	q, err := queue.New(pool, logger, reg, queue.Config{
		Register: []func(*river.Workers){
			func(w *river.Workers) { river.AddWorker(w, &domain.Worker{Service: domains}) },
			receiver.Register,
			sender.Register,
			imports.Register,
			files.Register,
			ctl.Register,
			exports.Register,
			cals.Register,
			pusher.RegisterWorkers,
		},
		Periodic: append([]*river.PeriodicJob{domain.Periodic(), importer.Periodic(), drive.Periodic(), control.Periodic(), export.Periodic()}, cals.Periodic()...),
	})
	if err != nil {
		return err
	}
	receiver.SetQueue(q)
	sender.SetQueue(q)
	imports.SetQueue(q)
	exports.SetQueue(q)
	pusher.SetQueue(q)
	if err := q.Start(ctx); err != nil {
		return fmt.Errorf("start queue: %w", err)
	}

	var smtpSrv *smtp.Server
	if cfg.SMTP.Addr != "" {
		smtpCfg := inbound.SMTPConfig{Addr: cfg.SMTP.Addr, Hostname: cfg.SMTP.Hostname}
		if cfg.SMTP.TLSCertFile != "" {
			cert, err := tls.LoadX509KeyPair(cfg.SMTP.TLSCertFile, cfg.SMTP.TLSKeyFile)
			if err != nil {
				return fmt.Errorf("load SMTP TLS certificate: %w", err)
			}
			smtpCfg.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
		}
		smtpSrv = receiver.NewSMTPServer(smtpCfg)
		smtpLn, err := net.Listen("tcp", cfg.SMTP.Addr)
		if err != nil {
			return fmt.Errorf("listen on %s: %w", cfg.SMTP.Addr, err)
		}
		go func() {
			if err := smtpSrv.Serve(smtpLn); err != nil && !errors.Is(err, smtp.ErrServerClosed) {
				logger.Error("smtp server", "error", err)
			}
		}()
		logger.InfoContext(ctx, "smtp receiving", "addr", smtpLn.Addr().String(), "hostname", cfg.SMTP.Hostname, "starttls", smtpCfg.TLS != nil)
	}
	go purgeSessions(ctx, authSvc, logger)

	mail := jmap.New(dbStore, store, sender, cfg.PublicURL, logger)
	imageKey := sha256.Sum256(append([]byte("mailsail image proxy\x00"), cfg.MasterKey...))
	mail.SetImageKey(imageKey[:])
	go mail.Hub().Run(ctx)
	go mail.Maintain(ctx)

	deps := api.Deps{
		Logger:   logger,
		Registry: reg,
		Ready: []api.Check{
			{Name: "database", Fn: pool.Ping},
			{Name: "storage", Fn: store.Check},
		},
		PublicURL:      cfg.PublicURL,
		TrustedProxies: cfg.TrustedProxies,
		Auth:           authSvc,
		Tenants:        tenants,
		Domains:        domains,
		Directory:      mailboxes,
		Reader:         mailReader,
		Relays:         relays,
		Sender:         sender,
		JMAP:           mail,
		Rules:          rules.New(dbStore),
		Imports:        imports,
		DAV:            davHandler,
		Calendars:      cals,
		Scheduler:      sched,
		Push:           pusher,
		Blocklist:      blocklist.New(dbStore),
		Contacts:       cards,
		Drive:          files,
		Exports:        exports,
	}
	if cfg.ControlKey != nil {
		deps.Control = control.NewHandler(ctl, cfg.ControlKey, deps.ClientIP)
	}
	if web, ok := webui.FS(); ok {
		deps.Web = web
	}
	srv := &http.Server{
		Handler:           api.NewRouter(deps),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	ln, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}
	logger.InfoContext(ctx, "mailsail started",
		"version", version.Version, "http_addr", ln.Addr().String(), "public_url", cfg.PublicURL.String(),
		"storage", cfg.Storage.Kind, "multi_tenant", cfg.MultiTenant)
	if e.onListen != nil {
		e.onListen(ln.Addr())
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	select {
	case err = <-serveErr:
	case <-ctx.Done():
		err = nil
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if serr := srv.Shutdown(shutdownCtx); serr != nil {
		logger.Warn("http shutdown", "error", serr)
	}
	if smtpSrv != nil {
		if serr := smtpSrv.Shutdown(shutdownCtx); serr != nil {
			logger.Warn("smtp shutdown", "error", serr)
		}
	}
	// Let running jobs finish; anything interrupted is retried on next start.
	if serr := q.Stop(shutdownCtx); serr != nil {
		logger.Warn("queue shutdown", "error", serr)
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("http server: %w", err)
	}
	return nil
}

func (e *env) cmdMigrate(ctx context.Context, args []string) error {
	if len(args) == 0 || (args[0] != "up" && args[0] != "status") {
		return errors.New("usage: mailsail migrate <up|status> [--config file]")
	}
	cfg, err := e.loadConfig(e.flags("migrate "+args[0]), args[1:])
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if args[0] == "up" {
		if err := db.Migrate(ctx, pool); err != nil {
			return err
		}
		fmt.Fprintln(e.stdout, "database schema is up to date")
		return nil
	}
	sts, err := db.Status(ctx, pool)
	if err != nil {
		return err
	}
	for _, s := range sts {
		state := "pending"
		if s.Applied {
			state = "applied"
		}
		fmt.Fprintf(e.stdout, "%-8s %s\n", state, s.Name)
	}
	return nil
}

func (e *env) cmdAdmin(args []string) error {
	if len(args) == 0 || args[0] != "genkey" {
		return errors.New("usage: mailsail admin genkey [--out file] [--if-missing]")
	}
	fl := e.flags("admin genkey")
	out := fl.String("out", "", "write the key to this file (mode 0600) instead of stdout")
	ifMissing := fl.Bool("if-missing", false, "with --out: succeed without changes if the file already exists")
	if err := fl.Parse(args[1:]); err != nil {
		return err
	}

	raw := make([]byte, config.MasterKeySize)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("generate key: %w", err)
	}
	key := base64.StdEncoding.EncodeToString(raw)
	if *out == "" {
		fmt.Fprintln(e.stdout, key)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o700); err != nil {
		return fmt.Errorf("create key directory: %w", err)
	}
	// O_EXCL: never overwrite a key, which would make existing secrets unreadable.
	f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			if *ifMissing {
				return nil
			}
			return fmt.Errorf("%s already exists; refusing to overwrite a master key", *out)
		}
		return fmt.Errorf("create key file: %w", err)
	}
	if _, err := f.WriteString(key + "\n"); err != nil {
		_ = f.Close()
		return fmt.Errorf("write key file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("sync key file: %w", err)
	}
	return f.Close()
}

func (e *env) cmdHealthcheck(ctx context.Context, args []string) error {
	fl := e.flags("healthcheck")
	target := fl.String("url", "", "URL to probe (default: /readyz on $MAILSAIL_HTTP_ADDR)")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if *target == "" {
		addr := e.getenv("MAILSAIL_HTTP_ADDR")
		if addr == "" {
			addr = ":8080"
		}
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return fmt.Errorf("parse MAILSAIL_HTTP_ADDR: %w", err)
		}
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = "127.0.0.1"
		}
		*target = "http://" + net.JoinHostPort(host, port) + "/readyz"
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, *target, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("probe failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("probe returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// purgeSessions deletes expired sessions once an hour until ctx ends. Expired
// sessions are already refused at sign-in; this only keeps the table small.
func purgeSessions(ctx context.Context, svc *auth.Service, logger *slog.Logger) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if n, err := svc.PurgeExpiredSessions(ctx); err != nil && ctx.Err() == nil {
			logger.Warn("purge expired sessions", "error", err)
		} else if n > 0 {
			logger.Info("purged expired sessions", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
