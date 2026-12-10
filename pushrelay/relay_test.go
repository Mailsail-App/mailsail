package pushrelay

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"github.com/mailsail-app/mailsail/internal/push"
)

// fakeAPNs checks requests the way Apple does and records them.
type fakeAPNs struct {
	srv  *httptest.Server
	key  *ecdsa.PrivateKey
	mu   sync.Mutex
	got  []apnsGot
	gone map[string]string // token → reason
}

type apnsGot struct {
	token, topic, collapse, proto string
	body                          apnsPayload
}

func startAPNs(t *testing.T) *fakeAPNs {
	f := &fakeAPNs{gone: map[string]string{}}
	f.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	f.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok, err := jwt.Parse(strings.TrimPrefix(r.Header.Get("authorization"), "bearer "), func(*jwt.Token) (any, error) { return &f.key.PublicKey, nil },
			jwt.WithValidMethods([]string{"ES256"}))
		if err != nil || tok.Header["kid"] != "KEY123" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"reason":"InvalidProviderToken"}`))
			return
		}
		token := strings.TrimPrefix(r.URL.Path, "/3/device/")
		if reason, ok := f.gone[token]; ok {
			w.WriteHeader(http.StatusBadRequest)
			if reason == "410" {
				w.WriteHeader(http.StatusGone)
			}
			_, _ = w.Write([]byte(`{"reason":"` + reason + `"}`))
			return
		}
		var p apnsPayload
		_ = json.NewDecoder(r.Body).Decode(&p)
		f.mu.Lock()
		f.got = append(f.got, apnsGot{token: token, topic: r.Header.Get("apns-topic"), collapse: r.Header.Get("apns-collapse-id"), proto: r.Proto, body: p})
		f.mu.Unlock()
	}))
	f.srv.EnableHTTP2 = true
	f.srv.StartTLS()
	t.Cleanup(f.srv.Close)
	return f
}

// fakeFCM is Google's token endpoint and FCM send API.
type fakeFCM struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	mu     sync.Mutex
	got    []fcmMessage
	tokens int
}

func startFCM(t *testing.T) *fakeFCM {
	f := &fakeFCM{}
	f.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		claims := jwt.MapClaims{}
		_, err := jwt.ParseWithClaims(r.PostForm.Get("assertion"), claims, func(*jwt.Token) (any, error) { return &f.key.PublicKey, nil })
		if err != nil || claims["scope"] != fcmScope || claims["iss"] != "relay@mailsail-test.iam.gserviceaccount.com" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.tokens++
		f.mu.Unlock()
		_, _ = w.Write([]byte(`{"access_token":"ya29.test","expires_in":3600}`))
	})
	mux.HandleFunc("POST /v1/projects/mailsail-test/messages:send", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ya29.test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var m fcmMessage
		_ = json.NewDecoder(r.Body).Decode(&m)
		if strings.HasPrefix(m.Message.Token, "gone") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"status":"NOT_FOUND","details":[{"errorCode":"UNREGISTERED"}]}}`))
			return
		}
		f.mu.Lock()
		f.got = append(f.got, m)
		f.mu.Unlock()
		_, _ = w.Write([]byte(`{"name":"projects/mailsail-test/messages/1"}`))
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeFCM) serviceAccount() []byte {
	der, _ := x509.MarshalPKCS8PrivateKey(f.key)
	raw, _ := json.Marshal(ServiceAccount{ProjectID: "mailsail-test", ClientEmail: "relay@mailsail-test.iam.gserviceaccount.com",
		PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), TokenURI: f.srv.URL + "/token"})
	return raw
}

