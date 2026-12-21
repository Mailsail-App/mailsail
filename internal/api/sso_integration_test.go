//go:build integration

package api

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// fakeIdP is an OpenID Connect provider that signs in whoever the test
// says, for one code each.
type fakeIdP struct {
	t   *testing.T
	srv *httptest.Server
	key *rsa.PrivateKey
	kid string

	mu sync.Mutex
	// pending maps a code to its sign-in.
	pending map[string]idpLogin
	// lastAuth is the last authorization request's query.
	lastAuth url.Values
}

type idpLogin struct {
	email     string
	verified  any
	nonce     string
	challenge string
	audience  string
}

func newFakeIdP(t *testing.T) *fakeIdP {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeIdP{t: t, key: key, kid: "k1", pending: map[string]idpLogin{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer": p.srv.URL, "authorization_endpoint": p.srv.URL + "/authorize",
			"token_endpoint": p.srv.URL + "/token", "jwks_uri": p.srv.URL + "/jwks",
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		pub := p.key.PublicKey
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": p.kid, "use": "sig", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "mailsail" || pass != "s3cret" {
			http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
			return
		}
		_ = r.ParseForm()
		p.mu.Lock()
		login, ok := p.pending[r.PostForm.Get("code")]
		delete(p.pending, r.PostForm.Get("code"))
		key, kid := p.key, p.kid
		p.mu.Unlock()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != login.challenge || r.PostForm.Get("grant_type") != "authorization_code" {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		aud := login.audience
		if aud == "" {
			aud = "mailsail"
		}
		claims := jwt.MapClaims{"iss": p.srv.URL, "aud": aud, "sub": "sub-" + login.email, "email": login.email,
			"nonce": login.nonce, "name": "SSO Person", "iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix()}
		if login.verified != nil {
			claims["email_verified"] = login.verified
		}
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		tok.Header["kid"] = kid
		signed, err := tok.SignedString(key)
		if err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "at", "token_type": "Bearer", "id_token": signed})
	})
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	return p
}

// signIn runs a whole sign-in for c as email through the provider and
// returns the callback's response.
func (p *fakeIdP) signIn(c *client, email string, login idpLogin) *response {
	p.t.Helper()
	var start ssoStartReply
	c.post("/auth/sso/start", map[string]string{"email": email}).want(200).decode(&start)
	u, err := url.Parse(start.URL)
	if err != nil || !strings.HasPrefix(start.URL, p.srv.URL+"/authorize?") {
		p.t.Fatalf("start url = %q", start.URL)
	}
	q := u.Query()
	p.mu.Lock()
	p.lastAuth = q
	login.email, login.nonce, login.challenge = email, q.Get("nonce"), q.Get("code_challenge")
	code := "code-" + q.Get("state")[:8]
	p.pending[code] = login
	p.mu.Unlock()
	return c.get("/auth/sso/callback?state=" + url.QueryEscape(q.Get("state")) + "&code=" + code)
}

func (p *fakeIdP) rotate() {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		p.t.Fatal(err)
	}
	p.mu.Lock()
	p.key, p.kid = key, "k2"
	p.mu.Unlock()
}

func wantSSORedirect(t *testing.T, r *response, to string) {
	t.Helper()
	if r.Status != http.StatusSeeOther || r.Header.Get("Location") != to {
		t.Fatalf("callback = %d %q, want 303 %q; body %s", r.Status, r.Header.Get("Location"), to, r.Body)
	}
}

func signedInAs(t *testing.T, c *client) string {
	t.Helper()
	var s sessionView
	c.get("/session").want(200).decode(&s)
	if s.User == nil {
		return ""
	}
	return s.User.Email
}

