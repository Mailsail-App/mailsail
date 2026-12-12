package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"
)

func TestSignMatchesTheDocumentedScheme(t *testing.T) {
	secret, body := "mswh_test", []byte(`{"id":"1"}`)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("1765526400." + string(body)))
	if got, want := Sign(secret, 1765526400, body), "v1="+hex.EncodeToString(mac.Sum(nil)); got != want {
		t.Fatalf("Sign = %s, want %s", got, want)
	}
}

func TestVerify(t *testing.T) {
	now := time.Unix(1765526400, 0)
	body := []byte(`{"type":"user.created"}`)
	sig := Sign("new", now.Unix(), body)
	header := Sign("old", now.Unix(), body) + ", " + sig
	ts := "1765526400"
	for _, tc := range []struct {
		name   string
		secret string
		header string
		ts     string
		body   []byte
		at     time.Time
		ok     bool
	}{
		{"valid", "new", sig, ts, body, now, true},
		{"either of two while rotating", "old", header, ts, body, now, true},
		{"second of two", "new", header, ts, body, now, true},
		{"wrong secret", "other", header, ts, body, now, false},
		{"changed body", "new", sig, ts, []byte(`{"type":"user.deleted"}`), now, false},
		{"too old", "new", sig, ts, body, now.Add(6 * time.Minute), false},
		{"from the future", "new", sig, ts, body, now.Add(-6 * time.Minute), false},
		{"bad timestamp", "new", sig, "soon", body, now, false},
		{"timestamp changed", "new", sig, "1765526401", body, now, false},
	} {
		if got := Verify(tc.secret, tc.header, tc.ts, tc.body, 5*time.Minute, tc.at); got != tc.ok {
			t.Errorf("%s: Verify = %v, want %v", tc.name, got, tc.ok)
		}
	}
}
