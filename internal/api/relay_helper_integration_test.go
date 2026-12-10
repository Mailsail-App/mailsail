//go:build integration

package api

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-smtp"
	"github.com/google/uuid"
)

// testRelay is an SMTP relay that accepts every message and counts them.
type testRelay struct {
	port int
	mu   sync.Mutex
	n    int
}

func startTestRelay(t *testing.T) *testRelay {
	r := &testRelay{}
	srv := smtp.NewServer(r)
	srv.Domain = "relay.test"
	srv.AllowInsecureAuth = true
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r.port = l.Addr().(*net.TCPAddr).Port
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { srv.Close() })
	return r
}

func (r *testRelay) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.n
}

func (r *testRelay) NewSession(*smtp.Conn) (smtp.Session, error) { return relaySession{r}, nil }

type relaySession struct{ r *testRelay }

func (relaySession) Mail(string, *smtp.MailOptions) error { return nil }
func (relaySession) Rcpt(string, *smtp.RcptOptions) error { return nil }
func (s relaySession) Data(r io.Reader) error {
	if _, err := io.Copy(io.Discard, r); err != nil {
		return err
	}
	s.r.mu.Lock()
	s.r.n++
	s.r.mu.Unlock()
	return nil
}
func (relaySession) Reset()        {}
func (relaySession) Logout() error { return nil }

// smtpRelay is the request body that adds the test relay for sending.
func (e *env) smtpRelay(name string) map[string]any {
	return map[string]any{"kind": "smtp", "name": name, "send": true, "host": "127.0.0.1", "port": e.relay.port, "tls": "none"}
}

// waitSent waits until an outbound job has gone out.
func (e *env) waitSent(job uuid.UUID) {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var status string
		_ = e.store.Pool().QueryRow(context.Background(), `SELECT status FROM outbound_jobs WHERE id = $1`, job).Scan(&status)
		if status == "sent" {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("job %s is %q", job, status)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
