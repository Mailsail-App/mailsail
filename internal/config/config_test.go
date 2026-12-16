package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var testKey = base64.StdEncoding.EncodeToString(make([]byte, MasterKeySize))

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func minimalEnv() map[string]string {
	return map[string]string{
		"MAILSAIL_DATABASE_URL":       "postgres://u:p@localhost:5432/mailsail",
		"MAILSAIL_MASTER_KEY":         testKey,
		"MAILSAIL_STORAGE_LOCAL_PATH": "/data/blobs",
	}
}

func problems(t *testing.T, err error) string {
	t.Helper()
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error = %v, want *ValidationError", err)
	}
	return ve.Error()
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(envOf(minimalEnv()), "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPAddr != ":8080" || !cfg.AutoMigrate || cfg.MultiTenant ||
		cfg.LogLevel != slog.LevelInfo || cfg.LogFormat != "json" ||
		cfg.Storage.Kind != StorageLocal || cfg.Storage.LocalPath != "/data/blobs" ||
		len(cfg.MasterKey) != MasterKeySize {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

// M0 acceptance: a missing required setting stops startup and the error
// names exactly what is missing.
func TestLoadReportsEveryMissingRequiredSetting(t *testing.T) {
	_, err := Load(envOf(nil), "")
	msg := problems(t, err)
	for _, want := range []string{"MAILSAIL_DATABASE_URL", "MAILSAIL_MASTER_KEY", "MAILSAIL_STORAGE_LOCAL_PATH"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error does not name %s:\n%s", want, msg)
		}
	}
}

func TestLoadEachRequiredSettingIndividually(t *testing.T) {
	for _, missing := range []string{"MAILSAIL_DATABASE_URL", "MAILSAIL_MASTER_KEY", "MAILSAIL_STORAGE_LOCAL_PATH"} {
		env := minimalEnv()
		delete(env, missing)
		msg := problems(t, func() error { _, err := Load(envOf(env), ""); return err }())
		if !strings.Contains(msg, missing) || !strings.Contains(msg, "is required but not set") {
			t.Errorf("missing %s: unhelpful error:\n%s", missing, msg)
		}
		if n := strings.Count(msg, "\n  - "); n != 1 {
			t.Errorf("missing %s: %d problems reported, want 1:\n%s", missing, n, msg)
		}
	}
}

func TestLoadS3RequiresItsSettings(t *testing.T) {
	env := minimalEnv()
	env["MAILSAIL_STORAGE_KIND"] = "s3"
	msg := problems(t, func() error { _, err := Load(envOf(env), ""); return err }())
	for _, want := range []string{"MAILSAIL_STORAGE_S3_ENDPOINT", "MAILSAIL_STORAGE_S3_BUCKET", "MAILSAIL_STORAGE_S3_ACCESS_KEY_ID", "MAILSAIL_STORAGE_S3_SECRET_ACCESS_KEY"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error does not name %s:\n%s", want, msg)
		}
	}

	env["MAILSAIL_STORAGE_S3_ENDPOINT"] = "http://minio:9000"
	env["MAILSAIL_STORAGE_S3_BUCKET"] = "mailsail"
	env["MAILSAIL_STORAGE_S3_ACCESS_KEY_ID"] = "id"
	env["MAILSAIL_STORAGE_S3_SECRET_ACCESS_KEY"] = "secret"
	env["MAILSAIL_STORAGE_S3_PATH_STYLE"] = "true"
	cfg, err := Load(envOf(env), "")
	if err != nil {
		t.Fatal(err)
	}
	if s := cfg.Storage.S3; s.Region != "us-east-1" || !s.PathStyle || s.CreateBucket || s.Bucket != "mailsail" {
		t.Fatalf("unexpected S3 config: %+v", s)
	}
}

