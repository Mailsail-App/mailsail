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
	// got holds every message received, in order.
	got []relayed
	// onMessage, when set, is called with each message after it is stored.
	onMessage func(relayed)
}

// relayed is one message a relay received.
type relayed struct {
	From string
	To   []string
	Raw  []byte
}

// messages returns what the relay has received.
func (r *testRelay) messages() []relayed {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]relayed(nil), r.got...)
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

func (r *testRelay) NewSession(*smtp.Conn) (smtp.Session, error) { return &relaySession{r: r}, nil }

type relaySession struct {
	r    *testRelay
	from string
	to   []string
}

func (s *relaySession) Mail(from string, _ *smtp.MailOptions) error { s.from = from; return nil }
func (s *relaySession) Rcpt(to string, _ *smtp.RcptOptions) error {
	s.to = append(s.to, to)
	return nil
}
func (s *relaySession) Data(r io.Reader) error {
	raw, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.r.mu.Lock()
	s.r.n++
	m := relayed{From: s.from, To: s.to, Raw: raw}
	s.r.got = append(s.r.got, m)
	hook := s.r.onMessage
	s.r.mu.Unlock()
	if hook != nil {
		hook(m)
	}
	return nil
}
func (s *relaySession) Reset()        { s.from, s.to = "", nil }
func (s *relaySession) Logout() error { return nil }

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
