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
}

func (f *fakeRelays) RelayDomain(_ context.Context, p dbgen.SenderProvider, name string) (*provider.DomainStatus, error) {
	f.asked = append(f.asked, p.Kind+":"+name)
	return f.status, f.err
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
