//go:build integration

package api

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/domain"
	"github.com/mailsail-app/mailsail/internal/mail/directory"
	"github.com/mailsail-app/mailsail/internal/tenant"
)

var pathParam = regexp.MustCompile(`\{\w+\}`)

// M1 acceptance: a member calling any admin endpoint gets 403. The list of
// endpoints is the server's own route table, so a new admin route is covered
// the moment it is added.
func TestMemberIsForbiddenOnEveryAdminRoute(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	member, _ := e.member(owner, "member@northquay.co", "member")
	anonymous := e.client()

	admin := 0
	for _, rt := range e.routes {
		path := pathParam.ReplaceAllString(rt.Path, uuid.NewString())
		// The access level must match the URL: nothing under /admin may be
		// reachable by members, and admin routes live nowhere else.
		if strings.HasPrefix(rt.Path, "/admin/") != (rt.Access == Admin) {
			t.Errorf("%s %s: access %q does not match its path", rt.Method, rt.Path, rt.Access)
		}
		var body any
		if rt.Request != nil {
			body = map[string]any{}
		}
		switch rt.Access {
		case Admin:
			admin++
			member.do(rt.Method, path, body).wantError(403, "forbidden")
			anonymous.do(rt.Method, path, body).wantError(401, "unauthorized")
		case Authenticated:
			anonymous.do(rt.Method, path, body).wantError(401, "unauthorized")
		}
	}
	if admin < 15 {
		t.Fatalf("only %d admin routes were exercised; the route table looks wrong", admin)
	}
	// The member's failed attempts changed nothing.
	var members []tenant.Member
	owner.get("/admin/members").want(200).decode(&members)
	if len(members) != 2 {
		t.Fatalf("%d members, want 2", len(members))
	}
	// Members can still manage their own account.
	member.get("/account/app-passwords").want(200)
}

// The sign-in email of a member, and of the caller, can be corrected.
func TestMemberEmailChange(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	admin, ada := e.member(owner, "ada@northquay.co", "admin")
	_, ben := e.member(owner, "ben@northqauy.co", "member")
	var me struct {
		User struct{ ID, Email string }
	}
	owner.get("/session").want(200).decode(&me)
	was, ownerID, adminID, benID := me.User.Email, me.User.ID, ada.ID.String(), ben.ID.String()
	put := func(c *client, id string, in map[string]string) *response {
		return c.do("PATCH", "/admin/members/"+id, in)
	}

	put(admin, benID, map[string]string{"email": "nonsense"}).wantError(400, "invalid_email")
	put(admin, benID, map[string]string{"email": was}).wantError(409, "email_taken")
	put(admin, ownerID, map[string]string{"email": "x@northquay.co"}).wantError(403, "owner_required")
	var m tenant.Member
	put(admin, benID, map[string]string{"email": " Ben@NorthQuay.co "}).want(200).decode(&m)
	if m.Email != "ben@northquay.co" || m.Role != "member" || m.Status != "active" {
		t.Fatalf("%+v", m)
	}
	e.client().login("ben@northqauy.co", testPassword).want(401)
	e.client().login("ben@northquay.co", testPassword).want(200)

	// One's own takes the password; the session goes on.
	put(admin, adminID, map[string]string{"email": "ada2@northquay.co"}).wantError(403, "wrong_password")
	put(admin, adminID, map[string]string{"email": "ada@northquay.co", "display_name": "Ada"}).want(200) // unchanged
	put(owner, ownerID, map[string]string{"email": "new@northquay.co", "password": testPassword}).want(200)
	owner.get("/session").want(200).decode(&me)
	if me.User.Email != "new@northquay.co" {
		t.Errorf("signed in as %s", me.User.Email)
	}
	e.client().login("new@northquay.co", testPassword).want(200)
}

