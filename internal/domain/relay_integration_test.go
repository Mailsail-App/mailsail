//go:build integration

package domain

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/domain/domaintest"
	"github.com/mailsail-app/mailsail/internal/mail/outbound/provider"
	"github.com/mailsail-app/mailsail/internal/obs"
	"github.com/mailsail-app/mailsail/internal/secretbox"
	"github.com/mailsail-app/mailsail/internal/testutil"
)

func TestMain(m *testing.M) { os.Exit(testutil.RunWithPostgres(m)) }

type fakeRelays struct {
	status *provider.DomainStatus
	err    error
	asked  []string

	// SES-style registration.
	known, regVerified  bool
	regErr              error
	registered, removed []string
}

func (f *fakeRelays) RelayDomain(_ context.Context, p dbgen.SenderProvider, name string) (*provider.DomainStatus, error) {
	f.asked = append(f.asked, p.Kind+":"+name)
	return f.status, f.err
}

func (f *fakeRelays) RegisterDomain(_ context.Context, p dbgen.SenderProvider, name, selector string, key []byte) (*provider.DomainStatus, bool, error) {
	if len(key) == 0 || selector == "" {
		return nil, false, errors.New("no key")
	}
	f.registered = append(f.registered, p.Kind+":"+name)
	if f.regErr != nil {
		return nil, false, f.regErr
	}
	created := !f.known
	f.known = true
	return &provider.DomainStatus{Name: name, Verified: f.regVerified, Records: []provider.DomainRecord{}}, created, nil
}

func (f *fakeRelays) RemoveDomain(_ context.Context, p dbgen.SenderProvider, name string) error {
	f.removed = append(f.removed, p.Kind+":"+name)
	return nil
}

