//go:build integration

package main

import (
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/testutil"
)

func freeAddr(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// rss is a process's resident memory, from ps (Linux and macOS).
func rss(t *testing.T, pid int) int64 {
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		t.Fatalf("ps: %v", err)
	}
	kb, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		t.Fatalf("ps: %q", out)
	}
	return kb << 10
}

// Performance acceptance: the server process idles in ≤ 150 MB. The real
// binary is built and started, left alone, and its resident memory read
// several times.
func TestIdleMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	bin := filepath.Join(t.TempDir(), "mailsail")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	vars := testEnv(t, testutil.StartPostgres(t).URL)
	addr := freeAddr(t)
	vars["MAILSAIL_HTTP_ADDR"] = addr
	vars["MAILSAIL_SMTP_ADDR"] = freeAddr(t)
	cmd := exec.Command(bin, "serve")
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "MAILSAIL_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	for k, v := range vars {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	}()
	deadline := time.Now().Add(60 * time.Second)
	for {
		if res, err := http.Get("http://" + addr + "/readyz"); err == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the server did not become ready")
		}
		time.Sleep(200 * time.Millisecond)
	}
	// Some ordinary traffic, then idle.
	for range 50 {
		httpGet(t, "http://"+addr+"/")
		httpGet(t, "http://"+addr+"/api/v1/auth/session")
	}
	idle := 20 * time.Second
	if v, _ := strconv.Atoi(os.Getenv("MAILSAIL_IDLE_SECONDS")); v > 0 {
		idle = time.Duration(v) * time.Second
	}
	time.Sleep(idle)
	var worst int64
	for range 5 {
		worst = max(worst, rss(t, cmd.Process.Pid))
		time.Sleep(time.Second)
	}
	t.Logf("idle resident memory: %.1f MB", float64(worst)/(1<<20))
	if worst > 150<<20 {
		t.Errorf("idle resident memory %.1f MB > 150 MB", float64(worst)/(1<<20))
	}
}