func TestMemberManagement(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	admin, adminUser := e.member(owner, "admin@northquay.co", "admin")
	member, memberUser := e.member(owner, "ana@northquay.co", "member")
	var ownerSession sessionView
	owner.get("/session").decode(&ownerSession)
	ownerID := ownerSession.User.ID.String()

	// Validation.
	owner.post("/admin/members", map[string]string{"email": "ana@northquay.co", "password": testPassword}).wantError(409, "email_taken")
	owner.post("/admin/members", map[string]string{"email": "ANA@northquay.co", "password": testPassword}).wantError(409, "email_taken")
	owner.post("/admin/members", map[string]string{"email": "nope", "password": testPassword}).wantError(400, "invalid_email")
	owner.post("/admin/members", map[string]string{"email": "x@northquay.co", "password": "short"}).wantError(400, "weak_password")
	owner.post("/admin/members", map[string]string{"email": "x@northquay.co", "password": testPassword, "role": "god"}).wantError(400, "invalid_role")

	// Admins manage members but not owners.
	admin.post("/admin/members", map[string]string{"email": "o2@northquay.co", "password": testPassword, "role": "owner"}).wantError(403, "owner_required")
	admin.do("PATCH", "/admin/members/"+memberUser.ID.String(), map[string]string{"role": "owner"}).wantError(403, "owner_required")
	admin.do("PATCH", "/admin/members/"+ownerID, map[string]string{"role": "member"}).wantError(403, "owner_required")
	admin.do("PATCH", "/admin/members/"+ownerID, map[string]string{"status": "suspended"}).wantError(403, "owner_required")
	admin.do("DELETE", "/admin/members/"+ownerID, nil).wantError(403, "owner_required")
	var m tenant.Member
	admin.do("PATCH", "/admin/members/"+memberUser.ID.String(), map[string]string{"display_name": " Ana Ferreira "}).want(200).decode(&m)
	if m.DisplayName != "Ana Ferreira" || m.Role != "member" {
		t.Fatalf("updated member = %+v", m)
	}
	admin.do("PATCH", "/admin/members/"+memberUser.ID.String(), map[string]string{"role": "king"}).wantError(400, "invalid_role")
	admin.do("PATCH", "/admin/members/"+memberUser.ID.String(), map[string]string{"status": "asleep"}).wantError(400, "invalid_status")

	// A workspace always keeps one active owner.
	owner.do("PATCH", "/admin/members/"+ownerID, map[string]string{"role": "admin"}).wantError(409, "last_owner")
	owner.do("PATCH", "/admin/members/"+ownerID, map[string]string{"status": "suspended"}).wantError(400, "cannot_suspend_self")
	owner.do("DELETE", "/admin/members/"+ownerID, nil).wantError(400, "cannot_delete_self")

	// Promotion takes effect on the promoted user's next request.
	member.get("/admin/members").wantError(403, "forbidden")
	owner.do("PATCH", "/admin/members/"+memberUser.ID.String(), map[string]string{"role": "admin"}).want(200)
	member.get("/admin/members").want(200)

	// With a second owner, the first can step down.
	owner.do("PATCH", "/admin/members/"+adminUser.ID.String(), map[string]string{"role": "owner"}).want(200)
	admin.do("PATCH", "/admin/members/"+ownerID, map[string]string{"role": "admin"}).want(200)
	owner.do("PATCH", "/admin/members/"+adminUser.ID.String(), map[string]string{"role": "member"}).wantError(403, "owner_required")

	// Suspension signs the user out at once and blocks sign-in.
	admin.do("PATCH", "/admin/members/"+memberUser.ID.String(), map[string]string{"status": "suspended"}).want(200)
	member.get("/account/passkeys").wantError(401, "unauthorized")
	e.client().login("ana@northquay.co", testPassword).wantError(403, "account_suspended")
	admin.do("PATCH", "/admin/members/"+memberUser.ID.String(), map[string]string{"status": "active"}).want(200)
	member.login("ana@northquay.co", testPassword).want(200)

	// Deletion.
	admin.do("DELETE", "/admin/members/"+memberUser.ID.String(), nil).want(204)
	member.get("/account/passkeys").wantError(401, "unauthorized")
	e.client().login("ana@northquay.co", testPassword).wantError(401, "invalid_credentials")
	admin.do("DELETE", "/admin/members/"+memberUser.ID.String(), nil).wantError(404, "not_found")
	admin.do("PATCH", "/admin/members/not-a-uuid", map[string]string{"role": "admin"}).wantError(404, "not_found")
}

