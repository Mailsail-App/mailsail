//go:build integration

package api

import (
	"bytes"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/tenant"
)

// Owners get a short-lived link to the hosted service's billing page,
// signed with the control-plane key; other admins and servers without
// billing get none.
func TestWorkspaceBillingLink(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()

	var ws tenant.Workspace
	owner.get("/admin/workspace").want(200).decode(&ws)
	if ws.Billing {
		t.Fatal("billing offered without a billing page")
	}
	owner.post("/admin/workspace/billing", nil).want(404)

	key := bytes.Repeat([]byte{9}, 32)
	e.tenants.SetBilling("https://mailsail.test/billing", key)
	owner.get("/admin/workspace").want(200).decode(&ws)
	if !ws.Billing {
		t.Fatal("owner is not offered billing")
	}
	var link tenant.BillingLink
	owner.post("/admin/workspace/billing", nil).want(200).decode(&link)
	u, err := url.Parse(link.URL)
	if err != nil || u.Host != "mailsail.test" || u.Path != "/billing" {
		t.Fatalf("link: %q", link.URL)
	}
	q := u.Query()
	exp, _ := strconv.ParseInt(q.Get("e"), 10, 64)
	if until := time.Until(time.Unix(exp, 0)); until < 14*time.Minute || until > 15*time.Minute+time.Second || !link.ExpiresAt.Equal(time.Unix(exp, 0)) {
		t.Fatalf("expiry: %v (%v)", until, link.ExpiresAt)
	}
	if q.Get("s") != tenant.BillingSignature(key, q.Get("t"), exp) || q.Get("s") == tenant.BillingSignature(key, q.Get("t"), exp+1) {
		t.Fatalf("signature does not check out: %v", q)
	}

	admin, _ := e.member(owner, "ada@northquay.co", "admin")
	admin.get("/admin/workspace").want(200).decode(&ws)
	if ws.Billing {
		t.Fatal("billing offered to a non-owner")
	}
	admin.post("/admin/workspace/billing", nil).want(403)
}