func TestLoadInvalidValues(t *testing.T) {
	cases := []struct {
		name, env, value, want string
	}{
		{"database scheme", "MAILSAIL_DATABASE_URL", "mysql://secretpw@h/db", "must be a postgres:// URL"},
		{"short key", "MAILSAIL_MASTER_KEY", base64.StdEncoding.EncodeToString([]byte("short")), "must be 32 random bytes"},
		{"key not base64", "MAILSAIL_MASTER_KEY", "!!!not-base64!!!", "must be 32 random bytes"},
		{"bool", "MAILSAIL_AUTO_MIGRATE", "maybe", "must be true or false"},
		{"log level", "MAILSAIL_LOG_LEVEL", "loud", "must be one of debug"},
		{"log format", "MAILSAIL_LOG_FORMAT", "xml", "must be one of json, text"},
		{"storage kind", "MAILSAIL_STORAGE_KIND", "ftp", "must be one of local, s3"},
		{"public URL scheme", "MAILSAIL_PUBLIC_URL", "mail.example.com", "must be an http:// or https:// URL"},
		{"public URL path", "MAILSAIL_PUBLIC_URL", "https://example.com/mail", "without a path"},
		{"trusted proxies", "MAILSAIL_TRUSTED_PROXIES", "10.0.0.0/8, not-an-ip", "comma-separated list of IP addresses"},
		{"smtp addr", "MAILSAIL_SMTP_ADDR", "2525", "must be host:port"},
		{"short inbound secret", "MAILSAIL_INBOUND_HTTP_SECRET", "too-short", "at least 32 characters"},
		{"smtp tls half", "MAILSAIL_SMTP_TLS_CERT_FILE", "/tls/cert.pem", "set both the certificate and the key file"},
		{"imap addr", "MAILSAIL_IMAP_ADDR", "143", "must be host:port"},
		{"imap without tls", "MAILSAIL_IMAP_ADDR", ":143", "needs a certificate for STARTTLS"},
		{"imaps without tls", "MAILSAIL_IMAP_TLS_ADDR", ":993", "needs a certificate"},
		{"imap tls half", "MAILSAIL_IMAP_TLS_CERT_FILE", "/tls/cert.pem", "set both the certificate and the key file"},
		{"submission addr", "MAILSAIL_SUBMISSION_ADDR", "587", "must be host:port"},
		{"submission without tls", "MAILSAIL_SUBMISSION_ADDR", ":587", "needs a certificate for STARTTLS"},
		{"submissions without tls", "MAILSAIL_SUBMISSION_TLS_ADDR", ":465", "needs a certificate"},
		{"submission tls half", "MAILSAIL_SUBMISSION_TLS_CERT_FILE", "/tls/cert.pem", "set both the certificate and the key file"},
		{"imap conns", "MAILSAIL_IMAP_MAX_CONNS_PER_USER", "0", "must be a positive number"},
		{"daily limit", "MAILSAIL_SEND_DAILY_LIMIT", "lots", "whole number of recipients"},
		{"negative daily limit", "MAILSAIL_SEND_DAILY_LIMIT", "-5", "whole number of recipients"},
		{"new user cap", "MAILSAIL_SEND_NEW_DAILY_PER_USER", "many", "whole number"},
		{"short control key", "MAILSAIL_CONTROL_KEY", "c2hvcnQ=", "at least 32 random bytes"},
		{"control key file", "MAILSAIL_CONTROL_KEY_FILE", "/no/such/file", "cannot be read"},
		{"hosted domain", "MAILSAIL_HOSTED_DOMAIN", "not a domain", "must be a domain name"},
		{"billing URL scheme", "MAILSAIL_BILLING_URL", "mailsail.app/billing", "must be an http(s) address"},
		{"billing URL query", "MAILSAIL_BILLING_URL", "https://mailsail.app/billing?x=1", "without a query"},
		{"billing URL without key", "MAILSAIL_BILLING_URL", "https://mailsail.app/billing", "needs MAILSAIL_CONTROL_KEY"},
		{"system mail without key", "MAILSAIL_SYSTEM_MAIL_FROM", "no-reply@mailsail.app", "needs MAILSAIL_SYSTEM_MAIL_RESEND_KEY"},
		{"system mail without from", "MAILSAIL_SYSTEM_MAIL_RESEND_KEY", "re_123", "needs MAILSAIL_SYSTEM_MAIL_FROM"},
		{"platform relay on a single workspace", "MAILSAIL_PLATFORM_SES_REGION", "us-east-1", "is for hosted servers"},
		{"bounce rate", "MAILSAIL_SEND_PAUSE_BOUNCE_RATE", "150%", "rate between 0 and 1"},
		{"complaint rate", "MAILSAIL_SEND_PAUSE_COMPLAINT_RATE", "x", "rate between 0 and 1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := minimalEnv()
			env[tc.env] = tc.value
			_, err := Load(envOf(env), "")
			msg := problems(t, err)
			if !strings.Contains(msg, tc.env) || !strings.Contains(msg, tc.want) {
				t.Errorf("error = %s", msg)
			}
			if strings.Contains(msg, "secretpw") || strings.Contains(msg, tc.value) && tc.env == "MAILSAIL_MASTER_KEY" {
				t.Errorf("error leaks a secret value: %s", msg)
			}
		})
	}
}

