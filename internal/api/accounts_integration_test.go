//go:build integration

package api

import (
	"testing"
	"time"
)

type accountsList []struct {
	UserID    string `json:"user_id"`
	Email     string `json:"email"`
	Workspace string `json:"workspace"`
	Host      string `json:"host"`
	Current   bool   `json:"current"`
}

func (l accountsList) emails() (out []string) {
	for _, a := range l {
		mark := ""
		if a.Current {
			mark = "*"
		}
		out = append(out, a.Email+mark)
	}
	return out
}

func (l accountsList) id(email string) string {
	for _, a := range l {
		if a.Email == email {
			return a.UserID
		}
	}
	return ""
}

func whoAmI(c *client) string {
	var s struct {
		User *struct {
			Email string `json:"email"`
		} `json:"user"`
	}
	c.get("/session").want(200).decode(&s)
	if s.User == nil {
		return ""
	}
	return s.User.Email
}

// Several accounts sign in on one browser, as with Google accounts: each
// sign-in adds one, the browser switches between them, and signing out
// ends one or all of them.
func TestSeveralAccountsOnOneBrowser(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	e.member(owner, "ivy@northquay.co", "member")

	// The owner's sign-in from setup predates the list, and is kept.
	b := owner
	b.login("ivy@northquay.co", testPassword).want(200)
	var list accountsList
	b.get("/auth/accounts").want(200).decode(&list)
	if got := list.emails(); len(got) != 2 || got[0] != "ivy@northquay.co*" || got[1] != "owner@northquay.co" {
		t.Fatalf("accounts %v", got)
	}
	if whoAmI(b) != "ivy@northquay.co" {
		t.Fatal("the latest sign-in is not in use")
	}

	var sw struct {
		URL string `json:"url"`
	}
	b.post("/auth/switch", map[string]string{"user_id": list.id("owner@northquay.co")}).want(200).decode(&sw)
	if sw.URL != "/" || whoAmI(b) != "owner@northquay.co" {
		t.Fatalf("switch: %+v, now %q", sw, whoAmI(b))
	}
	b.post("/auth/switch", map[string]string{"user_id": "01900000-0000-7000-8000-000000000000"}).wantError(404, "account_not_signed_in")
	// Another browser cannot switch to accounts it never signed in.
	e.client().post("/auth/switch", map[string]string{"user_id": list.id("ivy@northquay.co")}).wantError(404, "account_not_signed_in")

	// Signing in again with an account already listed lists it once.
	b.login("ivy@northquay.co", testPassword).want(200)
	b.get("/auth/accounts").want(200).decode(&list)
	if got := list.emails(); len(got) != 2 || got[0] != "ivy@northquay.co*" || got[1] != "owner@northquay.co" {
		t.Fatalf("after signing in again %v", got)
	}
	b.post("/auth/switch", map[string]string{"user_id": list.id("owner@northquay.co")}).want(200)

	// Signing out ends the account in use; the other stays.
	b.post("/auth/logout", nil).want(204)
	if whoAmI(b) != "" {
		t.Fatal("still signed in after signing out")
	}
	b.get("/auth/accounts").want(200).decode(&list)
	if got := list.emails(); len(got) != 1 || got[0] != "ivy@northquay.co" {
		t.Fatalf("after sign-out %v", got)
	}
	b.post("/auth/switch", map[string]string{"user_id": list.id("ivy@northquay.co")}).want(200)
	if whoAmI(b) != "ivy@northquay.co" {
		t.Fatal("switch after sign-out")
	}

	// Signing out of all ends every session.
	ivySession := b.cookies[sessionCookie]
	b.post("/auth/logout-all", nil).want(204)
	b.get("/auth/accounts").want(200).decode(&list)
	if len(list) != 0 || whoAmI(b) != "" {
		t.Fatalf("after sign-out of all: %v", list.emails())
	}
	old := e.client()
	old.cookies[sessionCookie] = ivySession
	if whoAmI(old) != "" {
		t.Fatal("a session outlived signing out of all")
	}
}

// On a hosted install each workspace has its own address. Its accounts
// are listed with that address, switching to one opens it there, and the
// address uses the account signed in to its workspace.
func TestAccountsAcrossWorkspaceAddresses(t *testing.T) {
	e := newEnv(t)
	e.tenants.SetHostedDomain("hosted.test")
	for _, w := range []struct{ name, sub, local string }{{"Acme", "acme", "ana"}, {"Beta", "beta", "bo"}} {
		e.ctl("POST", "/tenants", map[string]any{"name": w.name, "subdomain": w.sub, "trial_ends_at": e.clock().Add(7 * 24 * time.Hour),
			"owner": map[string]any{"local_part": w.local, "password": testPassword}}).want(200)
	}

	b := e.client()
	b.host, b.origin = "acme.hosted.test", "https://acme.hosted.test"
	b.login("ana@acme.hosted.test", testPassword).want(200)
	b.host, b.origin = "beta.hosted.test", "https://beta.hosted.test"
	b.login("bo@beta.hosted.test", testPassword).want(200)

	var list accountsList
	b.get("/auth/accounts").want(200).decode(&list)
	if len(list) != 2 || list[0].Host != "beta.hosted.test" || list[1].Host != "acme.hosted.test" || list[1].Workspace != "Acme" {
		t.Fatalf("%+v", list)
	}
	var sw struct {
		URL string `json:"url"`
	}
	b.post("/auth/switch", map[string]string{"user_id": list.id("ana@acme.hosted.test")}).want(200).decode(&sw)
	if sw.URL != "https://acme.hosted.test/" {
		t.Fatalf("switch to another workspace: %q", sw.URL)
	}

	// Each address keeps its own account in use; opening Acme's, with no
	// account in use there yet, takes the one signed in to Acme.
	delete(b.cookies, sessionCookie)
	b.host, b.origin = "acme.hosted.test", "https://acme.hosted.test"
	if who := whoAmI(b); who != "ana@acme.hosted.test" {
		t.Fatalf("acme address uses %q", who)
	}
	// An address whose workspace has no account here stays signed out.
	delete(b.cookies, sessionCookie)
	b.host = "gamma.hosted.test"
	if who := whoAmI(b); who != "" {
		t.Fatalf("unknown address uses %q", who)
	}
}