// The records a domain needs, and when it may send, follow the
// workspace's sending relay.
func TestDomainFollowsSendingRelay(t *testing.T) {
	ctx := context.Background()
	pool, err := db.Open(ctx, testutil.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	box, _ := secretbox.New(make([]byte, 32))
	dns := domaintest.New()
	svc := New(db.NewStore(pool), box, dns, "mx.mail.test", obs.NewLogger(io.Discard, slog.LevelError, "json"))
	svc.SetDKIMKeyBits(1024)
	relays := &fakeRelays{regVerified: true} // SES verifies at once
	svc.SetRelays(relays)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	tenant, user := uuid.New(), uuid.New()
	exec(`INSERT INTO tenants (id, name) VALUES ($1, 'T')`, tenant)
	exec(`INSERT INTO users (id, tenant_id, email, role, password_hash) VALUES ($1, $2, 'o@t.test', 'owner', 'x')`, user, tenant)
	id := &auth.Identity{TenantID: tenant, UserID: user, Role: "owner"}

	v, err := svc.Add(ctx, id, "northquay.test", auth.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	publish := func(v View) {
		for _, r := range v.Records {
			if r.Type == TypeMX {
				dns.SetMX(r.Host, "mx.mail.test")
			} else {
				dns.SetTXT(r.Host, r.Expected)
			}
		}
	}
	check := func() View {
		t.Helper()
		v, err := svc.Check(ctx, tenant, v.ID)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	publish(v)
	if v = check(); v.Status != Active || !v.Sending || v.SendingRelay != "" {
		t.Fatalf("no relay: %+v", v)
	}

	// SES: SPF must include Amazon's servers.
	ses := uuid.New()
	exec(`INSERT INTO sender_providers (id, tenant_id, kind, name, config_enc, outbound, is_default) VALUES ($1, $2, 'ses', 'SES', '\x00', true, true)`, ses, tenant)
	if v = check(); v.Status != Failing || v.Sending || v.Records[1].Expected != "v=spf1 mx include:amazonses.com ~all" {
		t.Fatalf("SES before SPF update: %+v", v)
	}
	publish(v)
	if v = check(); v.Status != Active || !v.Sending || v.Relay != nil || len(relays.asked) != 0 {
		t.Fatalf("SES: %+v asked %v", v, relays.asked)
	}

	// Resend signs with its own key: Mailsail's DKIM record is optional, the
	// relay's verification is not.
	exec(`UPDATE sender_providers SET is_default = false`)
	rs := uuid.New()
	exec(`INSERT INTO sender_providers (id, tenant_id, kind, name, config_enc, outbound, is_default) VALUES ($1, $2, 'resend', 'Resend', '\x00', true, true)`, rs, tenant)
	dns.SetTXT("ms1._domainkey.northquay.test")
	relays.status = &provider.DomainStatus{Name: "northquay.test", Records: []provider.DomainRecord{{Type: "TXT", Host: "resend._domainkey.northquay.test", Value: "p=abc"}}}
	v = check()
	if v.Status != Failing || v.Sending || v.Relay == nil || v.Relay.Verified || len(v.Relay.Records) != 1 || v.Records[2].Required {
		t.Fatalf("Resend, unverified: %+v", v)
	}
	relays.status.Verified, relays.status.Records[0].Verified = true, true
	if v = check(); v.Status != Active || !v.Sending || !v.Relay.Verified || v.SendingRelay != "resend" {
		t.Fatalf("Resend, verified: %+v", v)
	}
	if got, _ := svc.Get(ctx, id, v.ID); !got.Sending || got.Relay == nil {
		t.Errorf("Get: %+v", got)
	}
	// If the relay cannot be asked, the domain's state is left alone.
	relays.err = errors.New("timeout")
	if v = check(); v.Status != Active || v.Relay == nil || !v.Relay.Verified {
		t.Fatalf("relay unreachable: %+v", v)
	}
	// A relay status from an earlier relay is not shown for a new one.
	relays.err = nil
	exec(`UPDATE sender_providers SET is_default = false`)
	exec(`INSERT INTO sender_providers (id, tenant_id, kind, name, config_enc, outbound, is_default) VALUES ($1, $2, 'postmark', 'PM', '\x00', true, true)`, uuid.New(), tenant)
	if list, _ := svc.List(ctx, id); len(list) != 1 || list[0].Relay != nil || list[0].SendingRelay != "postmark" {
		t.Fatalf("List after switching relay: %+v", list)
	}
}

// A relay that sends only for registered domains (SES) gets each domain
// with Mailsail's DKIM key once that key is published: the workspace adds
// no records for the relay, and a new domain waits for it to verify.
func TestDomainRegisteredWithSES(t *testing.T) {
	ctx := context.Background()
	pool, err := db.Open(ctx, testutil.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	box, _ := secretbox.New(make([]byte, 32))
	dns := domaintest.New()
	svc := New(db.NewStore(pool), box, dns, "mx.mail.test", obs.NewLogger(io.Discard, slog.LevelError, "json"))
	svc.SetDKIMKeyBits(1024)
	svc.SetSPFInclude("_spf.mail.test")
	svc.SetHostedDomain("hosted.test")
	relays := &fakeRelays{}
	svc.SetRelays(relays)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	tenant, user := uuid.New(), uuid.New()
	exec(`INSERT INTO tenants (id, name) VALUES ($1, 'T')`, tenant)
	exec(`INSERT INTO users (id, tenant_id, email, role, password_hash) VALUES ($1, $2, 'o@t.test', 'owner', 'x')`, user, tenant)
	exec(`INSERT INTO sender_providers (id, tenant_id, kind, name, config_enc, outbound, is_default) VALUES ($1, $2, 'ses', 'SES', '\x00', true, true)`, uuid.New(), tenant)
	id := &auth.Identity{TenantID: tenant, UserID: user, Role: "owner"}

	v, err := svc.Add(ctx, id, "northquay.test", auth.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	// The SPF record names the server's include, not the relay; the
	// relay's kind is not shown on a hosted server.
	if v.Records[1].Expected != "v=spf1 mx include:_spf.mail.test ~all" {
		t.Fatalf("SPF: %+v", v.Records[1])
	}
	check := func() View {
		t.Helper()
		v, err := svc.Check(ctx, tenant, v.ID)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	// due says whether the sweep checks the domain, last checked this long ago.
	due := func(created, checked string) bool {
		t.Helper()
		exec(`UPDATE domains SET created_at = now() - $1::interval, last_checked_at = now() - $2::interval`, created, checked)
		n, err := svc.CheckDue(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	// Nothing published: nothing registered.
	if v = check(); v.Verifying || v.Status != Pending || len(relays.registered) != 0 {
		t.Fatalf("before DNS: %+v %v", v, relays.registered)
	}
	for _, r := range v.Records {
		if r.Type == TypeMX {
			dns.SetMX(r.Host, "mx.mail.test")
		} else {
			dns.SetTXT(r.Host, r.Expected)
		}
	}
	// Published, registered, not yet verified by the relay: the domain waits.
	v = check()
	if v.Status != Pending || v.Sending || len(relays.registered) != 1 || v.SendingRelay != "" || v.Relay != nil {
		t.Fatalf("registered, unverified: %+v %v", v, relays.registered)
	}
	if !v.Verifying {
		t.Error("not shown as verifying")
	}
	if due("1 hour", "30 seconds") || !due("1 hour", "1 minute") || due("2 days", "4 minutes") || !due("2 days", "6 minutes") {
		t.Error("wrong check schedule while the relay verifies")
	}
	// A record that goes missing is the thing to fix first.
	dns.SetTXT("northquay.test")
	if v = check(); v.Verifying {
		t.Error("verifying without SPF")
	}
	dns.SetTXT("northquay.test", v.Records[1].Expected)
	relays.regVerified = true
	if v = check(); v.Status != Active || !v.Sending || v.Verifying {
		t.Fatalf("verified: %+v", v)
	}
	// Once in use, a relay that loses the domain does not stop receiving,
	// but the domain does not count as sending.
	relays.regVerified = false
	if v = check(); v.Status != Active || v.Sending || v.Verifying {
		t.Fatalf("relay lost it: %+v", v)
	}
	relays.regErr = errors.New("timeout")
	if v = check(); v.Status != Active {
		t.Fatalf("relay unreachable: %+v", v)
	}
	relays.regErr, relays.regVerified = nil, true
	if v = check(); !v.Sending {
		t.Fatalf("verified again: %+v", v)
	}
	// Deleting the domain takes it off the relay that this server added it to.
	if err := svc.Delete(ctx, id, v.ID, auth.Meta{}); err != nil {
		t.Fatal(err)
	}
	if len(relays.removed) != 1 || relays.removed[0] != "ses:northquay.test" {
		t.Fatalf("removed: %v", relays.removed)
	}

	// A domain the relay already knew (set up by hand) is not removed, and
	// credentials that cannot manage domains leave the decision to DNS.
	relays.removed = nil
	v, err = svc.Add(ctx, id, "eastgate.test", auth.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range v.Records {
		if r.Type == TypeMX {
			dns.SetMX(r.Host, "mx.mail.test")
		} else {
			dns.SetTXT(r.Host, r.Expected)
		}
	}
	relays.regErr = provider.ErrNoDomainAccess
	if v = check(); v.Status != Active || !v.Sending {
		t.Fatalf("no domain access: %+v", v)
	}
	relays.regErr = nil // known already (f.known), so not created by us
	if v = check(); v.Status != Active || !v.Sending {
		t.Fatalf("known domain: %+v", v)
	}
	if err := svc.Delete(ctx, id, v.ID, auth.Meta{}); err != nil {
		t.Fatal(err)
	}
	if len(relays.removed) != 0 {
		t.Fatalf("removed a domain set up by hand: %v", relays.removed)
	}
}
