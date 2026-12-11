package control

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// The same vector is checked by the hosted service's control-plane client,
// so the two sides cannot drift apart.
func TestSignatureVector(t *testing.T) {
	c := canonical("PUT", "/control/v1/tenants/t1/status?x=1", "1700000000", "abcdefghijklmnop", "ops@example.test", []byte(`{"status":"active"}`))
	if got := mac([]byte("0123456789abcdef0123456789abcdef"), c); got != "19493d1d538c2bd0da866604818d02d288ad578df43751e58c77bab56ac80616" {
		t.Fatalf("signature %s", got)
	}
}

func TestVerify(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	now := time.Unix(1_800_000_000, 0)
	req, _ := http.NewRequest("POST", "http://x/control/v1/tenants?a=b", strings.NewReader(`{"name":"x"}`))
	if err := Sign(req, key, "ops", now); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"name":"x"}`)
	if op, nonce, reason := verify(req, key, body, now.Add(4*time.Minute)); reason != "" || op != "ops" || len(nonce) < 16 {
		t.Fatalf("%q %q %q", op, nonce, reason)
	}
	for name, tc := range map[string]struct {
		key  []byte
		body string
		at   time.Time
	}{
		"other key":  {[]byte("another key another key another key"), `{"name":"x"}`, now},
		"other body": {key, `{"name":"y"}`, now},
		"too late":   {key, `{"name":"x"}`, now.Add(6 * time.Minute)},
		"too early":  {key, `{"name":"x"}`, now.Add(-6 * time.Minute)},
	} {
		if _, _, reason := verify(req, tc.key, []byte(tc.body), tc.at); reason == "" {
			t.Errorf("%s: accepted", name)
		}
	}
	req.Header.Del(HeaderNonce)
	if _, _, reason := verify(req, key, body, now); reason != "missing signature headers" {
		t.Errorf("%q", reason)
	}
}
