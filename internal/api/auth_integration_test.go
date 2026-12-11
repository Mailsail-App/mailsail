//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/descope/virtualwebauthn"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// M1 acceptance: on a fresh install every page redirects to the install
// wizard; once the wizard has created the owner it cannot be entered again.
func TestInstallWizard(t *testing.T) {
	e := newEnv(t)
	c := e.client()

	for _, path := range []string{"/", "/mail/inbox", "/admin/domains", "/sign-in", "/anything/else"} {
		r := c.page(path)
		if r.Status != http.StatusFound || r.Header.Get("Location") != "/setup" {
			t.Errorf("fresh install: GET %s = %d → %q, want 302 → /setup", path, r.Status, r.Header.Get("Location"))
		}
	}
	c.page("/setup").want(200)
	c.page("/assets/app.js").want(200) // the wizard's own assets must load

	var s sessionView
	c.get("/session").want(200).decode(&s)
	if !s.SetupRequired || s.User != nil {
		t.Fatalf("session before setup = %+v", s)
	}

	// Bad input is rejected without consuming the one-time setup.
	c.post("/setup", map[string]string{"workspace_name": "X", "email": "owner@northquay.co", "password": "short"}).wantError(400, "weak_password")
	c.post("/setup", map[string]string{"workspace_name": "X", "email": "not-an-email", "password": testPassword}).wantError(400, "invalid_email")
	c.post("/setup", map[string]string{"workspace_name": " ", "email": "owner@northquay.co", "password": testPassword}).wantError(400, "invalid_workspace_name")

	// Five browsers submit the wizard at once: exactly one wins.
	var wg sync.WaitGroup
	statuses := make([]int, 5)
	for i := range statuses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i] = e.client().post("/setup", map[string]string{
				"workspace_name": "North Quay", "email": "owner" + string(rune('a'+i)) + "@northquay.co", "password": testPassword,
			}).Status
		}()
	}
	wg.Wait()
	created := 0
	for _, st := range statuses {
		switch st {
		case 200:
			created++
		case 409:
		default:
			t.Errorf("concurrent setup returned %d", st)
		}
	}
	if created != 1 {
		t.Fatalf("%d of 5 concurrent setups succeeded, want exactly 1", created)
	}

	// From now on the wizard is closed, for pages and for the API.
	if r := c.page("/setup"); r.Status != http.StatusFound || r.Header.Get("Location") != "/" {
		t.Errorf("GET /setup after setup = %d → %q, want 302 → /", r.Status, r.Header.Get("Location"))
	}
	c.page("/").want(200)
	c.page("/admin/domains").want(200)
	c.post("/setup", map[string]string{"workspace_name": "Again", "email": "evil@example.com", "password": testPassword}).wantError(409, "already_set_up")
	c.get("/session").want(200).decode(&s)
	if s.SetupRequired {
		t.Fatal("setup still reported as required")
	}
	var tenants int64
	_ = e.store.System(context.Background(), func(q *dbgen.Queries) (err error) { tenants, err = q.CountTenants(context.Background()); return })
	if tenants != 1 {
		t.Fatalf("%d tenants exist, want 1", tenants)
	}
}

func TestSetupSignsTheOwnerIn(t *testing.T) {
	e := newEnv(t)
	c := e.setup()
	var s sessionView
	c.get("/session").want(200).decode(&s)
	if s.User == nil || s.User.Email != "owner@northquay.co" || s.User.Role != "owner" || s.Workspace.Name != "North Quay" {
		t.Fatalf("session after setup = %+v", s)
	}

	// M1 acceptance: the password is stored as an Argon2id hash.
	var hash string
	_ = e.store.System(context.Background(), func(q *dbgen.Queries) error {
		u, err := q.GetUserByEmail(context.Background(), "owner@northquay.co")
		hash = u.PasswordHash
		return err
	})
	if !strings.HasPrefix(hash, "$argon2id$") || strings.Contains(hash, testPassword) {
		t.Fatalf("stored password hash = %q", hash)
	}
}

