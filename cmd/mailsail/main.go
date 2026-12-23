// Command mailsail is the Mailsail server: one binary that serves REST,
// JMAP, CalDAV/CardDAV and inbound SMTP, and runs the background queue.
package main

import (
	"bufio"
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
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/emersion/go-smtp"
	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/ai"
	"github.com/mailsail-app/mailsail/internal/aitools"
	"github.com/mailsail-app/mailsail/internal/api"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/backup"
	"github.com/mailsail-app/mailsail/internal/booking"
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
	"github.com/mailsail-app/mailsail/internal/mail/labels"
	"github.com/mailsail-app/mailsail/internal/mail/msgauth"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
	"github.com/mailsail-app/mailsail/internal/mail/outbound/provider"
	"github.com/mailsail-app/mailsail/internal/mail/reader"
	"github.com/mailsail-app/mailsail/internal/mail/relay"
	"github.com/mailsail-app/mailsail/internal/mail/rules"
	"github.com/mailsail-app/mailsail/internal/mail/snooze"
	"github.com/mailsail-app/mailsail/internal/mail/subscriptions"
	"github.com/mailsail-app/mailsail/internal/mail/templates"
	"github.com/mailsail-app/mailsail/internal/mcp"
	"github.com/mailsail-app/mailsail/internal/obs"
	"github.com/mailsail-app/mailsail/internal/policy"
	"github.com/mailsail-app/mailsail/internal/push"
	"github.com/mailsail-app/mailsail/internal/queue"
	"github.com/mailsail-app/mailsail/internal/recovery"
	"github.com/mailsail-app/mailsail/internal/secretbox"
	"github.com/mailsail-app/mailsail/internal/sso"
	"github.com/mailsail-app/mailsail/internal/storage"
	"github.com/mailsail-app/mailsail/internal/tenant"
	"github.com/mailsail-app/mailsail/internal/vault"
	"github.com/mailsail-app/mailsail/internal/version"
	"github.com/mailsail-app/mailsail/internal/webhook"
	"github.com/mailsail-app/mailsail/internal/webui"
)

