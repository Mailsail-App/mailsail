//go:build integration

package api

import (
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mailsail-app/mailsail/internal/push"
)

// fakePushService stands in for a browser's push service (FCM, Mozilla,
// Apple): it keeps what it is sent, per path.
type fakePushService struct {
	*httptest.Server
	mu       sync.Mutex
	received map[string][]*http.Request
	bodies   map[string][][]byte
	gone     map[string]bool
}

func startFakePushService(t *testing.T) *fakePushService {
	f := &fakePushService{received: map[string][]*http.Request{}, bodies: map[string][][]byte{}, gone: map[string]bool{}}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.gone[r.URL.Path] {
			w.WriteHeader(http.StatusGone)
			return
		}
		f.received[r.URL.Path] = append(f.received[r.URL.Path], r)
		f.bodies[r.URL.Path] = append(f.bodies[r.URL.Path], body)
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakePushService) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.bodies[path])
}

// browser is a browser's push keys.
type browser struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newBrowser(t *testing.T) browser {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return browser{k, auth}
}

func (b browser) subscription(endpoint string) map[string]any {
	enc := base64.RawURLEncoding
	return map[string]any{"endpoint": endpoint, "keys": map[string]string{
		"p256dh": enc.EncodeToString(b.key.PublicKey().Bytes()), "auth": enc.EncodeToString(b.auth),
	}}
}