func TestLoadInvalidS3Endpoint(t *testing.T) {
	env := minimalEnv()
	env["MAILSAIL_STORAGE_KIND"] = "s3"
	env["MAILSAIL_STORAGE_S3_ENDPOINT"] = "minio:9000"
	env["MAILSAIL_STORAGE_S3_BUCKET"] = "b"
	env["MAILSAIL_STORAGE_S3_ACCESS_KEY_ID"] = "id"
	env["MAILSAIL_STORAGE_S3_SECRET_ACCESS_KEY"] = "secret"
	_, err := Load(envOf(env), "")
	if msg := problems(t, err); !strings.Contains(msg, "must be an http:// or https:// URL") {
		t.Errorf("error = %s", msg)
	}
}

func TestLoadFileAndEnvPrecedence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mailsail.yaml")
	yaml := `
http:
  addr: ":9999"
database:
  url: postgres://file@localhost/db
master_key: ` + testKey + `
multi_tenant: true
log:
  level: debug
  format: text
storage:
  kind: local
  local:
    path: /from/file
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(envOf(nil), path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPAddr != ":9999" || !cfg.MultiTenant || cfg.LogLevel != slog.LevelDebug ||
		cfg.LogFormat != "text" || cfg.Storage.LocalPath != "/from/file" {
		t.Fatalf("file values not applied: %+v", cfg)
	}

	// Environment overrides the file; the file path may come from the env too.
	cfg, err = Load(envOf(map[string]string{
		EnvConfigFile:                 path,
		"MAILSAIL_HTTP_ADDR":          ":7777",
		"MAILSAIL_STORAGE_LOCAL_PATH": "/from/env",
		"MAILSAIL_MULTI_TENANT":       "false",
	}), "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPAddr != ":7777" || cfg.Storage.LocalPath != "/from/env" || cfg.MultiTenant {
		t.Fatalf("env did not override file: %+v", cfg)
	}
}

func TestLoadFileErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(envOf(minimalEnv()), filepath.Join(dir, "missing.yaml")); err == nil || !strings.Contains(err.Error(), "read config file") {
		t.Errorf("missing file: err = %v", err)
	}

	typo := filepath.Join(dir, "typo.yaml")
	if err := os.WriteFile(typo, []byte("databse:\n  url: x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(envOf(minimalEnv()), typo); err == nil || !strings.Contains(err.Error(), "databse") {
		t.Errorf("unknown key: err = %v", err)
	}

	empty := filepath.Join(dir, "empty.yaml")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(envOf(minimalEnv()), empty); err != nil {
		t.Errorf("empty file should be accepted: %v", err)
	}
}

func TestLoadMasterKeyFile(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "master.key")
	if err := os.WriteFile(keyFile, []byte(testKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := minimalEnv()
	delete(env, "MAILSAIL_MASTER_KEY")
	env["MAILSAIL_MASTER_KEY_FILE"] = keyFile
	cfg, err := Load(envOf(env), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.MasterKey) != MasterKeySize {
		t.Fatalf("key length = %d", len(cfg.MasterKey))
	}

	env["MAILSAIL_MASTER_KEY_FILE"] = filepath.Join(dir, "nope.key")
	_, err = Load(envOf(env), "")
	if msg := problems(t, err); !strings.Contains(msg, "MAILSAIL_MASTER_KEY_FILE") || !strings.Contains(msg, "cannot be read") {
		t.Errorf("error = %s", msg)
	}
}

func TestLoadPublicURLAndProxies(t *testing.T) {
	cfg, err := Load(envOf(minimalEnv()), "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PublicURL.String() != "http://localhost:8080" || cfg.MailHost != "localhost" || len(cfg.TrustedProxies) != 0 {
		t.Fatalf("defaults: %s %q %v", cfg.PublicURL, cfg.MailHost, cfg.TrustedProxies)
	}

	env := minimalEnv()
	env["MAILSAIL_PUBLIC_URL"] = "https://Mail.Example.com:8443/"
	env["MAILSAIL_TRUSTED_PROXIES"] = "10.0.0.0/8, 192.168.1.5 ,, fd00::/8"
	if cfg, err = Load(envOf(env), ""); err != nil {
		t.Fatal(err)
	}
	// The mail host follows the public host unless set, without the port.
	if cfg.PublicURL.Scheme != "https" || cfg.PublicURL.Path != "" || cfg.MailHost != "mail.example.com" {
		t.Errorf("public URL %s, mail host %q", cfg.PublicURL, cfg.MailHost)
	}
	want := []string{"10.0.0.0/8", "192.168.1.5/32", "fd00::/8"}
	if len(cfg.TrustedProxies) != len(want) {
		t.Fatalf("trusted proxies = %v", cfg.TrustedProxies)
	}
	for i, w := range want {
		if cfg.TrustedProxies[i].String() != w {
			t.Errorf("trusted proxy %d = %s, want %s", i, cfg.TrustedProxies[i], w)
		}
	}

	env["MAILSAIL_MAIL_HOST"] = "MX.Example.com"
	if cfg, err = Load(envOf(env), ""); err != nil || cfg.MailHost != "mx.example.com" {
		t.Errorf("mail host = %q, %v", cfg.MailHost, err)
	}
}

func TestLoadSMTP(t *testing.T) {
	env := minimalEnv()
	env["MAILSAIL_PUBLIC_URL"] = "https://Mail.Example.com"
	cfg, err := Load(envOf(env), "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SMTP.Addr != ":2525" || cfg.SMTP.Hostname != "mail.example.com" || cfg.SMTP.TLSCertFile != "" {
		t.Errorf("defaults: %+v", cfg.SMTP)
	}
	env["MAILSAIL_SMTP_ADDR"] = "off"
	env["MAILSAIL_SMTP_HOSTNAME"] = "MX1.Example.com"
	env["MAILSAIL_SMTP_TLS_CERT_FILE"] = "/tls/cert.pem"
	env["MAILSAIL_SMTP_TLS_KEY_FILE"] = "/tls/key.pem"
	env["MAILSAIL_INBOUND_HTTP_SECRET"] = strings.Repeat("s", 32)
	if cfg, err = Load(envOf(env), ""); err != nil {
		t.Fatal(err)
	}
	if cfg.SMTP.HTTPSecret != strings.Repeat("s", 32) {
		t.Errorf("inbound secret %q", cfg.SMTP.HTTPSecret)
	}
	if cfg.SMTP.Addr != "" || cfg.SMTP.Hostname != "mx1.example.com" || cfg.SMTP.TLSKeyFile != "/tls/key.pem" {
		t.Errorf("overrides: %+v", cfg.SMTP)
	}
}

func TestLoadIMAP(t *testing.T) {
	env := minimalEnv()
	cfg, err := Load(envOf(env), "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.IMAP.Addr != "" || cfg.IMAP.TLSAddr != "" || cfg.IMAP.MaxConnsPerUser != 20 || cfg.IMAP.InsecureAuth {
		t.Errorf("defaults: %+v", cfg.IMAP)
	}
	// The SMTP certificate serves IMAP too, unless IMAP has its own.
	env["MAILSAIL_SMTP_TLS_CERT_FILE"] = "/tls/cert.pem"
	env["MAILSAIL_SMTP_TLS_KEY_FILE"] = "/tls/key.pem"
	env["MAILSAIL_IMAP_ADDR"] = ":143"
	env["MAILSAIL_IMAP_TLS_ADDR"] = ":993"
	env["MAILSAIL_IMAP_MAX_CONNS_PER_USER"] = "5"
	if cfg, err = Load(envOf(env), ""); err != nil {
		t.Fatal(err)
	}
	if cfg.IMAP.Addr != ":143" || cfg.IMAP.TLSAddr != ":993" || cfg.IMAP.TLSCertFile != "/tls/cert.pem" || cfg.IMAP.MaxConnsPerUser != 5 {
		t.Errorf("with SMTP certificate: %+v", cfg.IMAP)
	}
	env["MAILSAIL_IMAP_TLS_CERT_FILE"] = "/imap/cert.pem"
	env["MAILSAIL_IMAP_TLS_KEY_FILE"] = "/imap/key.pem"
	if cfg, err = Load(envOf(env), ""); err != nil || cfg.IMAP.TLSKeyFile != "/imap/key.pem" {
		t.Errorf("own certificate: %+v %v", cfg.IMAP, err)
	}
	// Behind a TLS proxy: plain sign-in, no certificate.
	env = minimalEnv()
	env["MAILSAIL_IMAP_ADDR"] = "127.0.0.1:1143"
	env["MAILSAIL_IMAP_INSECURE_AUTH"] = "true"
	if cfg, err = Load(envOf(env), ""); err != nil || !cfg.IMAP.InsecureAuth || cfg.IMAP.Addr != "127.0.0.1:1143" {
		t.Errorf("insecure: %+v %v", cfg.IMAP, err)
	}
	env["MAILSAIL_IMAP_ADDR"] = "off"
	if cfg, err = Load(envOf(env), ""); err != nil || cfg.IMAP.Addr != "" {
		t.Errorf("off: %+v %v", cfg.IMAP, err)
	}
}

func TestLoadSubmission(t *testing.T) {
	env := minimalEnv()
	cfg, err := Load(envOf(env), "")
	if err != nil || cfg.Submission.Addr != "" || cfg.Submission.TLSAddr != "" {
		t.Fatalf("defaults: %+v %v", cfg.Submission, err)
	}
	// The certificate comes from IMAP, which takes it from SMTP.
	env["MAILSAIL_SMTP_TLS_CERT_FILE"] = "/tls/cert.pem"
	env["MAILSAIL_SMTP_TLS_KEY_FILE"] = "/tls/key.pem"
	env["MAILSAIL_SUBMISSION_ADDR"] = ":587"
	env["MAILSAIL_SUBMISSION_TLS_ADDR"] = ":465"
	if cfg, err = Load(envOf(env), ""); err != nil || cfg.Submission.TLSCertFile != "/tls/cert.pem" || cfg.Submission.Addr != ":587" {
		t.Errorf("from SMTP: %+v %v", cfg.Submission, err)
	}
	env["MAILSAIL_IMAP_TLS_CERT_FILE"] = "/imap/cert.pem"
	env["MAILSAIL_IMAP_TLS_KEY_FILE"] = "/imap/key.pem"
	if cfg, err = Load(envOf(env), ""); err != nil || cfg.Submission.TLSKeyFile != "/imap/key.pem" {
		t.Errorf("from IMAP: %+v %v", cfg.Submission, err)
	}
	env["MAILSAIL_SUBMISSION_TLS_CERT_FILE"] = "/sub/cert.pem"
	env["MAILSAIL_SUBMISSION_TLS_KEY_FILE"] = "/sub/key.pem"
	if cfg, err = Load(envOf(env), ""); err != nil || cfg.Submission.TLSCertFile != "/sub/cert.pem" {
		t.Errorf("own: %+v %v", cfg.Submission, err)
	}
	env = minimalEnv()
	env["MAILSAIL_SUBMISSION_ADDR"] = "127.0.0.1:1587"
	env["MAILSAIL_SUBMISSION_INSECURE_AUTH"] = "true"
	if cfg, err = Load(envOf(env), ""); err != nil || !cfg.Submission.InsecureAuth {
		t.Errorf("insecure: %+v %v", cfg.Submission, err)
	}
}

func TestLoadSendDailyLimit(t *testing.T) {
	env := minimalEnv()
	cfg, err := Load(envOf(env), "")
	if err != nil || cfg.SendDailyLimit != 0 {
		t.Fatalf("default: %d %v", cfg.SendDailyLimit, err)
	}
	env["MAILSAIL_SEND_DAILY_LIMIT"] = "2000"
	if cfg, err = Load(envOf(env), ""); err != nil || cfg.SendDailyLimit != 2000 {
		t.Fatalf("env: %d %v", cfg.SendDailyLimit, err)
	}
	path := filepath.Join(t.TempDir(), "mailsail.yaml")
	if err := os.WriteFile(path, []byte("send:\n  daily_limit: 300\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, err = Load(envOf(minimalEnv()), path); err != nil || cfg.SendDailyLimit != 300 {
		t.Fatalf("file: %d %v", cfg.SendDailyLimit, err)
	}
}

func TestLoadPushRelays(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  []string
		fails bool
	}{
		{"", []string{DefaultPushRelay}, false},
		{"off", nil, false},
		{"https://push.example.com/, http://127.0.0.1:9000", []string{"https://push.example.com", "http://127.0.0.1:9000"}, false},
		{"http://push.example.com", nil, true},
		{"https://push.example.com/?x=1", nil, true},
	} {
		t.Run(tc.value, func(t *testing.T) {
			env := minimalEnv()
			if tc.value != "" {
				env["MAILSAIL_PUSH_RELAYS"] = tc.value
			}
			cfg, err := Load(envOf(env), "")
			if tc.fails {
				if err == nil || !strings.Contains(err.Error(), "push.relays") {
					t.Fatalf("want a push.relays error, got %v", err)
				}
				return
			}
			if err != nil || !slices.Equal(cfg.PushRelays, tc.want) {
				t.Fatalf("relays %v, %v", cfg.PushRelays, err)
			}
		})
	}
}

func TestLoadAbuseLimits(t *testing.T) {
	env := minimalEnv()
	cfg, err := Load(envOf(env), "")
	if err != nil || cfg.Abuse.NewDailyPerUser != 0 || cfg.Abuse.AutoPause {
		t.Fatalf("self-hosted: %+v %v", cfg.Abuse, err)
	}
	env["MAILSAIL_MULTI_TENANT"] = "true"
	cfg, err = Load(envOf(env), "")
	want := Abuse{NewDailyPerUser: 50, NewFor: 7 * 24 * time.Hour, AutoPause: true, BounceRate: 0.05, ComplaintRate: 0.001, MinSent: 200}
	if err != nil || cfg.Abuse != want {
		t.Fatalf("multi-tenant: %+v %v", cfg.Abuse, err)
	}
	env["MAILSAIL_SEND_PAUSE_BOUNCE_RATE"] = "3%"
	env["MAILSAIL_SEND_NEW_DAYS"] = "14"
	env["MAILSAIL_SEND_AUTO_PAUSE"] = "false"
	cfg, err = Load(envOf(env), "")
	if err != nil || cfg.Abuse.BounceRate != 0.03 || cfg.Abuse.NewFor != 14*24*time.Hour || cfg.Abuse.AutoPause {
		t.Fatalf("set: %+v %v", cfg.Abuse, err)
	}
}

func TestLoadControlPlane(t *testing.T) {
	env := minimalEnv()
	cfg, err := Load(envOf(env), "")
	if err != nil || cfg.ControlKey != nil || cfg.HostedDomain != "" {
		t.Fatalf("default: %v %q %v", cfg.ControlKey, cfg.HostedDomain, err)
	}
	env["MAILSAIL_CONTROL_KEY"] = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	env["MAILSAIL_HOSTED_DOMAIN"] = "Mailsail.Email"
	cfg, err = Load(envOf(env), "")
	if err != nil || len(cfg.ControlKey) != 32 || cfg.HostedDomain != "mailsail.email" || cfg.BillingURL != "" {
		t.Fatalf("set: %d %q %v", len(cfg.ControlKey), cfg.HostedDomain, err)
	}
	env["MAILSAIL_BILLING_URL"] = "https://mailsail.app/billing"
	if cfg, err = Load(envOf(env), ""); err != nil || cfg.BillingURL != "https://mailsail.app/billing" {
		t.Fatalf("billing: %q %v", cfg.BillingURL, err)
	}
}

func TestPlatformSES(t *testing.T) {
	env := minimalEnv()
	env["MAILSAIL_MULTI_TENANT"] = "true"
	cfg, err := Load(envOf(env), "")
	if err != nil || cfg.PlatformSES.Enabled() {
		t.Fatalf("default: %v", err)
	}
	env["MAILSAIL_PLATFORM_SES_REGION"] = "us-east-1"
	env["MAILSAIL_PLATFORM_SES_ACCESS_KEY_ID"] = "AKIATEST"
	if _, err := Load(envOf(env), ""); err == nil || !strings.Contains(err.Error(), "SECRET_ACCESS_KEY together") {
		t.Fatalf("no secret: %v", err)
	}
	secret := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(secret, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env["MAILSAIL_PLATFORM_SES_SECRET_ACCESS_KEY_FILE"] = secret
	cfg, err = Load(envOf(env), "")
	if err != nil || cfg.PlatformSES != (PlatformSES{Region: "us-east-1", AccessKeyID: "AKIATEST", SecretAccessKey: "s3cret"}) {
		t.Fatalf("set: %v", err)
	}
	env["MAILSAIL_PLATFORM_SES_CONFIGURATION_SET"] = "mailsail"
	if _, err := Load(envOf(env), ""); err == nil || !strings.Contains(err.Error(), "or neither") {
		t.Fatalf("set without topic: %v", err)
	}
}

func TestSystemMail(t *testing.T) {
	env := minimalEnv()
	cfg, err := Load(envOf(env), "")
	if err != nil || cfg.SystemMail.Enabled() {
		t.Fatalf("default: %+v %v", cfg.SystemMail, err)
	}
	env["MAILSAIL_SYSTEM_MAIL_FROM"] = "Mailsail <No-Reply@Mailsail.app>"
	env["MAILSAIL_SYSTEM_MAIL_RESEND_KEY"] = "re_123"
	cfg, err = Load(envOf(env), "")
	if err != nil || !cfg.SystemMail.Enabled() || cfg.SystemMail.From.String() != `"Mailsail" <no-reply@mailsail.app>` || cfg.SystemMail.ResendKey != "re_123" {
		t.Fatalf("set: %+v %v", cfg.SystemMail, err)
	}
	env["MAILSAIL_SYSTEM_MAIL_FROM"] = "not an address"
	if _, err := Load(envOf(env), ""); err == nil || !strings.Contains(err.Error(), "must be an address") {
		t.Fatalf("bad from: %v", err)
	}
}

func TestLoadClientHost(t *testing.T) {
	env := minimalEnv()
	cfg, err := Load(envOf(env), "")
	if err != nil || cfg.ClientHost == "" || cfg.ClientHost != cfg.SMTP.Hostname {
		t.Fatalf("default %q (SMTP %q) %v", cfg.ClientHost, cfg.SMTP.Hostname, err)
	}
	env["MAILSAIL_SMTP_HOSTNAME"] = "mx.example.com"
	if cfg, _ = Load(envOf(env), ""); cfg.ClientHost != "mx.example.com" {
		t.Errorf("from SMTP: %q", cfg.ClientHost)
	}
	env["MAILSAIL_CLIENT_HOST"] = "IMAP.Example.com"
	if cfg, _ = Load(envOf(env), ""); cfg.ClientHost != "imap.example.com" {
		t.Errorf("own: %q", cfg.ClientHost)
	}
}