func TestSSOSignIn(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	e.verifyDomain(owner, "northquay.co")
	_, ana := e.member(owner, "ana@northquay.co", "member")
	idp := newFakeIdP(t)

	// Not set up yet.
	e.client().post("/auth/sso/start", map[string]string{"email": "ana@northquay.co"}).wantError(404, "sso_not_configured")
	owner.do("PUT", "/admin/sso", map[string]any{"issuer": "http://127.0.0.1:1", "client_id": "x"}).wantError(400, "sso_discovery_failed")

	var st map[string]any
	owner.do("PUT", "/admin/sso", map[string]any{"issuer": idp.srv.URL, "client_id": "mailsail", "client_secret": "s3cret", "auto_create": true}).
		want(200).decode(&st)
	if st["configured"] != true || st["has_secret"] != true || st["redirect_uri"] != e.origin+"/api/v1/auth/sso/callback" {
		t.Fatalf("settings = %v", st)
	}
	if strings.Contains(string(owner.get("/admin/sso").want(200).Body), "s3cret") {
		t.Fatal("the client secret is shown")
	}

	// An existing member signs in.
	c := e.client()
	wantSSORedirect(t, idp.signIn(c, "ana@northquay.co", idpLogin{verified: true}), "/")
	if got := signedInAs(t, c); got != ana.Email {
		t.Fatalf("signed in as %q", got)
	}
	if q := idp.lastAuth; q.Get("client_id") != "mailsail" || q.Get("code_challenge_method") != "S256" || q.Get("login_hint") != "ana@northquay.co" ||
		q.Get("redirect_uri") != e.origin+"/api/v1/auth/sso/callback" || !strings.Contains(q.Get("scope"), "openid") {
		t.Fatalf("authorization request = %v", q)
	}

	// Someone new on a verified domain gets an account and a mailbox.
	n := e.client()
	wantSSORedirect(t, idp.signIn(n, "new.person@northquay.co", idpLogin{}), "/")
	if signedInAs(t, n) != "new.person@northquay.co" {
		t.Fatal("new person not signed in")
	}
	if !strings.Contains(string(owner.get("/admin/mailboxes").want(200).Body), "new.person@northquay.co") {
		t.Fatal("no mailbox for the new person")
	}

	// A provider that says the address is unproven is not believed; nor
	// an address outside the workspace's domains.
	wantSSORedirect(t, idp.signIn(e.client(), "unproven@northquay.co", idpLogin{verified: false}), "/sign-in?sso_error=sso_no_account")
	e.client().post("/auth/sso/start", map[string]string{"email": "who@elsewhere.example"}).wantError(404, "sso_not_configured")

	// A token for another client, a replayed state, or no state cookie fail.
	wantSSORedirect(t, idp.signIn(e.client(), "ana@northquay.co", idpLogin{audience: "someone-else"}), "/sign-in?sso_error=sso_failed")
	x := e.client()
	x.post("/auth/sso/start", map[string]string{"email": "ana@northquay.co"}).want(200)
	wantSSORedirect(t, x.get("/auth/sso/callback?state=forged&code=c"), "/sign-in?sso_error=sso_failed")
	wantSSORedirect(t, e.client().get("/auth/sso/callback?state=a&code=c"), "/sign-in?sso_error=sso_expired")
	wantSSORedirect(t, e.client().get("/auth/sso/callback?error=access_denied"), "/sign-in?sso_error=sso_expired")

	// Keys rotated at the provider are fetched again.
	idp.rotate()
	wantSSORedirect(t, idp.signIn(e.client(), "ana@northquay.co", idpLogin{verified: "true"}), "/")

	// Enforced: members must use the provider; owners keep their password.
	owner.do("PUT", "/admin/sso", map[string]any{"issuer": idp.srv.URL, "client_id": "mailsail", "enforced": true}).want(200).decode(&st)
	if st["has_secret"] != true || st["enforced"] != true {
		t.Fatalf("settings after keeping the secret = %v", st)
	}
	e.client().login("ana@northquay.co", testPassword).wantError(403, "sso_required")
	e.client().login("owner@northquay.co", testPassword).want(200)

	// Without first-sign-in accounts, unknown people are refused.
	owner.do("PUT", "/admin/sso", map[string]any{"issuer": idp.srv.URL, "client_id": "mailsail"}).want(200)
	wantSSORedirect(t, idp.signIn(e.client(), "stranger@northquay.co", idpLogin{}), "/sign-in?sso_error=sso_no_account")

	// Members may not change it; turning it off restores passwords.
	anaClient := e.client()
	wantSSORedirect(t, idp.signIn(anaClient, "ana@northquay.co", idpLogin{}), "/")
	anaClient.get("/admin/sso").wantError(403, "forbidden")
	owner.do("DELETE", "/admin/sso", nil).want(204)
	e.client().login("ana@northquay.co", testPassword).want(200)

	logs := string(owner.get("/admin/audit-logs").want(200).Body)
	for _, action := range []string{"sso.change", "sso.remove"} {
		if !strings.Contains(logs, action) {
			t.Errorf("audit log lacks %s", action)
		}
	}
}

