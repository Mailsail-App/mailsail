//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/testutil"
)

func testEnv(t *testing.T, dbURL string) map[string]string {
	return map[string]string{
		"MAILSAIL_DATABASE_URL":       dbURL,
		"MAILSAIL_MASTER_KEY":         base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"MAILSAIL_STORAGE_LOCAL_PATH": t.TempDir(),
		"MAILSAIL_HTTP_ADDR":          "127.0.0.1:0",
		"MAILSAIL_SMTP_ADDR":          "127.0.0.1:0",
	}
}

func httpGet(t *testing.T, url string) (int, string) {
	t.Helper()
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// M0 acceptance: /healthz returns 200; /readyz returns 200 when healthy and
// 503 once the database is unavailable. Also covers startup auto-migration
// and graceful shutdown.
func TestServeHealthAndReadiness(t *testing.T) {
	pg := testutil.StartPostgres(t)
	vars := testEnv(t, pg.URL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	addrCh := make(chan net.Addr, 1)
	e := &env{
		getenv:   func(k string) string { return vars[k] },
		stdout:   io.Discard,
		stderr:   &stderr,
		onListen: func(a net.Addr) { addrCh <- a },
	}
	exit := make(chan int, 1)
	go func() { exit <- runEnv(ctx, []string{"serve"}, e) }()

	var base string
	select {
	case a := <-addrCh:
		base = "http://" + a.String()
	case code := <-exit:
		t.Fatalf("serve exited early with code %d: %s", code, stderr.String())
	case <-time.After(60 * time.Second):
		t.Fatal("server did not start within 60 s")
	}

	if code, body := httpGet(t, base+"/healthz"); code != 200 {
		t.Fatalf("/healthz = %d %s", code, body)
	}
	if code, body := httpGet(t, base+"/readyz"); code != 200 || !strings.Contains(body, `"database":"ok"`) || !strings.Contains(body, `"storage":"ok"`) {
		t.Fatalf("/readyz = %d %s", code, body)
	}
	if code, body := httpGet(t, base+"/metrics"); code != 200 || !strings.Contains(body, "mailsail_queue_jobs") || !strings.Contains(body, "mailsail_http_request_duration_seconds") {
		t.Fatalf("/metrics = %d, lacks expected series", code)
	}

	// The healthcheck subcommand agrees.
	hc := map[string]string{"MAILSAIL_HTTP_ADDR": strings.TrimPrefix(base, "http://")}
	if code := run(ctx, []string{"healthcheck"}, func(k string) string { return hc[k] }, io.Discard, io.Discard); code != 0 {
		t.Fatalf("healthcheck exit code = %d while ready", code)
	}

	// Take the database away.
	stopTimeout := 5 * time.Second
	if err := pg.Container.Stop(ctx, &stopTimeout); err != nil {
		t.Fatalf("stop postgres: %v", err)
	}
	if code, body := httpGet(t, base+"/readyz"); code != 503 || !strings.Contains(body, `"database":"unavailable"`) {
		t.Fatalf("/readyz with database down = %d %s, want 503", code, body)
	}
	if code, _ := httpGet(t, base+"/healthz"); code != 200 {
		t.Fatalf("/healthz with database down = %d, want 200 (liveness is independent)", code)
	}
	if code := run(ctx, []string{"healthcheck"}, func(k string) string { return hc[k] }, io.Discard, io.Discard); code != 1 {
		t.Fatalf("healthcheck exit code = %d while unready, want 1", code)
	}

	// SIGTERM equivalent: clean exit.
	cancel()
	select {
	case code := <-exit:
		if code != 0 {
			t.Fatalf("serve exit code = %d on shutdown: %s", code, stderr.String())
		}
	case <-time.After(40 * time.Second):
		t.Fatal("serve did not shut down within 40 s")
	}
}

// M0 acceptance: `mailsail migrate up` succeeds on an empty database and
// again on the migrated one.
func TestMigrateCommand(t *testing.T) {
	pg := testutil.StartPostgres(t)
	vars := testEnv(t, pg.URL)

	code, stdout, stderr := runCmd(t, vars, "migrate", "status")
	if code != 0 || !strings.Contains(stdout, "pending") || strings.Contains(stdout, "applied") {
		t.Fatalf("status on empty db: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	for i := 1; i <= 3; i++ {
		code, stdout, stderr := runCmd(t, vars, "migrate", "up")
		if code != 0 || !strings.Contains(stdout, "up to date") {
			t.Fatalf("migrate up #%d: code=%d stdout=%q stderr=%q", i, code, stdout, stderr)
		}
	}
	code, stdout, stderr = runCmd(t, vars, "migrate", "status")
	if code != 0 || !strings.Contains(stdout, "applied") || strings.Contains(stdout, "pending") {
		t.Fatalf("status after migrate: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestServeFailsFastWhenDatabaseIsUnreachable(t *testing.T) {
	vars := testEnv(t, "postgres://u:hunter2@127.0.0.1:1/x?connect_timeout=2")
	code, _, stderr := runCmd(t, vars, "serve")
	if code != 1 || !strings.Contains(stderr, "connect to database") {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if strings.Contains(stderr, "hunter2") {
		t.Fatalf("stderr leaks the database password: %s", stderr)
	}
}

func TestBackupCommands(t *testing.T) {
	src := testEnv(t, testutil.StartPostgres(t).URL)
	if code, _, stderr := runCmd(t, src, "migrate", "up"); code != 0 {
		t.Fatal(stderr)
	}
	out := filepath.Join(t.TempDir(), "mailsail.backup")
	code, _, stderr := runCmd(t, src, "backup", "-o", out)
	if code != 0 || !strings.Contains(stderr, "tables") {
		t.Fatalf("backup: %d %s", code, stderr)
	}
	// Named by time, the oldest pruned.
	dir := t.TempDir()
	for _, old := range []string{"m-20200101-000000.tar.gz", "m-20200102-000000.tar.gz", "m-20200103-000000.tar.gz", "m-other.tar.gz"} {
		_ = os.WriteFile(filepath.Join(dir, old), nil, 0o600)
	}
	if code, _, stderr := runCmd(t, src, "backup", "-o", filepath.Join(dir, "m-{time}.tar.gz"), "--keep", "2"); code != 0 || strings.Count(stderr, "removed") != 2 {
		t.Fatalf("keep: %d %s", code, stderr)
	}
	left, _ := os.ReadDir(dir)
	if len(left) != 3 || left[0].Name() != "m-20200103-000000.tar.gz" || left[2].Name() != "m-other.tar.gz" {
		t.Errorf("%v", left)
	}
	if code, _, _ := runCmd(t, src, "backup", "-o", filepath.Join(dir, "plain.tar.gz"), "--keep", "2"); code == 0 {
		t.Error("--keep without {time} accepted")
	}
	if code, _, _ := runCmd(t, src, "backup"); code == 0 {
		t.Error("backup without -o succeeded")
	}
	if code, _, _ := runCmd(t, src, "backup", "-o", "/no/such/dir/x"); code == 0 {
		t.Error("backup to a missing directory succeeded")
	}
	dst := testEnv(t, testutil.StartPostgres(t).URL)
	code, stdout, stderr := runCmd(t, dst, "restore", out)
	if code != 0 || !strings.Contains(stdout, "restored the backup") {
		t.Fatalf("restore: %d %s %s", code, stdout, stderr)
	}
	if code, _, _ := runCmd(t, dst, "restore"); code == 0 {
		t.Error("restore without a file succeeded")
	}
	other := testEnv(t, dst["MAILSAIL_DATABASE_URL"])
	other["MAILSAIL_MASTER_KEY"] = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	if code, _, stderr := runCmd(t, other, "restore", out); code == 0 || !strings.Contains(stderr, "another master key") {
		t.Errorf("other key: %d %s", code, stderr)
	}
	if code, _, _ := runCmd(t, other, "restore", "--other-key", out); code != 0 {
		t.Error("--other-key refused")
	}
	if code, _, _ := runCmd(t, dst, "restore", "/no/such/file"); code == 0 {
		t.Error("restore of a missing file succeeded")
	}
}