// M1 acceptance: after adding a domain the expected MX, SPF, DKIM and DMARC
// values are listed, and with a simulated resolver the three situations
// (all correct / absent / wrong value) show as pass, missing and mismatch.
func TestDomainDNSStates(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()

	v := e.addDomain(owner, "NorthQuay.co")
	if v.Name != "northquay.co" || v.Status != domain.Pending || v.Receiving || v.Sending {
		t.Fatalf("new domain = %+v", v)
	}
	want := map[string][2]string{
		"mx":    {"northquay.co", "10 " + testMailHost},
		"spf":   {"northquay.co", "v=spf1 mx ~all"},
		"dkim":  {"ms1._domainkey.northquay.co", "v=DKIM1; k=rsa; p="},
		"dmarc": {"_dmarc.northquay.co", "v=DMARC1; p=none"},
	}
	if len(v.Records) != 4 {
		t.Fatalf("%d records listed, want 4", len(v.Records))
	}
	for _, r := range v.Records {
		w := want[r.Type]
		if r.Host != w[0] || !strings.HasPrefix(r.Expected, w[1]) {
			t.Errorf("%s record = %q %q, want %q %q…", r.Type, r.Host, r.Expected, w[0], w[1])
		}
		// Nothing is published yet.
		if r.Status != domain.StatusMissing {
			t.Errorf("%s = %s before any DNS exists, want missing", r.Type, r.Status)
		}
	}
	check := func() domain.View {
		var out domain.View
		owner.post("/admin/domains/"+v.ID.String()+"/check", nil).want(200).decode(&out)
		return out
	}
	expect := func(got domain.View, status string, domainStatus string) {
		t.Helper()
		for typ, s := range recordStatuses(got) {
			if s != status {
				t.Errorf("%s = %s, want %s", typ, s, status)
			}
		}
		if got.Status != domainStatus {
			t.Errorf("domain status = %s, want %s", got.Status, domainStatus)
		}
	}

	// Wrong values.
	e.dns.SetMX("northquay.co", "aspmx.l.google.com.")
	e.dns.SetTXT("northquay.co", "v=spf1 include:_spf.google.com ~all")
	e.dns.SetTXT("ms1._domainkey.northquay.co", "v=DKIM1; k=rsa; p=AAAAB3NzaC1yc2E")
	e.dns.SetTXT("_dmarc.northquay.co", "v=DMARC1; p=maybe")
	got := check()
	expect(got, domain.StatusMismatch, domain.Pending)
	for _, r := range got.Records {
		if r.Observed == "" || r.CheckedAt == nil {
			t.Errorf("%s: observed value / check time not reported", r.Type)
		}
	}

	// All correct.
	e.dns.SetTXT("northquay.co")
	e.dns.SetTXT("ms1._domainkey.northquay.co")
	e.dns.SetTXT("_dmarc.northquay.co")
	e.publishDNS(v)
	got = check()
	expect(got, domain.StatusPass, domain.Active)
	if !got.Receiving || !got.Sending || got.VerifiedAt == nil {
		t.Errorf("active domain = %+v", got)
	}

	// DMARC is recommended, not required.
	e.dns.SetTXT("_dmarc.northquay.co")
	if got = check(); got.Status != domain.Active || recordStatuses(got)["dmarc"] != domain.StatusMissing {
		t.Errorf("without DMARC: status %s, dmarc %s", got.Status, recordStatuses(got)["dmarc"])
	}

	// A resolver outage must not take a working domain down.
	e.dns.Err = errors.New("i/o timeout")
	if got = check(); got.Status != domain.Active || recordStatuses(got)["mx"] != domain.StatusError {
		t.Errorf("during a DNS outage: status %s, mx %s", got.Status, recordStatuses(got)["mx"])
	}
	e.dns.Err = nil

	// Records removed again: a verified domain becomes failing, and recovers.
	e.dns.SetMX("northquay.co")
	if got = check(); got.Status != domain.Failing || got.Receiving {
		t.Errorf("after losing MX: %s receiving=%v, want failing", got.Status, got.Receiving)
	}
	e.dns.SetMX("northquay.co", testMailHost+".")
	if got = check(); got.Status != domain.Active {
		t.Errorf("after restoring MX: %s, want active", got.Status)
	}

	// The same view is served by GET and the list.
	var one domain.View
	owner.get("/admin/domains/" + v.ID.String()).want(200).decode(&one)
	var all []domain.View
	owner.get("/admin/domains").want(200).decode(&all)
	if one.Status != domain.Active || len(all) != 1 || all[0].ID != v.ID {
		t.Errorf("get = %s, list = %d domains", one.Status, len(all))
	}

	// The DKIM private key is encrypted at rest.
	var enc []byte
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT dkim_private_key_enc FROM domains`).Scan(&enc)
	if len(enc) < 100 || strings.Contains(string(enc), "PRIVATE KEY") {
		t.Error("DKIM private key does not look encrypted")
	}

	owner.post("/admin/domains", map[string]string{"name": "northquay.co"}).wantError(409, "domain_in_use")
	owner.post("/admin/domains", map[string]string{"name": "not a domain"}).wantError(400, "invalid_domain")
}

// The periodic sweep checks new domains every 5 minutes for the first 24
// hours and hourly afterwards.
func TestDomainCheckSchedule(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	ctx := context.Background()
	v := e.addDomain(owner, "northquay.co") // checked once on creation
	e.publishDNS(v)

	sweep := func() int {
		n, err := e.domains.CheckDue(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	age := func(created, checked string) {
		if _, err := e.store.Pool().Exec(ctx, `UPDATE domains SET created_at = now() - $1::interval, last_checked_at = now() - $2::interval`, created, checked); err != nil {
			t.Fatal(err)
		}
	}
	status := func() string {
		var d domain.View
		owner.get("/admin/domains/" + v.ID.String()).decode(&d)
		return d.Status
	}

	if n := sweep(); n != 0 {
		t.Fatalf("checked %d domains right after creation, want 0", n)
	}
	age("1 hour", "4 minutes")
	if n := sweep(); n != 0 {
		t.Fatalf("young domain re-checked after 4 minutes")
	}
	age("1 hour", "6 minutes")
	if n := sweep(); n != 1 || status() != domain.Active {
		t.Fatalf("young domain after 6 minutes: checked %d, status %s", n, status())
	}
	age("2 days", "30 minutes")
	if n := sweep(); n != 0 {
		t.Fatalf("old domain re-checked after 30 minutes")
	}
	age("2 days", "61 minutes")
	if n := sweep(); n != 1 {
		t.Fatalf("old domain not re-checked after 61 minutes")
	}
	if n := sweep(); n != 0 {
		t.Fatalf("domain checked twice in a row")
	}
}

// M1 acceptance: one domain cannot be active in two tenants at once.
func TestDomainCannotBeActiveInTwoTenants(t *testing.T) {
	e := newEnv(t)
	a := e.setup()
	b, _ := e.otherTenant("Rival Ltd", "owner@rival.example")
	ctx := context.Background()

	// Both workspaces claim the name while nobody has verified it.
	da := e.addDomain(a, "shared.example")
	db := e.addDomain(b, "shared.example")
	// The DNS satisfies both: each workspace's DKIM key is published.
	e.publishDNS(da)
	e.dns.AddTXT("ms1._domainkey.shared.example", db.Records[2].Expected)

	check := func(c *client, id uuid.UUID) domain.View {
		var v domain.View
		c.post("/admin/domains/"+id.String()+"/check", nil).want(200).decode(&v)
		return v
	}
	if v := check(a, da.ID); v.Status != domain.Active {
		t.Fatalf("first workspace: %s, want active", v.Status)
	}
	// The second passes every record and still must not activate.
	v := check(b, db.ID)
	for typ, s := range recordStatuses(v) {
		if s != domain.StatusPass {
			t.Fatalf("second workspace %s = %s; the test setup is wrong", typ, s)
		}
	}
	if v.Status == domain.Active || v.VerifiedAt != nil {
		t.Fatalf("second workspace activated the same domain: %+v", v)
	}
	var active int
	_ = e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM domains WHERE name = 'shared.example' AND status = 'active'`).Scan(&active)
	if active != 1 {
		t.Fatalf("%d active rows for shared.example, want 1", active)
	}

	// The database refuses it even if application checks are bypassed.
	_, err := e.store.Pool().Exec(ctx, `UPDATE domains SET status = 'active', verified_at = now() WHERE id = $1`, db.ID)
	if !apperr.IsUniqueViolation(err, "domains_verified_name_key") {
		t.Fatalf("forcing a second verification: err = %v, want a unique violation", err)
	}

	// A third workspace cannot even add a verified domain.
	c, _ := e.otherTenant("Third", "owner@third.example")
	c.post("/admin/domains", map[string]string{"name": "shared.example"}).wantError(409, "domain_in_use")

	// Once the holder deletes it, the other workspace can take over.
	a.do("DELETE", "/admin/domains/"+da.ID.String(), nil).want(204)
	if v := check(b, db.ID); v.Status != domain.Active {
		t.Fatalf("after release: %s, want active", v.Status)
	}
}

