//go:build integration

package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/mail/inbound"
)

// TestE2EServer is the server the Playwright suite (web/e2e) runs against.
// It runs only when MAILSAIL_E2E_ADDR is set, serves the built frontend
// (pnpm build) at that address until it is stopped, and seeds:
//
//   - harriet@northquay.co, the owner (sign-in owner@northquay.co),
//   - ana@northquay.co, a member with her own mailbox,
//   - lee@northquay.co, a member whose inbox holds 100,000 messages.
//
// Every password is testPassword. Mail sent through the relay to a local
// address comes straight back in, so the two can write to each other.
func TestE2EServer(t *testing.T) {
	addr := os.Getenv("MAILSAIL_E2E_ADDR")
	if addr == "" {
		t.Skip("MAILSAIL_E2E_ADDR is not set")
	}
	dist := os.Getenv("MAILSAIL_E2E_WEB")
	if dist == "" {
		dist = "../webui/dist"
	}
	if _, err := os.Stat(dist + "/index.html"); err != nil {
		t.Fatalf("build the frontend first (pnpm --dir web build): %v", err)
	}
	e := newEnvWith(t, "http://"+addr, os.DirFS(dist))
	// This server runs for hours against real clients: rate-limit windows
	// and sessions must age with the real clock, not the harness's frozen one.
	e.auth.SetClock(time.Now)
	ctx := context.Background()
	e.relay.onMessage = func(m relayed) {
		var rcpts []inbound.Recipient
		for _, a := range m.To {
			if r, err := e.inbound.Resolve(ctx, a); err == nil {
				rcpts = append(rcpts, r)
			}
		}
		if len(rcpts) == 0 {
			return
		}
		if err := e.inbound.Accept(ctx, inbound.Envelope{Source: inbound.SourceSMTP, MailFrom: m.From, Recipients: rcpts}, m.Raw); err != nil {
			t.Logf("loop back: %v", err)
		}
	}

	owner := e.setup()
	e.verifyDomain(owner, "northquay.co")
	owner.post("/admin/relays", e.smtpRelay("Relay")).want(200)
	mailbox := func(address, name string, user uuid.UUID) {
		owner.post("/admin/mailboxes", map[string]any{"address": address, "display_name": name, "type": "personal", "user_id": user}).want(200)
	}
	var ownerID uuid.UUID
	if err := e.store.Pool().QueryRow(ctx, `SELECT id FROM users WHERE email = 'owner@northquay.co'`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	mailbox("harriet@northquay.co", "Harriet Chen", ownerID)
	_, ana := e.member(owner, "ana@northquay.co", "member")
	mailbox("ana@northquay.co", "Ana Souza", ana.ID)
	_, lee := e.member(owner, "lee@northquay.co", "member")
	mailbox("lee@northquay.co", "Lee Wong", lee.ID)
	e.seedBulk("lee@northquay.co", 100_000)
	if os.Getenv("MAILSAIL_E2E_DEMO") != "" {
		e.seedDemo("harriet@northquay.co")
	}

	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: e.handler, ReadHeaderTimeout: 10 * time.Second}
	stop, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go func() {
		<-stop.Done()
		_ = srv.Close()
	}()
	t.Logf("serving on http://%s", addr)
	if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
		t.Fatal(err)
	}
}
