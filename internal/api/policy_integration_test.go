//go:build integration

package api

import (
	"strings"
	"testing"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/drive"
	"github.com/mailsail-app/mailsail/internal/policy"
)

// turnOnTOTP sets up two-step sign-in for c.
func turnOnTOTP(t *testing.T, e *env, c *client) {
	t.Helper()
	var begin totpBeginResponse
	c.post("/account/totp/begin", nil).want(200).decode(&begin)
	code, err := auth.TOTPCode(begin.Secret, auth.TOTPCounter(e.clock()))
	if err != nil {
		t.Fatal(err)
	}
	c.post("/account/totp/confirm", map[string]string{"code": code}).want(204)
}

func TestSecurityPolicies(t *testing.T) {
	w := newJMAPWorld(t)
	e, owner := w.e, w.owner
	ana, anaM := e.member(owner, "ana@northquay.co", "member")
	owner.post("/admin/mailboxes", map[string]any{"address": "ana@northquay.co", "type": "personal", "user_id": anaM.ID}).want(200)

	var p policy.Policies
	owner.get("/admin/security").want(200).decode(&p)
	if p.Require2FA || !p.ExternalLinks || !p.Delegation || len(p.Rules) != 0 {
		t.Fatalf("defaults = %+v", p)
	}
	put := func(c *client, in map[string]any) *response { return c.do("PUT", "/admin/security", in) }
	base := map[string]any{"external_links": true, "delegation": true}
	with := func(k string, v any) map[string]any {
		m := map[string]any{}
		for a, b := range base {
			m[a] = b
		}
		m[k] = v
		return m
	}
	put(owner, with("dlp_rules", []map[string]any{{"name": "Bad", "detector": "regex", "pattern": "("}})).wantError(400, "invalid_rule")
	put(owner, with("dlp_rules", []map[string]any{{"name": "Odd", "detector": "telepathy"}})).wantError(400, "invalid_rule")
	ana.do("PUT", "/admin/security", base).wantError(403, "forbidden")

	// Two-step sign-in: the admin must have it before requiring it.
	put(owner, with("require_2fa", true)).wantError(409, "set_up_two_factor_first")
	turnOnTOTP(t, e, owner)
	put(owner, with("require_2fa", true)).want(200).decode(&p)
	if !p.Require2FA {
		t.Fatal("not required")
	}
	ana.get("/groups").wantError(403, "two_factor_required")
	var s sessionView
	ana.get("/session").want(200).decode(&s)
	if !s.TwoFactorRequired || s.User == nil {
		t.Fatalf("session = %+v", s)
	}
	turnOnTOTP(t, e, ana)
	ana.get("/groups").want(200)
	s = sessionView{}
	owner.get("/session").want(200).decode(&s)
	if s.TwoFactorRequired {
		t.Fatalf("owner still asked for two-step sign-in: %s", owner.get("/session").Body)
	}
	put(owner, base).want(200)

	// Public links: one made before the policy stops opening.
	var folder drive.Item
	owner.post("/drive/folders", map[string]any{"name": "Board papers"}).want(200).decode(&folder)
	var link drive.ShareCreated
	owner.post("/drive/items/"+folder.ID.String()+"/shares", map[string]any{}).want(200).decode(&link)
	e.client().get("/shares/" + link.Token).want(200)
	put(owner, with("external_links", false)).want(200)
	owner.post("/drive/items/"+folder.ID.String()+"/shares", map[string]any{}).wantError(403, "links_off")
	e.client().get("/shares/"+link.Token).wantError(404, "not_found")
	// Sharing with people inside the workspace still works.
	owner.post("/drive/items/"+folder.ID.String()+"/access", map[string]any{"email": "ana@northquay.co", "role": "viewer"}).want(200)
	put(owner, base).want(200)
	e.client().get("/shares/" + link.Token).want(200)

	// Delegation.
	put(owner, with("delegation", false)).want(200)
	owner.post("/mail/mailboxes/"+w.account+"/delegates", map[string]any{"email": "ana@northquay.co", "permission": "read"}).wantError(403, "delegation_off")
	put(owner, base).want(200)
	owner.post("/mail/mailboxes/"+w.account+"/delegates", map[string]any{"email": "ana@northquay.co", "permission": "read"}).want(200)

	// Content rules for outgoing mail.
	put(owner, with("dlp_rules", []map[string]any{
		{"name": "Card numbers", "detector": "credit_card"},
		{"name": "Falcon", "detector": "keyword", "pattern": "project falcon, codename f", "scope": "all"},
		{"name": "ID numbers", "detector": "cn_id"},
	})).want(200).decode(&p)
	if len(p.Rules) != 3 || p.Rules[0].Scope != "external" {
		t.Fatalf("rules = %+v", p.Rules)
	}
	send := func(to, text string) *response {
		return owner.post("/mail/send", map[string]any{"from": w.address, "to": []string{to}, "subject": "Hello", "text": text})
	}
	send("bob@example.com", "Pay with 4111-1111-1111-1111 please").wantError(422, "blocked_by_policy")
	send("bob@example.com", "My ID is 11010519491231002X").wantError(422, "blocked_by_policy")
	send("bob@example.com", "Order 4111-1111-1111-1112 shipped").want(200) // fails the Luhn check
	send("ana@northquay.co", "Card 4111 1111 1111 1111 for the hotel").want(200)
	send("ana@northquay.co", "About Project Falcon").wantError(422, "blocked_by_policy")
	logs := string(owner.get("/admin/audit-logs").want(200).Body)
	// The whole number: "4111" alone turns up in random ids now and then.
	if strings.Contains(logs, "4111-1111") || strings.Contains(logs, "4111 1111") || strings.Contains(logs, "41111111") || strings.Contains(logs, "11010519491231002X") {
		t.Fatal("the audit log has the message content")
	}

	// Signing a member out everywhere.
	owner.post("/admin/members/"+anaM.ID.String()+"/sign-out", nil).want(204)
	s = sessionView{}
	ana.get("/session").want(200).decode(&s)
	if s.User != nil {
		t.Fatal("still signed in")
	}
	other, _ := e.member(owner, "bo@northquay.co", "member")
	other.post("/admin/members/"+anaM.ID.String()+"/sign-out", nil).wantError(403, "forbidden")

	logs = string(owner.get("/admin/audit-logs").want(200).Body)
	for _, action := range []string{"policy.change", "policy.message_blocked", "user.sign_out"} {
		if !strings.Contains(logs, action) {
			t.Errorf("audit log lacks %s", action)
		}
	}
}

func TestContentDetectors(t *testing.T) {
	cases := []struct {
		detector, pattern, text string
		want                    bool
	}{
		{"credit_card", "", "4242 4242 4242 4242", true},
		{"credit_card", "", "call 1234 5678 9012 3456", false},
		{"credit_card", "", "id 378282246310005.", true},
		{"cn_id", "", "身份证 110105194912310021", false},
		{"cn_id", "", "身份证11010519491231002X号", true},
		{"us_ssn", "", "SSN 123-45-6789", true},
		{"us_ssn", "", "SSN 666-45-6789", false},
		{"keyword", "Secret , confidential", "this is CONFIDENTIAL", true},
		{"regex", `(?i)invoice-\d{6}`, "see INVOICE-123456", true},
	}
	for _, c := range cases {
		got := policy.Match(policy.Rule{Name: "x", Detector: c.detector, Pattern: c.pattern}, c.text)
		if got != c.want {
			t.Errorf("%s %q on %q = %v, want %v", c.detector, c.pattern, c.text, got, c.want)
		}
	}
}