func TestMailboxesAndAliases(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	_, ana := e.member(owner, "ana@northquay.co", "member")
	d := e.addDomain(owner, "northquay.co") // mailboxes may be prepared while DNS propagates

	var personal directory.MailboxView
	owner.post("/admin/mailboxes", map[string]any{"address": " Ana@NorthQuay.co", "type": "personal", "user_id": ana.ID, "display_name": "Ana"}).want(200).decode(&personal)
	if personal.Address != "ana@northquay.co" || len(personal.Members) != 1 || personal.Members[0].Permission != "owner" || personal.DomainID != d.ID {
		t.Fatalf("personal mailbox = %+v", personal)
	}
	var shared directory.MailboxView
	owner.post("/admin/mailboxes", map[string]any{"address": "support@northquay.co", "type": "shared"}).want(200).decode(&shared)

	// Validation.
	for body, code := range map[*map[string]any]string{
		{"address": "ana@northquay.co", "type": "shared"}:                  "address_taken",
		{"address": "x@unknown.example", "type": "shared"}:                 "unknown_domain",
		{"address": "no-at-sign", "type": "shared"}:                        "invalid_address",
		{"address": "sp ace@northquay.co", "type": "shared"}:               "invalid_address",
		{"address": ".dot@northquay.co", "type": "shared"}:                 "invalid_address",
		{"address": "*@northquay.co", "type": "shared"}:                    "invalid_address",
		{"address": "x@northquay.co", "type": "weird"}:                     "invalid_type",
		{"address": "x@northquay.co", "type": "personal"}:                  "user_required",
		{"address": "x@northquay.co", "type": "shared", "quota_bytes": -5}: "invalid_quota",
	} {
		r := owner.post("/admin/mailboxes", *body)
		if r.code() != code {
			t.Errorf("create %v = %d %q, want %q", *body, r.Status, r.code(), code)
		}
	}
	owner.post("/admin/mailboxes", map[string]any{"address": "y@northquay.co", "type": "personal", "user_id": uuid.New()}).wantError(404, "not_found")

	// Members.
	members := "/admin/mailboxes/" + shared.ID.String() + "/members/"
	owner.do("PUT", members+ana.ID.String(), map[string]string{"permission": "read"}).want(204)
	owner.do("PUT", members+ana.ID.String(), map[string]string{"permission": "write"}).want(204) // upsert
	owner.do("PUT", members+ana.ID.String(), map[string]string{"permission": "root"}).wantError(400, "invalid_permission")
	owner.do("PUT", members+uuid.NewString(), map[string]string{"permission": "read"}).wantError(404, "not_found")

	// Aliases and the catch-all.
	var alias directory.AliasView
	owner.post("/admin/aliases", map[string]any{"mailbox_id": shared.ID, "address": "help@northquay.co"}).want(200).decode(&alias)
	owner.post("/admin/aliases", map[string]any{"mailbox_id": shared.ID, "address": "help@northquay.co"}).wantError(409, "address_taken")
	owner.post("/admin/aliases", map[string]any{"mailbox_id": shared.ID, "address": "ana@northquay.co"}).wantError(409, "address_taken")
	owner.post("/admin/mailboxes", map[string]any{"address": "help@northquay.co", "type": "shared"}).wantError(409, "address_taken")
	owner.post("/admin/aliases", map[string]any{"mailbox_id": uuid.New(), "address": "z@northquay.co"}).wantError(404, "not_found")
	owner.post("/admin/aliases", map[string]any{"mailbox_id": shared.ID, "address": "*@northquay.co", "is_catch_all": true}).want(200)
	owner.post("/admin/aliases", map[string]any{"mailbox_id": personal.ID, "address": "*@northquay.co", "is_catch_all": true}).wantError(409, "address_taken")
	owner.post("/admin/aliases", map[string]any{"mailbox_id": shared.ID, "address": "all@northquay.co", "is_catch_all": true}).wantError(400, "invalid_address")

	var list []directory.MailboxView
	owner.get("/admin/mailboxes").want(200).decode(&list)
	if len(list) != 2 || list[1].Address != "support@northquay.co" || len(list[1].Aliases) != 2 || len(list[1].Members) != 1 || list[1].Members[0].Permission != "write" {
		t.Fatalf("mailbox list = %+v", list)
	}

	// Update.
	quota := int64(5 << 30)
	owner.do("PATCH", "/admin/mailboxes/"+shared.ID.String(), map[string]any{"display_name": "Support team", "quota_bytes": quota}).want(200).decode(&shared)
	if shared.DisplayName != "Support team" || shared.QuotaBytes == nil || *shared.QuotaBytes != quota {
		t.Fatalf("updated mailbox = %+v", shared)
	}
	owner.do("PATCH", "/admin/mailboxes/"+shared.ID.String(), map[string]any{"quota_bytes": 0}).wantError(400, "invalid_quota")

	// A domain in use cannot be deleted; removing things frees it.
	owner.do("DELETE", "/admin/domains/"+d.ID.String(), nil).wantError(409, "domain_has_mailboxes")
	owner.do("DELETE", members+ana.ID.String(), nil).want(204)
	owner.do("DELETE", members+ana.ID.String(), nil).wantError(404, "not_found")
	owner.do("DELETE", "/admin/aliases/"+alias.ID.String(), nil).want(204)
	owner.do("DELETE", "/admin/aliases/"+alias.ID.String(), nil).wantError(404, "not_found")
	owner.do("DELETE", "/admin/mailboxes/"+shared.ID.String(), nil).want(204)
	owner.do("DELETE", "/admin/mailboxes/"+personal.ID.String(), nil).want(204)
	owner.do("DELETE", "/admin/mailboxes/"+personal.ID.String(), nil).wantError(404, "not_found")
	owner.do("DELETE", "/admin/domains/"+d.ID.String(), nil).want(204)
	owner.do("DELETE", "/admin/domains/"+d.ID.String(), nil).wantError(404, "not_found")
}

