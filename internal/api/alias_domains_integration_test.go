//go:build integration

package api

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/domain"
	"github.com/mailsail-app/mailsail/internal/mail/directory"
	"github.com/mailsail-app/mailsail/internal/mail/inbound"
)

// Aliases may live on any verified domain of the workspace, a mailbox has
// at most 30, and a whole domain can stand in for another.
func TestAliasesAcrossDomains(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	ctx := context.Background()
	main := e.verifyDomain(owner, "northquay.co")
	other := e.addDomain(owner, "nq.example")

	var support, sales directory.MailboxView
	owner.post("/admin/mailboxes", map[string]any{"address": "support@northquay.co", "type": "shared"}).want(200).decode(&support)
	owner.post("/admin/mailboxes", map[string]any{"address": "sales@northquay.co", "type": "shared"}).want(200).decode(&sales)

	resolves := func(address string, want uuid.UUID) {
		t.Helper()
		r, err := e.inbound.Resolve(ctx, address)
		if err != nil || r.MailboxID != want {
			t.Fatalf("resolve %s = %+v, %v; want mailbox %s", address, r, err, want)
		}
	}
	unknown := func(address string) {
		t.Helper()
		if r, err := e.inbound.Resolve(ctx, address); !errors.Is(err, inbound.ErrUnknownRecipient) {
			t.Fatalf("resolve %s = %+v, %v; want unknown", address, r, err)
		}
	}

	// Another domain's address needs that domain verified first.
	owner.post("/admin/aliases", map[string]any{"mailbox_id": support.ID, "address": "help@nq.example"}).wantError(400, "domain_not_verified")
	e.publishDNS(other)
	owner.post("/admin/domains/"+other.ID.String()+"/check", nil).want(200).decode(&other)
	owner.post("/admin/aliases", map[string]any{"mailbox_id": support.ID, "address": "help@nq.example"}).want(200)
	resolves("help@nq.example", support.ID)
	unknown("nobody@nq.example")

	// At most 30 aliases a mailbox; a catch-all doesn't count.
	for i := 2; i <= directory.MaxAliasesPerMailbox; i++ {
		owner.post("/admin/aliases", map[string]any{"mailbox_id": support.ID, "address": fmt.Sprintf("a%d@northquay.co", i)}).want(200)
	}
	owner.post("/admin/aliases", map[string]any{"mailbox_id": support.ID, "address": "one-more@northquay.co"}).wantError(400, "too_many_aliases")

	// A domain alias: northquay.io stands for northquay.co.
	io := e.verifyDomain(owner, "northquay.io")
	unknown("support@northquay.io")
	var v domain.View
	owner.do("PUT", "/admin/domains/"+io.ID.String()+"/alias-of", map[string]any{"domain_id": main.ID}).want(200).decode(&v)
	if v.AliasOf == nil || *v.AliasOf != main.ID {
		t.Fatalf("alias_of = %v", v.AliasOf)
	}
	resolves("support@northquay.io", support.ID)
	resolves("support+tag@northquay.io", support.ID)
	resolves("a7@northquay.io", support.ID) // aliases at the target count too
	unknown("nobody@northquay.io")
	// The target's catch-all applies, after the alias domain's own.
	owner.post("/admin/aliases", map[string]any{"mailbox_id": support.ID, "address": "*@northquay.co", "is_catch_all": true}).want(200)
	resolves("nobody@northquay.io", support.ID)
	owner.post("/admin/aliases", map[string]any{"mailbox_id": sales.ID, "address": "*@northquay.io", "is_catch_all": true}).want(200)
	resolves("nobody@northquay.io", sales.ID)
	resolves("support@northquay.io", support.ID)
	// An address of the alias domain's own wins.
	owner.post("/admin/aliases", map[string]any{"mailbox_id": sales.ID, "address": "support@northquay.io"}).want(200)
	resolves("support@northquay.io", sales.ID)

	path := func(d domain.View) string { return "/admin/domains/" + d.ID.String() + "/alias-of" }
	owner.do("PUT", path(io), map[string]any{"domain_id": io.ID}).wantError(400, "invalid_alias_target")
	owner.do("PUT", path(other), map[string]any{"domain_id": io.ID}).wantError(400, "invalid_alias_target")
	owner.do("PUT", path(main), map[string]any{"domain_id": other.ID}).wantError(400, "domain_has_aliases")
	owner.do("PUT", path(other), map[string]any{"domain_id": uuid.New()}).wantError(400, "invalid_alias_target")

	// Another workspace can't point at this one's domains.
	rival, _ := e.otherTenant("Rival Ltd", "owner@rival.example")
	rd := e.verifyDomain(rival, "rival.example")
	rival.do("PUT", path(rd), map[string]any{"domain_id": main.ID}).wantError(400, "invalid_alias_target")
	rival.do("PUT", path(main), map[string]any{"domain_id": nil}).wantError(404, "not_found")

	// Back to a domain of its own.
	owner.do("PUT", path(io), map[string]any{"domain_id": nil}).want(200).decode(&v)
	if v.AliasOf != nil {
		t.Fatalf("alias_of = %v after clearing", v.AliasOf)
	}
	resolves("a7@northquay.io", sales.ID) // now its own catch-all
}
