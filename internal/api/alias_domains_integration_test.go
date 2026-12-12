//go:build integration

package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/domain"
	"github.com/mailsail-app/mailsail/internal/mail/directory"
	"github.com/mailsail-app/mailsail/internal/mail/inbound"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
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

// A domain alias gives every address at the domain it stands for an
// address to send from, signed with the alias domain's own key.
func TestSendAsDomainAlias(t *testing.T) {
	w := newJMAPWorld(t)
	c, acct, owner := w.owner, w.account, w.owner
	owner.post("/admin/aliases", map[string]any{"mailbox_id": acct, "address": "hello@northquay.co"}).want(200)
	main := w.e.verifyDomain(owner, "northquay.io")
	var co domain.View
	for _, d := range func() []domain.View {
		var l []domain.View
		owner.get("/admin/domains").want(200).decode(&l)
		return l
	}() {
		if d.Name == "northquay.co" {
			co = d
		}
	}
	identities := func() (map[string]string, string) {
		t.Helper()
		res := c.call("Identity/get", map[string]any{"accountId": acct})
		out := map[string]string{}
		for _, raw := range res["list"].([]any) {
			i := raw.(map[string]any)
			out[i["email"].(string)] = i["id"].(string)
		}
		return out, res["state"].(string)
	}
	before, state := identities()
	if len(before) != 2 {
		t.Fatalf("identities before = %v", before)
	}
	msg := map[string]any{"from": "harriet@northquay.io", "to": []string{"dana@example.org"}, "subject": "Hi", "text": "Hello"}
	owner.post("/mail/send", msg).wantError(403, "sender_not_allowed")

	owner.do("PUT", "/admin/domains/"+main.ID.String()+"/alias-of", map[string]any{"domain_id": co.ID}).want(200)
	after, _ := identities()
	if len(after) != 4 || after["harriet@northquay.io"] == "" || after["hello@northquay.io"] == "" {
		t.Fatalf("identities after = %v", after)
	}
	ch := c.call("Identity/changes", map[string]any{"accountId": acct, "sinceState": state})
	if created := ch["created"].([]any); len(created) != 2 {
		t.Fatalf("changes = %v", ch)
	}
	again, _ := identities()
	if again["harriet@northquay.io"] != after["harriet@northquay.io"] {
		t.Fatalf("identity ids are not stable: %v vs %v", again, after)
	}

	// Over the REST API: sent from the alias domain and signed by it.
	var res outbound.SendResult
	owner.post("/mail/send", msg).want(200).decode(&res)
	w.e.waitSent(res.JobID)
	sent := w.e.relay.messages()
	raw := string(sent[len(sent)-1].Raw)
	if !strings.Contains(raw, "harriet@northquay.io") || !strings.Contains(raw, "d=northquay.io") {
		t.Fatalf("sent message:\n%s", raw)
	}

	// Over JMAP, with the derived identity.
	roles := c.roles(acct)
	out := c.jmapDo(
		[]any{"Email/set", map[string]any{"accountId": acct, "create": map[string]any{"d": map[string]any{
			"mailboxIds": map[string]any{roles["drafts"]: true}, "keywords": map[string]any{"$draft": true},
			"from":    []any{map[string]any{"email": "hello@northquay.io"}},
			"to":      []any{map[string]any{"email": "dana@example.org"}},
			"subject": "From the alias domain", "textBody": []any{map[string]any{"partId": "t", "type": "text/plain"}},
			"bodyValues": map[string]any{"t": map[string]any{"value": "Hi"}},
		}}}, "0"},
		[]any{"EmailSubmission/set", map[string]any{"accountId": acct,
			"create": map[string]any{"s": map[string]any{"identityId": after["hello@northquay.io"], "emailId": "#d"}}}, "1"},
	)
	if _, ok := out[1].Args["created"].(map[string]any)["s"]; !ok {
		t.Fatalf("submission: %v", out[1].Args)
	}

	// An address the alias domain gives to a mailbox of its own is not
	// mirrored.
	owner.post("/admin/mailboxes", map[string]any{"address": "hello@northquay.io", "type": "shared"}).want(200)
	if ids, _ := identities(); len(ids) != 3 || ids["hello@northquay.io"] != "" {
		t.Fatalf("identities with a shadowing mailbox = %v", ids)
	}

	// Not an alias any more: the addresses go away.
	_, state = identities()
	owner.do("PUT", "/admin/domains/"+main.ID.String()+"/alias-of", map[string]any{"domain_id": nil}).want(200)
	if ids, _ := identities(); len(ids) != 2 {
		t.Fatalf("identities after clearing = %v", ids)
	}
	ch = c.call("Identity/changes", map[string]any{"accountId": acct, "sinceState": state})
	if !slices.Contains(ch["destroyed"].([]any), any(after["harriet@northquay.io"])) {
		t.Fatalf("changes after clearing = %v", ch)
	}
	owner.post("/mail/send", msg).wantError(403, "sender_not_allowed")
}