func TestWebPush(t *testing.T) {
	w := newJMAPWorld(t)
	e := w.e
	svc := startFakePushService(t)
	e.push.SetWebHTTPClient(svc.Client())

	var info push.WebPushInfo
	w.owner.get("/push/web").want(200).decode(&info)
	if !info.Enabled || len(info.Subscribed) != 0 {
		t.Fatalf("info %+v", info)
	}
	vapidKey, err := base64.RawURLEncoding.DecodeString(info.PublicKey)
	if err != nil || len(vapidKey) != 65 {
		t.Fatalf("vapid key %q", info.PublicKey)
	}

	// Subscriptions are checked.
	b := newBrowser(t)
	sub := b.subscription("http://push.example/x")
	w.owner.do("PUT", "/push/web", sub).wantError(400, "invalid_endpoint")
	sub = b.subscription(svc.URL + "/sub/1")
	sub["keys"].(map[string]string)["auth"] = "AAAA"
	w.owner.do("PUT", "/push/web", sub).wantError(400, "invalid_auth")
	w.owner.do("PUT", "/push/web", b.subscription(svc.URL+"/sub/1")).want(204)
	w.owner.do("PUT", "/push/web", b.subscription(svc.URL+"/sub/1")).want(204) // again: no duplicate
	gone := newBrowser(t)
	w.owner.do("PUT", "/push/web", gone.subscription(svc.URL+"/sub/gone")).want(204)
	svc.mu.Lock()
	svc.gone["/sub/gone"] = true
	svc.mu.Unlock()
	w.owner.get("/push/web").want(200).decode(&info)
	if len(info.Subscribed) != 2 {
		t.Fatalf("subscribed %v", info.Subscribed)
	}

	e.deliver(newMail("pat@example.org", w.address, "Board meeting moved", "Thursday at 3 instead."), w.address)
	eventually(t, "a web push", func() bool { return svc.count("/sub/1") == 1 })

	svc.mu.Lock()
	req, body := svc.received["/sub/1"][0], svc.bodies["/sub/1"][0]
	svc.mu.Unlock()
	if strings.Contains(string(body), "Board") {
		t.Fatal("the push service can read the preview")
	}
	plain, err := push.OpenWebPush(b.key, b.auth, body)
	if err != nil {
		t.Fatal(err)
	}
	var p push.WebPreview
	if err := json.Unmarshal(plain, &p); err != nil {
		t.Fatal(err)
	}
	if p.Subject != "Board meeting moved" || p.FromEmail != "pat@example.org" || p.Folder != "inbox" || p.AccountID.String() != w.account ||
		!strings.HasPrefix(p.Preview.Preview, "Thursday") {
		t.Fatalf("preview %+v", p)
	}
	if req.Header.Get("Content-Encoding") != "aes128gcm" || req.Header.Get("TTL") == "" || req.Header.Get("Topic") != strings.ReplaceAll(p.EmailID.String(), "-", "") {
		t.Fatalf("headers %v", req.Header)
	}
	checkVAPID(t, req.Header.Get("Authorization"), vapidKey, svc.URL)

	// The gone browser is forgotten.
	eventually(t, "the gone subscription dropped", func() bool {
		var n int
		_ = e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM web_push_subscriptions WHERE endpoint LIKE '%/sub/gone'`).Scan(&n)
		return n == 0
	})

	// Replies in a muted conversation are not told about, until it is unmuted.
	reply := func(n int) string {
		return fmt.Sprintf("From: pat@example.org\r\nTo: %s\r\nSubject: Re: Lunch\r\nMessage-ID: <lunch-%d@example.org>\r\nIn-Reply-To: <lunch-1@example.org>\r\n\r\nNumber %d\r\n", w.address, n, n)
	}
	e.deliver(reply(1), w.address)
	eventually(t, "the first message's push", func() bool { return svc.count("/sub/1") == 2 })
	first := w.owner.call("Email/query", map[string]any{"accountId": w.account, "filter": map[string]any{"subject": "Lunch"}})["ids"].([]any)[0].(string)
	mute := func(on any) {
		w.owner.call("Email/set", map[string]any{"accountId": w.account, "update": map[string]any{first: map[string]any{"keywords/$muted": on}}})
	}
	mute(true)
	e.deliver(reply(2), w.address)
	e.deliver(newMail("pat@example.org", w.address, "Something else", "Hello."), w.address)
	eventually(t, "the other conversation's push", func() bool { return svc.count("/sub/1") == 3 })
	mute(nil)
	e.deliver(reply(3), w.address)
	eventually(t, "a push once unmuted", func() bool { return svc.count("/sub/1") == 4 })
	subjects := map[string]int{}
	svc.mu.Lock()
	for _, body := range svc.bodies["/sub/1"] {
		plain, err := push.OpenWebPush(b.key, b.auth, body)
		if err != nil {
			t.Error(err)
		}
		var p push.WebPreview
		_ = json.Unmarshal(plain, &p)
		subjects[p.Preview.Preview]++
	}
	svc.mu.Unlock()
	if subjects["Number 2"] != 0 || subjects["Number 3"] != 1 {
		t.Fatalf("pushed %v", subjects)
	}

	// Unsubscribing stops pushes; so does signing out.
	w.owner.do("DELETE", "/push/web?endpoint="+svc.URL+"/sub/1", nil).want(204)
	w.owner.get("/push/web").want(200).decode(&info)
	if len(info.Subscribed) != 0 {
		t.Fatalf("still subscribed: %v", info.Subscribed)
	}
	w.owner.do("PUT", "/push/web", b.subscription(svc.URL+"/sub/1")).want(204)
	w.owner.post("/auth/logout", nil).want(204)
	var left int
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM web_push_subscriptions`).Scan(&left)
	if left != 0 {
		t.Fatal("signing out kept the browser's subscription")
	}

}

// checkVAPID checks an Authorization header: "vapid t=<jwt>, k=<key>".
func checkVAPID(t *testing.T, header string, key []byte, audience string) {
	t.Helper()
	enc := base64.RawURLEncoding
	var jwt, k string
	for _, part := range strings.Split(strings.TrimPrefix(header, "vapid "), ",") {
		part = strings.TrimSpace(part)
		if v, ok := strings.CutPrefix(part, "t="); ok {
			jwt = v
		} else if v, ok := strings.CutPrefix(part, "k="); ok {
			k = v
		}
	}
	if k != enc.EncodeToString(key) {
		t.Fatalf("vapid k %q", k)
	}
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("vapid t %q", jwt)
	}
	claims, _ := enc.DecodeString(parts[1])
	var c struct{ Aud string }
	_ = json.Unmarshal(claims, &c)
	if c.Aud != audience {
		t.Fatalf("aud %q, want %q", c.Aud, audience)
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), key)
	if err != nil {
		t.Fatal(err)
	}
	sig, _ := enc.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("the VAPID signature does not verify")
	}
}