func newTestRelay(t *testing.T, apns *fakeAPNs, fcm *fakeFCM) (*Relay, *httptest.Server) {
	der, _ := x509.MarshalPKCS8PrivateKey(apns.key)
	key, err := ParseP8(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	if err != nil {
		t.Fatal(err)
	}
	f, err := FCMFromServiceAccount(fcm.serviceAccount())
	if err != nil {
		t.Fatal(err)
	}
	f.SendURL = fcm.srv.URL
	r, err := New(Config{
		HandleKey: bytes.Repeat([]byte{7}, 32),
		APNs:      &APNs{TeamID: "TEAM123", KeyID: "KEY123", Key: key, SandboxURL: apns.srv.URL, ProductionURL: apns.srv.URL, Client: apns.srv.Client()},
		FCM:       f, PushesPerHandle: 5, RegistrationsPerIP: 10,
	}, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return r, srv
}

func post(t *testing.T, url string, body any) (*http.Response, []byte) {
	raw, _ := json.Marshal(body)
	res, err := http.Post(url, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res, out
}

func register(t *testing.T, base, app, token, env string) string {
	res, body := post(t, base+"/v1/register", RegisterRequest{App: app, Token: token, Environment: env})
	if res.StatusCode != 200 {
		t.Fatalf("register: %d %s", res.StatusCode, body)
	}
	var r RegisterResponse
	_ = json.Unmarshal(body, &r)
	return r.Handle
}

const apnsToken = "a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"

func TestRelayAPNs(t *testing.T) {
	apns, fcm := startAPNs(t), startFCM(t)
	r, srv := newTestRelay(t, apns, fcm)

	handle := register(t, srv.URL, "ios", apnsToken, "sandbox")
	if strings.Contains(handle, apnsToken) || !strings.HasPrefix(handle, "v1.") {
		t.Fatalf("the handle shows the token: %s", handle)
	}
	if tgt, err := r.Open(handle); err != nil || tgt.Token != apnsToken || tgt.Platform != "apns" || tgt.Environment != "sandbox" {
		t.Fatalf("open: %+v %v", tgt, err)
	}
	payload := base64.StdEncoding.EncodeToString([]byte("sealed bytes"))
	res, body := post(t, srv.URL+"/v1/push", push.RelayRequest{Handle: handle, Payload: payload, CollapseID: "msg-1", TTL: 60})
	if res.StatusCode != 202 {
		t.Fatalf("push: %d %s", res.StatusCode, body)
	}
	if len(apns.got) != 1 {
		t.Fatalf("APNs got %d", len(apns.got))
	}
	g := apns.got[0]
	if g.token != apnsToken || g.topic != "app.mailsail.ios" || g.collapse != "msg-1" || g.proto != "HTTP/2.0" || g.body.M != payload || g.body.Aps.MutableContent != 1 {
		t.Fatalf("APNs request: %+v", g)
	}

	// Tampered and foreign handles are gone for good.
	res, _ = post(t, srv.URL+"/v1/push", push.RelayRequest{Handle: handle[:len(handle)-4] + "AAAA", Payload: payload})
	if res.StatusCode != http.StatusGone {
		t.Fatalf("tampered handle: %d", res.StatusCode)
	}
	// Apple saying the token is dead becomes 410 for the server.
	dead := strings.Repeat("ab", 32)
	apns.gone[dead] = "BadDeviceToken"
	res, _ = post(t, srv.URL+"/v1/push", push.RelayRequest{Handle: register(t, srv.URL, "ios", dead, ""), Payload: payload})
	if res.StatusCode != http.StatusGone {
		t.Fatalf("dead token: %d", res.StatusCode)
	}
	// Payloads are limited and must be base64.
	res, _ = post(t, srv.URL+"/v1/push", push.RelayRequest{Handle: handle, Payload: strings.Repeat("A", MaxPayload+4)})
	if res.StatusCode != 400 {
		t.Fatalf("large payload: %d", res.StatusCode)
	}
	// One device cannot be flooded, however many handles it has.
	other := register(t, srv.URL, "ios", apnsToken, "sandbox")
	limited := false
	for range 6 {
		res, _ = post(t, srv.URL+"/v1/push", push.RelayRequest{Handle: other, Payload: payload})
		limited = limited || res.StatusCode == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("no rate limit per device")
	}
}

func TestRelayFCM(t *testing.T) {
	apns, fcm := startAPNs(t), startFCM(t)
	_, srv := newTestRelay(t, apns, fcm)
	token := "fGx1:APA91bH-" + strings.Repeat("x", 40)
	handle := register(t, srv.URL, "android", token, "")
	payload := base64.StdEncoding.EncodeToString([]byte("sealed"))
	for i := range 2 {
		res, body := post(t, srv.URL+"/v1/push", push.RelayRequest{Handle: handle, Payload: payload, CollapseID: "m", TTL: 120})
		if res.StatusCode != 202 {
			t.Fatalf("push %d: %d %s", i, res.StatusCode, body)
		}
	}
	if len(fcm.got) != 2 || fcm.tokens != 1 {
		t.Fatalf("FCM got %d messages with %d token exchanges", len(fcm.got), fcm.tokens)
	}
	m := fcm.got[0].Message
	if m.Token != token || m.Data["m"] != payload || m.Android.Priority != "HIGH" || m.Android.TTL != "120s" || m.Android.CollapseKey != "m" {
		t.Fatalf("FCM message: %+v", m)
	}
	res, _ := post(t, srv.URL+"/v1/push", push.RelayRequest{Handle: register(t, srv.URL, "android", "gone"+strings.Repeat("y", 40), ""), Payload: payload})
	if res.StatusCode != http.StatusGone {
		t.Fatalf("unregistered token: %d", res.StatusCode)
	}
}

func TestRelayRegistration(t *testing.T) {
	apns, fcm := startAPNs(t), startFCM(t)
	_, srv := newTestRelay(t, apns, fcm)
	for _, bad := range []RegisterRequest{
		{App: "windows", Token: apnsToken},
		{App: "ios", Token: "short"},
		{App: "ios", Token: "zz" + apnsToken},
		{App: "ios", Token: apnsToken, Environment: "staging"},
	} {
		if res, body := post(t, srv.URL+"/v1/register", bad); res.StatusCode != 400 {
			t.Errorf("%+v: %d %s", bad, res.StatusCode, body)
		}
	}
	limited := false
	for range 12 {
		res, _ := post(t, srv.URL+"/v1/register", RegisterRequest{App: "ios", Token: apnsToken})
		limited = limited || res.StatusCode == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("no rate limit on registrations")
	}
	if res, err := http.Get(srv.URL + "/healthz"); err != nil || res.StatusCode != 200 {
		t.Fatalf("healthz: %v %v", res, err)
	}
}
