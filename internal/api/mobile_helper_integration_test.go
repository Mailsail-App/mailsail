//go:build integration

package api

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hpke"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/push"
	"github.com/mailsail-app/mailsail/pushrelay"
)

// fakePushRelay stands in for the official push relay: it records what
// servers post, and answers 410 for handles marked gone.
type fakePushRelay struct {
	srv  *httptest.Server
	mu   sync.Mutex
	got  []relayedPush
	gone map[string]bool
	fail map[string]int // handle → failures left before it succeeds
}

type relayedPush struct {
	push.RelayRequest
	At time.Time
}

func startFakePushRelay(t *testing.T) *fakePushRelay {
	f := &fakePushRelay{gone: map[string]bool{}, fail: map[string]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/push" {
			http.NotFound(w, r)
			return
		}
		var req push.RelayRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case f.gone[req.Handle]:
			w.WriteHeader(http.StatusGone)
			return
		case f.fail[req.Handle] > 0:
			f.fail[req.Handle]--
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		f.got = append(f.got, relayedPush{RelayRequest: req, At: time.Now()})
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakePushRelay) URL() string { return f.srv.URL }

// received lists what reached a handle.
func (f *fakePushRelay) received(handle string) []relayedPush {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []relayedPush
	for _, p := range f.got {
		if p.Handle == handle {
			out = append(out, p)
		}
	}
	return out
}

// testDevice is an app signed in with a device key.
type testDevice struct {
	*client
	Token string
	ID    string
	key   hpke.PrivateKey
}

// signInDevice signs an app in by password through the mobile API.
func (e *env) signInDevice(email, name string) *testDevice {
	e.t.Helper()
	var out mobileSignedIn
	e.client().post(MobilePrefix+"/login", map[string]any{"email": email, "password": testPassword,
		"device": map[string]string{"name": name, "platform": "ios", "model": "iPhone", "app_version": "1.0"}}).want(200).decode(&out)
	return e.deviceFor(out)
}

func (e *env) deviceFor(out mobileSignedIn) *testDevice {
	c := e.client()
	c.bearer, c.origin = out.Token, ""
	return &testDevice{client: c, Token: out.Token, ID: out.Device.ID.String()}
}

// registerPush registers the device for pushes with the fake relay under
// handle, with a fresh key pair.
func (d *testDevice) registerPush(handle string) {
	d.e.t.Helper()
	d.registerPushWith(d.e.relayer.URL(), handle)
}

// registerPushWith registers the device with a relay under a handle.
func (d *testDevice) registerPushWith(relayURL, handle string) {
	d.e.t.Helper()
	d.registerPushQuiet(relayURL, handle, nil)
}

// registerPushQuiet registers the device with times it wants no pushes at.
func (d *testDevice) registerPushQuiet(relayURL, handle string, quiet *push.Quiet) {
	d.e.t.Helper()
	k, err := hpke.DHKEM(ecdh.X25519()).GenerateKey()
	if err != nil {
		d.e.t.Fatal(err)
	}
	pub := k.PublicKey().Bytes()
	d.key = k
	d.do("PUT", MobilePrefix+"/push", push.Registration{Platform: "apns", Token: handle, RelayURL: relayURL,
		PublicKey: base64.StdEncoding.EncodeToString(pub), Environment: "sandbox", Quiet: quiet}).want(204)
}

// open decrypts a push payload with the device's key, as the app does.
func (d *testDevice) open(payload string) push.Preview {
	d.e.t.Helper()
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		d.e.t.Fatal(err)
	}
	plain, err := hpke.Open(d.key, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), []byte(push.Info), raw)
	if err != nil {
		d.e.t.Fatalf("decrypt push: %v", err)
	}
	var p push.Preview
	if err := json.Unmarshal(plain, &p); err != nil {
		d.e.t.Fatal(err)
	}
	return p
}

var _ = auth.DeviceKeyPrefix

// officialRelay is the real push relay (package pushrelay) delivering to a
// fake APNs, which records what Apple would get.
type officialRelay struct {
	relay *httptest.Server
	apns  *httptest.Server
	mu    sync.Mutex
	got   []apnsDelivery
}

type apnsDelivery struct {
	Token string
	Topic string
	Body  map[string]any
}

func startOfficialRelay(t *testing.T) *officialRelay {
	o := &officialRelay{}
	o.apns = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		o.mu.Lock()
		o.got = append(o.got, apnsDelivery{Token: strings.TrimPrefix(r.URL.Path, "/3/device/"), Topic: r.Header.Get("apns-topic"), Body: body})
		o.mu.Unlock()
	}))
	o.apns.EnableHTTP2 = true
	o.apns.StartTLS()
	t.Cleanup(o.apns.Close)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r, err := pushrelay.New(pushrelay.Config{
		HandleKey: bytes.Repeat([]byte{9}, 32),
		APNs:      &pushrelay.APNs{TeamID: "T", KeyID: "K", Key: key, ProductionURL: o.apns.URL, SandboxURL: o.apns.URL, Client: o.apns.Client()},
	}, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	o.relay = httptest.NewServer(r)
	t.Cleanup(o.relay.Close)
	return o
}

func (o *officialRelay) URL() string { return o.relay.URL }

func (o *officialRelay) deliveries() []apnsDelivery {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.got)
}