const usage = `Usage: mailsail <command> [flags]

Commands:
  serve                 Run the server (applies pending migrations first)
  migrate up            Apply pending database migrations
  migrate status        List migrations and whether they are applied
  backup -o FILE        Write the database and stored files to one archive
                        (--no-objects: list the files instead, for storage
                        backed up on its own)
  restore FILE          Load a backup into an empty instance (stop the server first)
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
	case "backup":
		err = e.cmdBackup(ctx, args[1:])
	case "restore":
		err = e.cmdRestore(ctx, args[1:])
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
	if cfg.MultiTenant {
		tenants.SetHosted()
		tenants.SetHostedDomain(cfg.HostedDomain)
	}
	tenants.SetBlockedWords(cfg.BlockedWords)
	if cfg.BillingURL != "" {
		tenants.SetBilling(cfg.BillingURL, cfg.ControlKey)
	}
	domains := domain.New(dbStore, box, net.DefaultResolver, cfg.MailHost, logger)
	if cfg.MultiTenant {
		domains.SetHostedDomain(cfg.HostedDomain)
	}
	if cfg.PublicURL.Scheme == "https" {
		// MTA-STS policies are served over HTTPS from the public host.
		domains.SetWebHost(cfg.PublicURL.Hostname())
	}
	if c := cfg.Cloudflare; c.ClientID != "" {
		domains.SetCloudflare(domain.Cloudflare{ClientID: c.ClientID, ClientSecret: c.ClientSecret, Scopes: c.Scopes,
			AuthURL: c.AuthURL, TokenURL: c.TokenURL, RedirectURL: strings.TrimRight(cfg.PublicURL.String(), "/") + domain.CloudflareCallbackPath})
	}
	mailboxes := directory.New(dbStore)

	reg := obs.NewRegistry()
	inboundMetrics := inbound.NewMetrics(reg)
	receiver := inbound.New(dbStore, store, msgauth.New(net.DefaultResolver), inboundMetrics, logger)
	relays := relay.New(dbStore, box, receiver, inboundMetrics, cfg.PublicURL, logger)
	relays.SetHELO(cfg.SMTP.Hostname)
	if p := cfg.PlatformSES; p.Enabled() {
		if err := relays.SetPlatform(relay.Platform{Region: p.Region, AccessKeyID: p.AccessKeyID, SecretAccessKey: p.SecretAccessKey,
			ConfigurationSet: p.ConfigurationSet, EventsTopicARN: p.EventsTopicARN}); err != nil {
			return fmt.Errorf("platform relay (MAILSAIL_PLATFORM_SES_*): %w", err)
		}
		n, err := relays.AttachPlatform(ctx, uuid.Nil)
		if err != nil {
			return fmt.Errorf("platform relay: %w", err)
		}
		logger.InfoContext(ctx, "workspaces send through the platform's Amazon SES", "region", p.Region, "workspaces_added", n)
		if p.EventsTopicARN == "" {
			logger.WarnContext(ctx, "platform relay: no events topic, so bounces and complaints are not recorded (MAILSAIL_PLATFORM_SES_EVENTS_TOPIC_ARN)")
		} else {
			logger.InfoContext(ctx, "platform relay: subscribe the SNS topic to the webhook", "url", relays.PlatformWebhookURL())
		}
	}
	domains.SetRelays(relays)
	domains.SetMailApps(mailAppSettings(cfg))
	domains.SetSPFInclude(cfg.SPFInclude)
	sender := outbound.New(dbStore, store, box, relays, outbound.NewMetrics(reg), logger,
		outbound.Options{DefaultDailyLimit: cfg.SendDailyLimit, MultiTenant: cfg.MultiTenant, Abuse: outbound.Abuse{
			NewDailyPerUser: cfg.Abuse.NewDailyPerUser, NewFor: cfg.Abuse.NewFor, AutoPause: cfg.Abuse.AutoPause,
			BounceRate: cfg.Abuse.BounceRate, ComplaintRate: cfg.Abuse.ComplaintRate, MinSent: cfg.Abuse.MinSent,
		}})
	if cfg.SystemMail.Enabled() {
		sender.SetSystemSender(cfg.SystemMail.From, provider.NewResend(provider.ResendConfig{APIKey: cfg.SystemMail.ResendKey}, "", nil))
		logger.Info("system mail goes through Resend", "from", cfg.SystemMail.From.Address)
	}
	relays.SetEventSink(sender)
	receiver.SetAutoReplier(sender)
	receiver.SetForwarder(sender)
	receiver.SetForwardLimit(cfg.ForwardDailyLimit)
	imports := importer.New(dbStore, store, box, logger)
	files := drive.New(dbStore, store, box, logger)
	cals := calendar.New(dbStore, logger)
	cards := contacts.New(dbStore)
	imports.SetTargets(cals, cards, files)
	davHandler := dav.New(dbStore, cals, cards, logger)
	mailReader := reader.New(dbStore, store)
	blocks := blocklist.New(dbStore)
	sched := itip.New(cals, sender, logger)
	sched.SetMessages(mailReader)
	receiver.SetScheduling(sched)
	pusher := push.New(dbStore, cfg.PushRelays, logger, reg)
	if vapidKey, err := push.DeriveVAPIDKey(cfg.MasterKey); err != nil {
		return fmt.Errorf("web push: %w", err)
	} else if err := pusher.SetWebPush(vapidKey, cfg.PublicURL.String()); err != nil {
		return fmt.Errorf("web push: %w", err)
	}
	receiver.SetPusher(pusher)
	if cfg.PlatformSES.Enabled() && cfg.HostedDomain != "" {
		domains.SetHostedReceiveOnly()
		sender.SetReceiveOnly(cfg.HostedDomain)
	}
	ctl := control.New(dbStore, domains, mailboxes, relays, cfg.HostedDomain, logger)
	ctl.SetStorage(store)
	recov := recovery.New(dbStore, sender, cfg.PublicURL.String(), logger)
	ctl.SetRecovery(recov)
	ctl.SetSignInLinks(authSvc)
	ctl.SetNameCheck(tenants.CheckName)
	exports := export.New(dbStore, store, logger)
	hooks := webhook.New(dbStore, box, store, logger)
	hooks.SetMailer(sender)
	receiver.SetEvents(hooks)
	sender.SetEvents(hooks)
	mailboxes.SetEvents(hooks)
	tenants.SetEvents(hooks)
	domains.SetEvents(hooks)
	snoozes := snooze.New(dbStore, logger)
	backups := backup.NewService(pool, store, cfg.MasterKey, version.Version, logger)
	backups.TempDir = os.TempDir()
	q, err := queue.New(pool, logger, reg, queue.Config{
		Register: []func(*river.Workers){
			func(w *river.Workers) { river.AddWorker(w, &domain.Worker{Service: domains}) },
			receiver.Register,
			sender.Register,
			imports.Register,
			files.Register,
			ctl.Register,
			exports.Register,
			backups.Register,
			cals.Register,
			pusher.RegisterWorkers,
			hooks.Register,
			snoozes.Register,
		},
		Periodic: append([]*river.PeriodicJob{domain.Periodic(), importer.Periodic(), drive.Periodic(), control.Periodic(), export.Periodic(), webhook.Periodic(), snooze.Periodic(), backup.Periodic()}, cals.Periodic()...),
	})
	if err != nil {
		return err
	}
	receiver.SetQueue(q)
	sender.SetQueue(q)
	imports.SetQueue(q)
	exports.SetQueue(q)
	backups.SetQueue(q)
	pusher.SetQueue(q)
	hooks.SetQueue(q)
	if err := q.Start(ctx); err != nil {
		return fmt.Errorf("start queue: %w", err)
	}

	// A nil *HTTPReceiver in the interface would not be nil.
	var inboundHTTP http.Handler
	if h := receiver.NewHTTPReceiver(cfg.SMTP.HTTPSecret, cfg.SMTP.Hostname, 0); h != nil {
		inboundHTTP = h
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
	go purgeRecoveryLinks(ctx, recov, logger)

	mail := jmap.New(dbStore, store, sender, cfg.PublicURL, logger)
	imageKey := sha256.Sum256(append([]byte("mailsail image proxy\x00"), cfg.MasterKey...))
	mail.SetImageKey(imageKey[:])
	pusher.SetAvatars(mail.MessageAvatar)
	bookingKey := sha256.Sum256(append([]byte("mailsail booking form\x00"), cfg.MasterKey...))
	bookings := booking.New(dbStore, cals, sender, tenants, cfg.PublicURL.String(), bookingKey[:], logger)
	go mail.Hub().Run(ctx)
	go mail.Maintain(ctx)

	// Every way in honours the workspace's two-step sign-in policy, so set
	// it before the mail servers start taking sign-ins.
	policies := policy.New(dbStore)
	authSvc.SetSecondFactorPolicy(policies.SecondFactor)

	imapSrv, err := startIMAP(ctx, cfg.IMAP, dbStore, mail, authSvc, logger)
	if err != nil {
		return err
	}
	submitSrv, err := startSubmission(ctx, cfg.Submission, cfg.SMTP.Hostname, mail, authSvc, logger)
	if err != nil {
		return err
	}

	deps := api.Deps{
		MailApps: mailAppSettings(cfg),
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
		InboundHTTP:    inboundHTTP,
		Sender:         sender,
		JMAP:           mail,
		Rules:          rules.New(dbStore),
		Imports:        imports,
		DAV:            davHandler,
		Calendars:      cals,
		Scheduler:      sched,
		Push:           pusher,
		Blocklist:      blocks,
		Subscriptions:  subscriptions.New(dbStore, sender, blocks, logger),
		Labels:         labels.New(dbStore),
		Contacts:       cards,
		Drive:          files,
		Exports:        exports,
		Recovery:       recov,
		Booking:        bookings,
		Webhooks:       hooks,
		Templates:      templates.New(dbStore),
	}
	if !cfg.MultiTenant {
		deps.Backups = backups
	}
	deps.Workspaces = ctl
	if cfg.ControlKey != nil {
		deps.Control = control.NewHandler(ctl, cfg.ControlKey, deps.ClientIP)
	}
	toolbox := aitools.New(dbStore, mailReader, mail, cals, sender)
	deps.AI = ai.New(dbStore, box, toolbox, logger)
	if cfg.MultiTenant {
		deps.AI.SetMultiTenant()
	}
	deps.Policy = policies
	mailboxes.SetDelegationPolicy(deps.Policy.DelegationAllowed)
	files.SetLinkPolicy(deps.Policy.LinksAllowed)
	sender.SetContentCheck(contentCheck(deps.Policy))
	deps.Vault = vault.New(dbStore, store, logger)
	go deps.Vault.Maintain(ctx)
	deps.SSO = sso.New(dbStore, box, authSvc, cfg.PublicURL, logger)
	deps.SSO.SetDirectory(mailboxes)
	deps.SSO.SetEvents(hooks)
	if cfg.MultiTenant {
		deps.SSO.SetMultiTenant()
	}
	authSvc.SetSSOPolicy(deps.SSO.Required)
	deps.Policy.SetSSOPolicy(deps.SSO.Required)
	deps.MCP = mcp.New(mcp.Options{Auth: authSvc, Tools: toolbox, Logger: logger, PublicURL: cfg.PublicURL, ClientIP: deps.ClientIP, WorkspaceHost: tenants.IsWorkspaceHost})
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
	if imapSrv != nil {
		_ = imapSrv.Close()
	}
	if submitSrv != nil {
		if serr := submitSrv.Shutdown(shutdownCtx); serr != nil {
			logger.Warn("submission shutdown", "error", serr)
		}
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

func (e *env) cmdBackup(ctx context.Context, args []string) error {
	fs := e.flags("backup")
	out := fs.String("o", "", "archive to write (- for standard output); {time} in the name becomes the backup's time")
	noObjects := fs.Bool("no-objects", false, "list stored files instead of including them")
	keep := fs.Int("keep", 0, "with {time} in the name: keep only this many of the newest archives")
	cfg, err := e.loadConfig(fs, args)
	if err != nil {
		return err
	}
	if *out == "" {
		return errors.New("usage: mailsail backup -o FILE [--no-objects] [--keep N] [--config file]")
	}
	pattern := *out
	if *keep > 0 && !strings.Contains(pattern, "{time}") {
		return errors.New("--keep needs {time} in the file name")
	}
	*out = strings.ReplaceAll(pattern, "{time}", time.Now().UTC().Format("20060102-150405"))
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	store, err := storage.Open(ctx, cfg.Storage)
	if err != nil {
		return err
	}
	var w io.Writer = e.stdout
	var f *os.File
	if *out != "-" {
		// Written beside the target and renamed, so a failed backup never
		// leaves a file that looks complete.
		if f, err = os.CreateTemp(filepath.Dir(*out), ".mailsail-backup-*"); err != nil {
			return err
		}
		defer func() { f.Close(); os.Remove(f.Name()) }()
		w = f
	}
	sum, err := backup.Write(ctx, pool, store, w, backup.Options{Version: version.Version, MasterKey: cfg.MasterKey, NoObjects: *noObjects, TempDir: os.TempDir()})
	if err != nil {
		return err
	}
	if f != nil {
		if err := f.Sync(); err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		if err := os.Rename(f.Name(), *out); err != nil {
			return err
		}
	}
	fmt.Fprintf(e.stderr, "backup: %d tables, %d rows, %d files (%d bytes)\n", sum.Tables, sum.Rows, sum.Objects, sum.Bytes)
	if *keep > 0 {
		removed, err := pruneBackups(pattern, *keep)
		if err != nil {
			return fmt.Errorf("prune old backups: %w", err)
		}
		for _, f := range removed {
			fmt.Fprintf(e.stderr, "backup: removed %s\n", f)
		}
	}
	return nil
}

// pruneBackups removes all but the newest keep archives named by pattern
// (its {time} sorts by age).
func pruneBackups(pattern string, keep int) ([]string, error) {
	dir := filepath.Dir(pattern)
	prefix, suffix, _ := strings.Cut(filepath.Base(pattern), "{time}")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, en := range entries {
		n := en.Name()
		if !en.IsDir() && strings.HasPrefix(n, prefix) && strings.HasSuffix(n, suffix) && len(n) == len(prefix)+len("20060102-150405")+len(suffix) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var removed []string
	for len(names) > keep {
		p := filepath.Join(dir, names[0])
		if err := os.Remove(p); err != nil {
			return removed, err
		}
		removed = append(removed, p)
		names = names[1:]
	}
	return removed, nil
}

func (e *env) cmdRestore(ctx context.Context, args []string) error {
	fs := e.flags("restore")
	force := fs.Bool("force", false, "replace the workspaces already in the database")
	otherKey := fs.Bool("other-key", false, "restore a backup made with another master key (its stored secrets will not open)")
	cfg, err := e.loadConfig(fs, args)
	if err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: mailsail restore [--force] [--other-key] [--config file] FILE")
	}
	f, err := os.Open(fs.Arg(0))
	if err != nil {
		return err
	}
	defer f.Close()
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	store, err := storage.Open(ctx, cfg.Storage)
	if err != nil {
		return err
	}
	h, sum, err := backup.Restore(ctx, pool, store, bufio.NewReaderSize(f, 1<<20), backup.RestoreOptions{MasterKey: cfg.MasterKey, Force: *force, OtherKey: *otherKey})
	if err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "restored the backup of %s: %d tables, %d rows, %d files\n", h.CreatedAt.Format(time.RFC3339), sum.Tables, sum.Rows, sum.Objects)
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

// purgeRecoveryLinks deletes recovery links a week after they expired, once
// a day until ctx ends.
func purgeRecoveryLinks(ctx context.Context, svc *recovery.Service, logger *slog.Logger) {
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		if n, err := svc.Cleanup(ctx); err != nil && ctx.Err() == nil {
			logger.Warn("purge recovery links", "error", err)
		} else if n > 0 {
			logger.Info("purged recovery links", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// contentCheck runs the workspace's outgoing-mail rules.
func contentCheck(p *policy.Service) outbound.ContentCheck {
	return func(ctx context.Context, tenantID uuid.UUID, m outbound.Outgoing) error {
		return p.CheckOutgoing(ctx, tenantID, policy.Outgoing(m))
	}
}
