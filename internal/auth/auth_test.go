package auth

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/apperr"
)

// M1 acceptance: passwords are stored with Argon2id.
func TestPasswordHashIsArgon2id(t *testing.T) {
	hash, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("not an Argon2id PHC hash: %s", hash)
	}
	if strings.Contains(hash, "correct horse") {
		t.Fatal("hash contains the password")
	}
	again, _ := HashPassword("correct horse battery")
	if hash == again {
		t.Fatal("two hashes of one password are identical (salt reuse)")
	}
	if ok, err := VerifyPassword(hash, "correct horse battery"); err != nil || !ok {
		t.Fatalf("right password rejected: %v %v", ok, err)
	}
	if ok, err := VerifyPassword(hash, "correct horse batterz"); err != nil || ok {
		t.Fatalf("wrong password accepted: %v %v", ok, err)
	}
}

func TestVerifyPasswordRejectsMalformedHashes(t *testing.T) {
	good, _ := HashPassword("whatever-password")
	parts := strings.Split(good, "$")
	for _, hash := range []string{
		"", "plaintext", "$2a$10$abcdefghijklmnopqrstuv", // bcrypt
		"$argon2i$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=18$m=19456,t=2,p=1$" + parts[4] + "$" + parts[5],
		"$argon2id$v=19$m=x,t=2,p=1$" + parts[4] + "$" + parts[5],
		"$argon2id$v=19$m=0,t=2,p=1$" + parts[4] + "$" + parts[5],
		"$argon2id$v=19$m=99999999,t=2,p=1$" + parts[4] + "$" + parts[5], // absurd memory
		"$argon2id$v=19$m=19456,t=2,p=1$!!!$" + parts[5],
		"$argon2id$v=19$m=19456,t=2,p=1$" + parts[4] + "$!!!",
		"$argon2id$v=19$m=19456,t=2,p=1$" + parts[4] + "$",
	} {
		if ok, err := VerifyPassword(hash, "whatever-password"); ok || err == nil {
			t.Errorf("VerifyPassword(%q) = %v, %v; want false and an error", hash, ok, err)
		}
	}
}

func TestPasswordPolicy(t *testing.T) {
	var ae *apperr.Error
	if err := CheckPasswordPolicy("short"); !errors.As(err, &ae) || ae.Code != "weak_password" {
		t.Errorf("short password: %v", err)
	}
	if err := CheckPasswordPolicy(strings.Repeat("x", 2000)); !errors.As(err, &ae) {
		t.Errorf("huge password: %v", err)
	}
	if err := CheckPasswordPolicy("密码密码密码密码密码"); err != nil { // 10 characters, 30 bytes
		t.Errorf("10-character non-ASCII password rejected: %v", err)
	}
	if err := CheckPasswordPolicy("ten-chars!"); err != nil {
		t.Errorf("10-character password rejected: %v", err)
	}
}

// RFC 6238 Appendix B test vectors (SHA-1), truncated to 6 digits.
func TestTOTPVectors(t *testing.T) {
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	for unix, want := range map[int64]string{
		59:          "287082",
		1111111109:  "081804",
		1111111111:  "050471",
		1234567890:  "005924",
		2000000000:  "279037",
		20000000000: "353130",
	} {
		got, err := TOTPCode(secret, TOTPCounter(time.Unix(unix, 0)))
		if err != nil || got != want {
			t.Errorf("TOTP at %d = %q, %v; want %q", unix, got, err, want)
		}
	}
}

func TestVerifyTOTP(t *testing.T) {
	secret, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	counter := TOTPCounter(now)
	code, _ := TOTPCode(secret, counter)

	if c, ok := VerifyTOTP(secret, code, now); !ok || c != counter {
		t.Fatalf("current code rejected: %d %v", c, ok)
	}
	// Formatting from authenticator apps: "123 456".
	if _, ok := VerifyTOTP(secret, code[:3]+" "+code[3:], now); !ok {
		t.Error("code with a space rejected")
	}
	// One step of clock drift either way is tolerated, two is not.
	if c, ok := VerifyTOTP(secret, code, now.Add(30*time.Second)); !ok || c != counter {
		t.Error("code from the previous step rejected")
	}
	if _, ok := VerifyTOTP(secret, code, now.Add(-30*time.Second)); !ok {
		t.Error("code from the next step rejected")
	}
	if _, ok := VerifyTOTP(secret, code, now.Add(90*time.Second)); ok {
		t.Error("stale code accepted")
	}
	for _, bad := range []string{"", "12345", "1234567", "abcdef", "000000 0"} {
		if bad == code {
			continue
		}
		if _, ok := VerifyTOTP(secret, bad, now); ok {
			t.Errorf("code %q accepted", bad)
		}
	}
	if _, ok := VerifyTOTP("not base32!", code, now); ok {
		t.Error("malformed secret accepted")
	}

	url := TOTPURL("Mailsail", "ana@example.com", secret)
	if !strings.HasPrefix(url, "otpauth://totp/Mailsail:ana@example.com?") || !strings.Contains(url, "secret="+secret) || !strings.Contains(url, "issuer=Mailsail") {
		t.Errorf("otpauth URL = %s", url)
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := NewLimiter(3, time.Minute)
	l.now = func() time.Time { return now }

	for i := 0; i < 3; i++ {
		if l.Exceeded("1.2.3.4") {
			t.Fatalf("exceeded after %d events", i)
		}
		l.Add("1.2.3.4")
		now = now.Add(time.Second)
	}
	if !l.Exceeded("1.2.3.4") {
		t.Fatal("not exceeded after 3 events")
	}
	if l.Exceeded("5.6.7.8") {
		t.Fatal("another key is affected")
	}
	// The window slides: once the first event is a minute old, there is room again.
	now = time.Unix(1000, 0).Add(time.Minute)
	if l.Exceeded("1.2.3.4") {
		t.Fatal("still exceeded after the oldest event left the window")
	}
	now = now.Add(time.Hour)
	if l.Exceeded("1.2.3.4") || len(l.events) != 0 {
		t.Fatalf("stale events not pruned: %d keys", len(l.events))
	}
}

func TestTokens(t *testing.T) {
	a, _ := newSessionToken()
	b, _ := newSessionToken()
	if a == b || len(a) < 40 {
		t.Fatalf("session tokens: %q %q", a, b)
	}
	p, _ := newAppPassword()
	if !strings.HasPrefix(p, AppPasswordPrefix) || len(p) != len(AppPasswordPrefix)+32 || p != strings.ToLower(p) {
		t.Fatalf("app password = %q", p)
	}
	if string(hashToken(p)) == p || len(hashToken(p)) != 32 {
		t.Fatal("hashToken is not a SHA-256 digest")
	}
	if NormalizeEmail("  Ana@Example.COM ") != "ana@example.com" {
		t.Fatal("NormalizeEmail")
	}
	id := &Identity{Role: RoleMember}
	if id.IsAdmin() || !(&Identity{Role: RoleAdmin}).IsAdmin() || !(&Identity{Role: RoleOwner}).IsAdmin() {
		t.Fatal("IsAdmin")
	}
}