// M1 acceptance: creating a user, changing a role, and adding or deleting a
// domain are all written to audit_logs.
func TestAuditLog(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	_, ana := e.member(owner, "ana@northquay.co", "member")
	owner.do("PATCH", "/admin/members/"+ana.ID.String(), map[string]string{"role": "admin"}).want(200)
	d := e.addDomain(owner, "northquay.co")
	owner.do("DELETE", "/admin/domains/"+d.ID.String(), nil).want(204)
	e.client().login("ana@northquay.co", "definitely wrong").wantError(401, "invalid_credentials")

	var entries []tenant.AuditEntry
	owner.get("/admin/audit-logs").want(200).decode(&entries)
	find := func(action, target string) *tenant.AuditEntry {
		for i := range entries {
			if entries[i].Action == action && entries[i].Target == target {
				return &entries[i]
			}
		}
		t.Errorf("no audit entry %s for %q", action, target)
		return &tenant.AuditEntry{}
	}
	if en := find(audit.UserCreate, "ana@northquay.co"); en.ActorEmail != "owner@northquay.co" || en.IP != "203.0.113.10" || en.Detail["role"] != "member" {
		t.Errorf("user.create entry = %+v", en)
	}
	if en := find(audit.UserRoleChange, "ana@northquay.co"); en.Detail["from"] != "member" || en.Detail["to"] != "admin" {
		t.Errorf("role change entry = %+v", en)
	}
	find(audit.DomainAdd, "northquay.co")
	find(audit.DomainDelete, "northquay.co")
	find(audit.TenantSetup, "North Quay")
	find(audit.LoginFailure, "ana@northquay.co")

	// Newest first, with paging.
	for i := 1; i < len(entries); i++ {
		if entries[i-1].ID.String() < entries[i].ID.String() {
			t.Fatal("audit log is not newest-first")
		}
	}
	var page []tenant.AuditEntry
	owner.get("/admin/audit-logs?limit=2").want(200).decode(&page)
	if len(page) != 2 || page[0].ID != entries[0].ID {
		t.Fatalf("first page = %d entries", len(page))
	}
	owner.get("/admin/audit-logs?limit=2&before=" + page[1].ID.String()).want(200).decode(&page)
	if len(page) != 2 || page[0].ID != entries[2].ID {
		t.Fatalf("second page does not continue after the first")
	}
	owner.get("/admin/audit-logs?before=garbage").wantError(400, "invalid_cursor")

	// No secrets in the log.
	raw := string(owner.get("/admin/audit-logs?limit=200").Body)
	if strings.Contains(raw, testPassword) || strings.Contains(raw, "argon2") {
		t.Fatal("the audit log contains password material")
	}

	// The application role can append to the log but never rewrite it.
	var tenantID uuid.UUID
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT id FROM tenants`).Scan(&tenantID)
	err := e.store.TenantTx(context.Background(), tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `DELETE FROM audit_logs`)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("deleting audit logs as the application role: %v, want permission denied", err)
	}
	_ = dbgen.AuditLog{}
}

func TestOpenAPIDocument(t *testing.T) {
	e := newEnv(t)
	var doc struct {
		OpenAPI string                            `json:"openapi"`
		Paths   map[string]map[string]interface{} `json:"paths"`
	}
	e.client().get("/openapi.json").want(200).decode(&doc)
	if doc.OpenAPI != "3.1.0" {
		t.Fatalf("openapi = %q", doc.OpenAPI)
	}
	for _, rt := range e.routes {
		op, ok := doc.Paths["/api/v1"+rt.Path][strings.ToLower(rt.Method)].(map[string]any)
		if !ok {
			t.Errorf("%s %s is missing from the OpenAPI document", rt.Method, rt.Path)
			continue
		}
		if op["x-access"] != string(rt.Access) || op["summary"] == "" {
			t.Errorf("%s %s: %v", rt.Method, rt.Path, op)
		}
		if (rt.Request != nil) != (op["requestBody"] != nil) {
			t.Errorf("%s %s: request body documented incorrectly", rt.Method, rt.Path)
		}
	}
}