func TestSessionCookieAndLogout(t *testing.T) {
	e := newEnv(t)
	e.setup()

	// Inspect the raw Set-Cookie of a login.
	c := e.client()
	r := c.post("/auth/login", map[string]string{"email": "Owner@NorthQuay.co ", "password": testPassword}).want(200)
	cookie := r.Header.Get("Set-Cookie")
	for _, attr := range []string{"ms_session=", "HttpOnly", "Secure", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(cookie, attr) {
			t.Errorf("session cookie lacks %s: %s", attr, cookie)
		}
	}
	token := c.cookies["ms_session"]

	// Only a hash of the token is stored.
	var stored int
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM sessions WHERE encode(token_hash, 'escape') = $1 OR token_hash = $2`, token, []byte(token)).Scan(&stored)
	if stored != 0 {
		t.Fatal("the session token itself is stored in the database")
	}

	c.post("/auth/logout", nil).want(204)
	if _, ok := c.cookies["ms_session"]; ok {
		t.Error("logout did not clear the cookie")
	}
	// The old token is dead on the server, not just forgotten by the browser.
	c.cookies["ms_session"] = token
	c.get("/account/passkeys").wantError(401, "unauthorized")

	// Sessions expire.
	c.login("owner@northquay.co", testPassword).want(200)
	e.advance(auth.SessionTTL - time.Hour)
	c.get("/account/passkeys").want(200) // activity slides the expiry forward
	e.advance(auth.SessionTTL - time.Hour)
	c.get("/account/passkeys").want(200)
	// The fake clock only drives the application; expiry is enforced by the
	// database clock, so age the row directly.
	if _, err := e.store.Pool().Exec(context.Background(), `UPDATE sessions SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	c.get("/account/passkeys").wantError(401, "unauthorized")
	c.get("/account/passkeys").wantError(401, "unauthorized")
	if n, err := e.auth.PurgeExpiredSessions(context.Background()); err != nil || n == 0 {
		t.Errorf("PurgeExpiredSessions = %d, %v", n, err)
	}
}

// M1 acceptance: more than 10 failed logins per minute from one IP → 429.
func TestLoginRateLimit(t *testing.T) {
	e := newEnv(t)
	e.setup()
	attacker := e.client()
	attacker.ip = "198.51.100.7"

	for i := 1; i <= auth.MaxLoginFailures; i++ {
		email := "owner@northquay.co"
		if i%2 == 0 {
			email = "nobody@northquay.co" // unknown accounts count too, and look the same
		}
		attacker.login(email, "wrong password "+string(rune('a'+i))).wantError(401, "invalid_credentials")
	}
	attacker.login("owner@northquay.co", "wrong again").wantError(429, "rate_limited")
	// Even the right password is refused while the IP is blocked.
	attacker.login("owner@northquay.co", testPassword).wantError(429, "rate_limited")

	// Other addresses are unaffected.
	other := e.client()
	other.ip = "198.51.100.8"
	other.login("owner@northquay.co", testPassword).want(200)

	// A client cannot dodge the limit by forging X-Forwarded-For: the
	// rightmost untrusted hop is what counts.
	forger := e.client()
	forger.ip = "10.9.9.9, 198.51.100.7"
	forger.login("owner@northquay.co", testPassword).wantError(429, "rate_limited")

	e.advance(61 * time.Second)
	attacker.login("owner@northquay.co", testPassword).want(200)
}