// scim is a provisioning client.
func scim(e *env, token string) *client {
	c := e.client()
	c.bearer, c.origin = token, ""
	return c
}

func TestSCIMProvisioning(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	e.verifyDomain(owner, "northquay.co")
	idp := newFakeIdP(t)

	owner.post("/admin/sso/scim-token", nil).wantError(409, "sso_not_set_up")
	owner.do("PUT", "/admin/sso", map[string]any{"issuer": idp.srv.URL, "client_id": "mailsail", "client_secret": "s3cret"}).want(200)
	var tok scimTokenReply
	owner.post("/admin/sso/scim-token", nil).want(200).decode(&tok)
	if !strings.HasPrefix(tok.Token, "mssc_") || !tok.Settings.SCIM || tok.Settings.SCIMTokenHint != tok.Token[len(tok.Token)-4:] {
		t.Fatalf("token reply = %+v", tok)
	}
	s := scim(e, tok.Token)

	scim(e, "mssc_wrong").get("!/scim/v2/Users").want(401)
	s.get("!/scim/v2/ServiceProviderConfig").want(200)

	// The identity provider looks the person up, then creates them.
	var list struct {
		TotalResults int              `json:"totalResults"`
		Resources    []map[string]any `json:"Resources"`
	}
	s.get(`!/scim/v2/Users?filter=` + url.QueryEscape(`userName eq "bo@northquay.co"`)).want(200).decode(&list)
	if list.TotalResults != 0 {
		t.Fatalf("found %v", list)
	}
	s.get(`!/scim/v2/Users?filter=` + url.QueryEscape(`title sw "x"`)).want(400)
	var bo map[string]any
	s.post("!/scim/v2/Users", map[string]any{
		"schemas": []string{schemaUserURN}, "userName": "Bo@NorthQuay.co", "externalId": "okta-bo",
		"name": map[string]string{"givenName": "Bo", "familyName": "Lind"}, "active": true,
	}).want(201).decode(&bo)
	if bo["userName"] != "bo@northquay.co" || bo["displayName"] != "Bo Lind" || bo["externalId"] != "okta-bo" || bo["active"] != true {
		t.Fatalf("created %v", bo)
	}
	boID := bo["id"].(string)
	s.post("!/scim/v2/Users", map[string]any{"userName": "bo@northquay.co"}).want(409)
	s.get(`!/scim/v2/Users?filter=` + url.QueryEscape(`externalId eq "okta-bo"`)).want(200).decode(&list)
	if list.TotalResults != 1 {
		t.Fatalf("by externalId: %v", list)
	}
	if !strings.Contains(string(owner.get("/admin/mailboxes").want(200).Body), "bo@northquay.co") {
		t.Fatal("no mailbox for a provisioned user")
	}

	// Bo signs in with the provider, then is deactivated: signed out.
	bc := e.client()
	wantSSORedirect(t, idp.signIn(bc, "bo@northquay.co", idpLogin{}), "/")
	s.do("PATCH", "!/scim/v2/Users/"+boID, map[string]any{"schemas": []string{schemaPatchURN},
		"Operations": []map[string]any{{"op": "Replace", "path": "active", "value": "False"}}}).want(200).decode(&bo)
	if bo["active"] != false || signedInAs(t, bc) != "" {
		t.Fatalf("deactivated: %v, still signed in", bo)
	}
	wantSSORedirect(t, idp.signIn(e.client(), "bo@northquay.co", idpLogin{}), "/sign-in?sso_error=account_suspended")
	s.do("PATCH", "!/scim/v2/Users/"+boID, map[string]any{"Operations": []map[string]any{{"op": "replace", "value": map[string]any{"active": true, "displayName": "Bo L."}}}}).
		want(200).decode(&bo)
	if bo["active"] != true || bo["displayName"] != "Bo L." {
		t.Fatalf("reactivated: %v", bo)
	}

	// Owners are not the directory's to change.
	var owners struct {
		Resources []map[string]any `json:"Resources"`
	}
	s.get(`!/scim/v2/Users?filter=` + url.QueryEscape(`userName eq "owner@northquay.co"`)).want(200).decode(&owners)
	ownerID := owners.Resources[0]["id"].(string)
	s.do("PATCH", "!/scim/v2/Users/"+ownerID, map[string]any{"Operations": []map[string]any{{"op": "replace", "path": "active", "value": false}}}).want(403)
	s.do("DELETE", "!/scim/v2/Users/"+ownerID, nil).want(403)

	// Groups with members, patched the ways Okta and Azure AD do it.
	var cy map[string]any
	s.post("!/scim/v2/Users", map[string]any{"userName": "cy@northquay.co", "displayName": "Cy"}).want(201).decode(&cy)
	var g map[string]any
	s.post("!/scim/v2/Groups", map[string]any{"displayName": "Engineering", "externalId": "grp-eng",
		"members": []map[string]string{{"value": boID}}}).want(201).decode(&g)
	gid := g["id"].(string)
	members := func() []any {
		var got map[string]any
		s.get("!/scim/v2/Groups/" + gid).want(200).decode(&got)
		return got["members"].([]any)
	}
	if len(members()) != 1 {
		t.Fatalf("members = %v", members())
	}
	s.do("PATCH", "!/scim/v2/Groups/"+gid, map[string]any{"Operations": []map[string]any{{"op": "add", "path": "members",
		"value": []map[string]string{{"value": cy["id"].(string)}}}}}).want(200)
	if len(members()) != 2 {
		t.Fatalf("after add: %v", members())
	}
	s.do("PATCH", "!/scim/v2/Groups/"+gid, map[string]any{"Operations": []map[string]any{{"op": "remove", "path": `members[value eq "` + boID + `"]`}}}).want(200)
	if m := members(); len(m) != 1 || m[0].(map[string]any)["value"] != cy["id"] {
		t.Fatalf("after remove: %v", m)
	}
	s.do("PATCH", "!/scim/v2/Groups/"+gid, map[string]any{"Operations": []map[string]any{{"op": "replace", "path": "displayName", "value": "Eng"}}}).want(200)
	s.get(`!/scim/v2/Groups?filter=` + url.QueryEscape(`displayName eq "Eng"`)).want(200).decode(&list)
	if list.TotalResults != 1 {
		t.Fatalf("group by name: %v", list)
	}
	s.do("PATCH", "!/scim/v2/Groups/"+gid, map[string]any{"Operations": []map[string]any{{"op": "add", "path": "members",
		"value": []map[string]string{{"value": "00000000-0000-0000-0000-000000000001"}}}}}).want(400)

	// The group appears in Mailsail.
	if !strings.Contains(string(owner.get("/groups").want(200).Body), `"Eng"`) {
		t.Fatal("provisioned group not listed")
	}

	// Another workspace's directory cannot see these.
	rival, _ := e.otherTenant("Rival Ltd", "owner@rival.example")
	idp2 := newFakeIdP(t)
	rival.do("PUT", "/admin/sso", map[string]any{"issuer": idp2.srv.URL, "client_id": "mailsail"}).want(200)
	var tok2 scimTokenReply
	rival.post("/admin/sso/scim-token", nil).want(200).decode(&tok2)
	s2 := scim(e, tok2.Token)
	s2.get("!/scim/v2/Users/" + boID).want(404)
	s2.get("!/scim/v2/Groups/" + gid).want(404)
	s2.do("DELETE", "!/scim/v2/Users/"+boID, nil).want(404)

	// Deleting.
	s.do("DELETE", "!/scim/v2/Groups/"+gid, nil).want(204)
	s.do("DELETE", "!/scim/v2/Users/"+boID, nil).want(204)
	s.get("!/scim/v2/Users/" + boID).want(404)

	// A new token replaces the old; revoking ends provisioning.
	var tok3 scimTokenReply
	owner.post("/admin/sso/scim-token", nil).want(200).decode(&tok3)
	s.get("!/scim/v2/Users").want(401)
	owner.do("DELETE", "/admin/sso/scim-token", nil).want(204)
	scim(e, tok3.Token).get("!/scim/v2/Users").want(401)
}

const (
	schemaUserURN  = "urn:ietf:params:scim:schemas:core:2.0:User"
	schemaPatchURN = "urn:ietf:params:scim:api:messages:2.0:PatchOp"
)
