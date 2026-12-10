package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mailsail-app/mailsail/internal/config"
)

func runCmd(t *testing.T, env map[string]string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = run(context.Background(), args, func(k string) string { return env[k] }, &out, &errb)
	return code, out.String(), errb.String()
}

// M0 acceptance: with required configuration missing the process refuses to
// start and says which settings are missing.
func TestServeRefusesToStartWithoutRequiredConfig(t *testing.T) {
	for _, cmd := range [][]string{{"serve"}, {"migrate", "up"}, {"migrate", "status"}} {
		code, _, stderr := runCmd(t, nil, cmd...)
		if code != 1 {
			t.Errorf("%v: exit code = %d, want 1", cmd, code)
		}
		for _, want := range []string{"MAILSAIL_DATABASE_URL", "MAILSAIL_MASTER_KEY", "MAILSAIL_STORAGE_LOCAL_PATH", "is required but not set"} {
			if !strings.Contains(stderr, want) {
				t.Errorf("%v: stderr does not mention %q:\n%s", cmd, want, stderr)
			}
		}
	}
}

func TestUsageAndUnknownCommands(t *testing.T) {
	if code, _, stderr := runCmd(t, nil); code != 2 || !strings.Contains(stderr, "Usage: mailsail") {
		t.Errorf("no args: code=%d stderr=%q", code, stderr)
	}
	if code, _, stderr := runCmd(t, nil, "frobnicate"); code != 2 || !strings.Contains(stderr, `unknown command "frobnicate"`) {
		t.Errorf("unknown: code=%d stderr=%q", code, stderr)
	}
	if code, stdout, _ := runCmd(t, nil, "help"); code != 0 || !strings.Contains(stdout, "migrate up") {
		t.Errorf("help: code=%d stdout=%q", code, stdout)
	}
	if code, stdout, _ := runCmd(t, nil, "version"); code != 0 || strings.TrimSpace(stdout) == "" {
		t.Errorf("version: code=%d stdout=%q", code, stdout)
	}
	if code, _, stderr := runCmd(t, nil, "migrate", "sideways"); code != 1 || !strings.Contains(stderr, "usage: mailsail migrate") {
		t.Errorf("migrate sideways: code=%d stderr=%q", code, stderr)
	}
	if code, _, stderr := runCmd(t, nil, "admin"); code != 1 || !strings.Contains(stderr, "usage: mailsail admin genkey") {
		t.Errorf("admin: code=%d stderr=%q", code, stderr)
	}
	if code, _, _ := runCmd(t, nil, "serve", "--no-such-flag"); code != 1 && code != 2 {
		t.Errorf("bad flag: code=%d", code)
	}
}

func TestGenkey(t *testing.T) {
	code, stdout, _ := runCmd(t, nil, "admin", "genkey")
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(stdout))
	if err != nil || len(raw) != config.MasterKeySize {
		t.Fatalf("genkey output is not a %d-byte base64 key: %q", config.MasterKeySize, stdout)
	}
	if _, again, _ := runCmd(t, nil, "admin", "genkey"); again == stdout {
		t.Fatal("two generated keys are identical")
	}

	// The generated key is accepted by the config loader.
	path := filepath.Join(t.TempDir(), "secrets", "master.key")
	if code, _, stderr := runCmd(t, nil, "admin", "genkey", "--out", path); code != 0 {
		t.Fatalf("genkey --out: %s", stderr)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("key file mode = %v, want 0600", st.Mode().Perm())
	}
	before, _ := os.ReadFile(path)
	if _, err := config.Load(func(k string) string {
		return map[string]string{
			"MAILSAIL_DATABASE_URL":       "postgres://localhost/x",
			"MAILSAIL_MASTER_KEY_FILE":    path,
			"MAILSAIL_STORAGE_LOCAL_PATH": "/tmp/x",
		}[k]
	}, ""); err != nil {
		t.Fatalf("generated key rejected: %v", err)
	}

	// An existing key is never overwritten.
	if code, _, stderr := runCmd(t, nil, "admin", "genkey", "--out", path); code != 1 || !strings.Contains(stderr, "refusing to overwrite") {
		t.Errorf("overwrite: code=%d stderr=%q", code, stderr)
	}
	if code, _, _ := runCmd(t, nil, "admin", "genkey", "--out", path, "--if-missing"); code != 0 {
		t.Errorf("--if-missing on existing file: code=%d", code)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Fatal("existing key was modified")
	}
}

func TestHealthcheck(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			t.Errorf("probed %s, want /readyz", r.URL.Path)
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")

	if code, _, stderr := runCmd(t, map[string]string{"MAILSAIL_HTTP_ADDR": addr}, "healthcheck"); code != 0 {
		t.Fatalf("healthy server: code=%d stderr=%q", code, stderr)
	}
	if code, _, stderr := runCmd(t, nil, "healthcheck", "--url", srv.URL+"/readyz"); code != 0 {
		t.Fatalf("--url: code=%d stderr=%q", code, stderr)
	}
	status = http.StatusServiceUnavailable
	if code, _, stderr := runCmd(t, map[string]string{"MAILSAIL_HTTP_ADDR": addr}, "healthcheck"); code != 1 || !strings.Contains(stderr, "503") {
		t.Fatalf("unready server: code=%d stderr=%q", code, stderr)
	}
	srv.Close()
	if code, _, _ := runCmd(t, map[string]string{"MAILSAIL_HTTP_ADDR": addr}, "healthcheck"); code != 1 {
		t.Fatalf("dead server: code=%d", code)
	}
	if code, _, _ := runCmd(t, map[string]string{"MAILSAIL_HTTP_ADDR": "not-an-addr"}, "healthcheck"); code != 1 {
		t.Fatalf("bad addr: code=%d", code)
	}
}