// M1 acceptance: with TOTP on, a password alone does not sign in.
func TestTOTP(t *testing.T) {
	e := newEnv(t)
	c := e.setup()

	var begin totpBeginResponse
	c.post("/account/totp/begin", nil).want(200).decode(&begin)
	if !strings.HasPrefix(begin.OTPAuthURL, "otpauth://totp/Mailsail:owner@northquay.co?") {
		t.Fatalf("otpauth URL = %s", begin.OTPAuthURL)
	}
	codeAt := func(offset time.Duration) string {
		code, err := auth.TOTPCode(begin.Secret, auth.TOTPCounter(e.clock().Add(offset)))
		if err != nil {
			t.Fatal(err)
		}
		return code
	}

	// The secret is encrypted at rest.
	var enc []byte
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT totp_secret_enc FROM users WHERE email = 'owner@northquay.co'`).Scan(&enc)
	if len(enc) == 0 || strings.Contains(string(enc), begin.Secret) {
		t.Fatal("TOTP secret is not encrypted in the database")
	}

	// Not active until confirmed: password alone still works.
	e.client().login("owner@northquay.co", testPassword).want(200)
	c.post("/account/totp/confirm", map[string]string{"code": "000000"}).wantError(400, "wrong_totp")
	c.post("/account/totp/confirm", map[string]string{"code": codeAt(0)}).want(204)
	c.post("/account/totp/begin", nil).wantError(409, "totp_already_enabled")

	fresh := e.client()
	fresh.login("owner@northquay.co", testPassword).wantError(401, "totp_required")
	if _, ok := fresh.cookies["ms_session"]; ok {
		t.Fatal("a session was issued without the second factor")
	}
	login := func(c *client, code string) *response {
		return c.post("/auth/login", map[string]string{"email": "owner@northquay.co", "password": testPassword, "totp_code": code})
	}
	login(fresh, "123456").wantError(401, "invalid_credentials")
	// A valid code with the wrong password gets nowhere either.
	fresh.post("/auth/login", map[string]string{"email": "owner@northquay.co", "password": "wrong password!", "totp_code": codeAt(0)}).wantError(401, "invalid_credentials")

	// The code used to confirm cannot be replayed; the next one works.
	login(fresh, codeAt(0)).wantError(401, "invalid_credentials")
	e.advance(30 * time.Second)
	code := codeAt(0)
	login(fresh, code).want(200)
	login(e.client(), code).wantError(401, "invalid_credentials") // replay
	var s sessionView
	fresh.get("/session").want(200).decode(&s)
	if !s.User.TOTPEnabled {
		t.Error("session does not report TOTP as enabled")
	}

	// Turning it off needs the password.
	fresh.post("/account/totp/disable", map[string]string{"password": "nope nope nope"}).wantError(400, "wrong_password")
	fresh.post("/account/totp/disable", map[string]string{"password": testPassword}).want(204)
	e.advance(61 * time.Second)
	e.client().login("owner@northquay.co", testPassword).want(200)
	fresh.post("/account/totp/confirm", map[string]string{"code": "123456"}).wantError(400, "totp_not_started")
}

// M1 acceptance (automated part): a passkey can be registered and used to
// sign in. Real Chrome and Safari are covered by the manual checklist in
// docs/testing-m1.md.
func TestPasskey(t *testing.T) {
	e := newEnv(t)
	c := e.setup()
	var s sessionView
	c.get("/session").decode(&s)

	rp := virtualwebauthn.RelyingParty{Name: "Mailsail", ID: "mail.test", Origin: testOrigin}
	device := virtualwebauthn.NewAuthenticatorWithOptions(virtualwebauthn.AuthenticatorOptions{UserHandle: s.User.ID[:]})
	cred := virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)

	// Register.
	r := c.post("/account/passkeys/begin", nil).want(200)
	if !strings.Contains(r.Header.Get("Set-Cookie"), "HttpOnly") {
		t.Error("ceremony cookie is readable by scripts")
	}
	attOpts, err := virtualwebauthn.ParseAttestationOptions(string(r.Body))
	if err != nil {
		t.Fatal(err)
	}
	att := virtualwebauthn.CreateAttestationResponse(rp, device, cred, *attOpts)
	var info auth.CredentialInfo
	c.post("/account/passkeys/finish", map[string]any{"name": "MacBook Touch ID", "credential": json.RawMessage(att)}).want(200).decode(&info)
	device.AddCredential(cred)
	// The ceremony state is single-use.
	c.post("/account/passkeys/finish", map[string]any{"credential": json.RawMessage(att)}).wantError(400, "passkey_failed")

	var list []auth.CredentialInfo
	c.get("/account/passkeys").want(200).decode(&list)
	if len(list) != 1 || list[0].Name != "MacBook Touch ID" || list[0].LastUsedAt != nil {
		t.Fatalf("passkeys = %+v", list)
	}

	// Sign in with it: no email, no password, no TOTP.
	signIn := func(with virtualwebauthn.Credential, from virtualwebauthn.RelyingParty) *response {
		b := e.client()
		r := b.post("/auth/passkey/begin", nil).want(200)
		opts, err := virtualwebauthn.ParseAssertionOptions(string(r.Body))
		if err != nil {
			t.Fatal(err)
		}
		assertion := virtualwebauthn.CreateAssertionResponse(from, device, with, *opts)
		res := b.post("/auth/passkey/finish", map[string]any{"credential": json.RawMessage(assertion)})
		if res.Status == 200 {
			b.get("/account/passkeys").want(200)
		}
		return res
	}
	signIn(cred, rp).want(200).decode(&s)
	if s.User == nil || s.User.Email != "owner@northquay.co" {
		t.Fatalf("passkey sign-in session = %+v", s)
	}
	c.get("/account/passkeys").decode(&list)
	if list[0].LastUsedAt == nil {
		t.Error("last_used_at not updated by a sign-in")
	}

	// A key the server never saw, and an assertion made for another site
	// (phishing), are both refused.
	signIn(virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2), rp).wantError(401, "invalid_credentials")
	signIn(cred, virtualwebauthn.RelyingParty{Name: "Mailsail", ID: "mail.test", Origin: "https://mail.test.evil.example"}).wantError(401, "invalid_credentials")
	// Finishing without having begun.
	e.client().post("/auth/passkey/finish", map[string]any{"credential": json.RawMessage(`{}`)}).wantError(400, "passkey_failed")

	// Registering the same authenticator twice is prevented.
	r = c.post("/account/passkeys/begin", nil).want(200)
	attOpts, _ = virtualwebauthn.ParseAttestationOptions(string(r.Body))
	if !cred.IsExcludedForAttestation(*attOpts) {
		t.Error("existing passkey is not in the exclusion list")
	}

	// A suspended user's passkey stops working.
	c.post("/account/passkeys/begin", nil).want(200)
	if _, err := e.store.Pool().Exec(context.Background(), `UPDATE users SET status = 'suspended'`); err != nil {
		t.Fatal(err)
	}
	signIn(cred, rp).wantError(403, "account_suspended")
	_, _ = e.store.Pool().Exec(context.Background(), `UPDATE users SET status = 'active'`)

	// Remove it: sign-in with it no longer works.
	c.do("DELETE", "/account/passkeys/"+uuid.NewString(), nil).wantError(404, "not_found")
	c.do("DELETE", "/account/passkeys/"+info.ID.String(), nil).want(204)
	signIn(cred, rp).wantError(401, "invalid_credentials")
}

// M1 acceptance: an app password is shown only at creation; changing the
// login password invalidates every app password and device key.
func TestAppPasswordsAndPasswordChange(t *testing.T) {
	e := newEnv(t)
	c := e.setup()
	ctx := context.Background()
	meta := auth.Meta{IP: "203.0.113.50"}

	var created appPasswordCreated
	r := c.post("/account/app-passwords", map[string]string{"name": "iPhone calendar"}).want(200)
	r.decode(&created)
	if !strings.HasPrefix(created.Secret, auth.AppPasswordPrefix) || created.Name != "iPhone calendar" {
		t.Fatalf("created = %+v", created)
	}

	// Shown once: no later response contains it, and the database holds only a hash.
	list := c.get("/account/app-passwords").want(200)
	if strings.Contains(string(list.Body), created.Secret) || strings.Contains(string(list.Body), "secret") {
		t.Fatalf("listing exposes the secret: %s", list.Body)
	}
	var plain int
	_ = e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM credentials WHERE secret_hash = $1 OR name = $2 OR data::text LIKE '%' || $2 || '%'`, []byte(created.Secret), created.Secret).Scan(&plain)
	if plain != 0 {
		t.Fatal("the app password is stored in clear")
	}

	// It authenticates non-browser clients, for the right account only.
	id, err := e.auth.VerifyAppPassword(ctx, "Owner@northquay.co", created.Secret, meta)
	if err != nil || id.Email != "owner@northquay.co" || id.Role != "owner" {
		t.Fatalf("VerifyAppPassword = %+v, %v", id, err)
	}
	if _, err := e.auth.VerifyAppPassword(ctx, "someone@else.example", created.Secret, meta); err != auth.ErrInvalidCredentials {
		t.Errorf("app password accepted for another email: %v", err)
	}
	if _, err := e.auth.VerifyAppPassword(ctx, "owner@northquay.co", testPassword, meta); err != auth.ErrInvalidCredentials {
		t.Errorf("login password accepted as an app password: %v", err)
	}
	// It is not a login password.
	e.client().login("owner@northquay.co", created.Secret).wantError(401, "invalid_credentials")

	// A second app password, a device key, and a second browser session.
	var second appPasswordCreated
	c.post("/account/app-passwords", map[string]string{"name": ""}).want(200).decode(&second)
	var owner dbgen.User
	_ = e.store.System(ctx, func(q *dbgen.Queries) (err error) { owner, err = q.GetUserByEmail(ctx, "owner@northquay.co"); return })
	if err := e.store.Tenant(ctx, owner.TenantID, func(q *dbgen.Queries) error {
		_, err := q.CreateCredential(ctx, dbgen.CreateCredentialParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: owner.TenantID, UserID: owner.ID,
			Kind: auth.KindDeviceKey, Name: "Pixel 9", SecretHash: []byte("device-key-hash"), Scopes: []string{},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	otherBrowser := e.client()
	otherBrowser.login("owner@northquay.co", testPassword).want(200)

	// Revoking one leaves the other working.
	c.do("DELETE", "/account/app-passwords/"+second.ID.String(), nil).want(204)
	if _, err := e.auth.VerifyAppPassword(ctx, "owner@northquay.co", second.Secret, meta); err != auth.ErrInvalidCredentials {
		t.Errorf("revoked app password still works: %v", err)
	}
	if _, err := e.auth.VerifyAppPassword(ctx, "owner@northquay.co", created.Secret, meta); err != nil {
		t.Fatalf("remaining app password broke: %v", err)
	}

	// Change the login password.
	newPassword := "an entirely new passphrase"
	c.post("/account/password", map[string]string{"current_password": "wrong one here", "new_password": newPassword}).wantError(400, "wrong_password")
	c.post("/account/password", map[string]string{"current_password": testPassword, "new_password": "short"}).wantError(400, "weak_password")
	if _, err := e.auth.VerifyAppPassword(ctx, "owner@northquay.co", created.Secret, meta); err != nil {
		t.Fatalf("a failed password change revoked credentials: %v", err)
	}
	c.post("/account/password", map[string]string{"current_password": testPassword, "new_password": newPassword}).want(204)

	if _, err := e.auth.VerifyAppPassword(ctx, "owner@northquay.co", created.Secret, meta); err != auth.ErrInvalidCredentials {
		t.Errorf("app password survived the password change: %v", err)
	}
	var left int
	_ = e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM credentials WHERE kind IN ('app_password', 'device_key')`).Scan(&left)
	if left != 0 {
		t.Errorf("%d app passwords / device keys survived the password change", left)
	}
	var listed []auth.CredentialInfo
	c.get("/account/app-passwords").want(200).decode(&listed)
	if len(listed) != 0 {
		t.Errorf("app passwords still listed: %+v", listed)
	}
	// The session that changed it stays; every other one is signed out.
	c.get("/account/passkeys").want(200)
	otherBrowser.get("/account/passkeys").wantError(401, "unauthorized")
	e.client().login("owner@northquay.co", testPassword).wantError(401, "invalid_credentials")
	e.client().login("owner@northquay.co", newPassword).want(200)
}

func TestCrossSiteRequestsAreRefused(t *testing.T) {
	e := newEnv(t)
	c := e.setup()

	evil := e.client()
	evil.cookies = c.cookies // the victim's browser attaches their cookie
	evil.origin = "https://evil.example"
	evil.post("/account/app-passwords", map[string]string{"name": "x"}).wantError(403, "cross_site_request")
	evil.post("/auth/logout", nil).wantError(403, "cross_site_request")
	c.get("/account/passkeys").want(200) // and the victim is still signed in

	// Form posts (the classic CSRF vector) are not accepted as JSON.
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/auth/login", strings.NewReader("email=a&password=b"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("form post = %d, want 415", res.StatusCode)
	}

	// Malformed and oversized bodies.
	c.post("/auth/login", map[string]any{"email": "a", "password": "b", "unknown_field": 1}).wantError(400, "invalid_json")
	c.post("/account/app-passwords", map[string]string{"name": strings.Repeat("x", 2<<20)}).wantError(413, "body_too_large")
	c.post("/account/app-passwords", map[string]string{"name": strings.Repeat("x", 200)}).wantError(400, "invalid_name")
}

// On a hosted (multi-tenant) install, workspaces come only from the control
// plane: the install wizard is closed even before the first one exists.
func TestHostedInstallHasNoSetup(t *testing.T) {
	e := newEnv(t)
	e.tenants.SetHosted()
	c := e.client()
	var s sessionView
	c.get("/session").want(200).decode(&s)
	if s.SetupRequired {
		t.Fatal("a hosted install asks for setup")
	}
	if r := c.page("/inbox"); r.Status == http.StatusFound && r.Header.Get("Location") == "/setup" {
		t.Fatal("pages still lead to the install wizard")
	}
	c.post("/setup", map[string]string{
		"workspace_name": "Squatter", "email": "me@squat.test", "password": testPassword,
	}).want(404)
	var n int64
	_ = e.store.System(context.Background(), func(q *dbgen.Queries) (err error) { n, err = q.CountTenants(context.Background()); return })
	if n != 0 {
		t.Fatalf("%d workspaces exist after a refused setup", n)
	}
}
