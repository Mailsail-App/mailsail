package provider

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// fakeSESIdentities is the identities part of the SES v2 API.
type fakeSESIdentities struct {
	mu       sync.Mutex
	ids      map[string]map[string]any
	calls    []string
	keys     []string // DomainSigningPrivateKey values received
	denyMgmt bool
}

func (f *fakeSESIdentities) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	fail := func(status int, kind string) {
		w.Header().Set("X-Amzn-Errortype", kind)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"message":"`+kind+`"}`)
	}
	if f.denyMgmt {
		fail(403, "AccessDeniedException")
		return
	}
	const prefix = "/v2/email/identities"
	var body struct {
		EmailIdentity         string
		DkimSigningAttributes struct{ DomainSigningSelector, DomainSigningPrivateKey string }
		SigningAttributes     struct{ DomainSigningSelector, DomainSigningPrivateKey string }
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	switch {
	case r.Method == http.MethodPost && r.URL.Path == prefix:
		a := body.DkimSigningAttributes
		f.keys = append(f.keys, a.DomainSigningPrivateKey)
		id := map[string]any{"VerifiedForSendingStatus": false, "DkimAttributes": map[string]any{
			"Status": "PENDING", "SigningAttributesOrigin": "EXTERNAL", "Tokens": []string{a.DomainSigningSelector}}}
		f.ids[body.EmailIdentity] = id
		writeJSON(w, 200, id)
	case r.Method == http.MethodPut:
		name := r.URL.Path[len(prefix)+1 : len(r.URL.Path)-len("/dkim/signing")]
		f.keys = append(f.keys, body.SigningAttributes.DomainSigningPrivateKey)
		f.ids[name]["DkimAttributes"].(map[string]any)["Status"] = "PENDING"
		writeJSON(w, 200, map[string]any{})
	default:
		name := r.URL.Path[len(prefix)+1:]
		id, ok := f.ids[name]
		if !ok {
			fail(404, "NotFoundException")
			return
		}
		if r.Method == http.MethodDelete {
			delete(f.ids, name)
			writeJSON(w, 200, map[string]any{})
			return
		}
		writeJSON(w, 200, id)
	}
}

func TestSESRegistersDomains(t *testing.T) {
	f := &fakeSESIdentities{ids: map[string]map[string]any{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	ses := NewSES(SESConfig{Region: "eu-west-1", AccessKeyID: "AKID", SecretAccessKey: "s"}, srv.URL, nil).(DomainRegistrar)
	ctx := context.Background()

	rk, _ := rsa.GenerateKey(rand.Reader, 1024)
	pkcs8, _ := x509.MarshalPKCS8PrivateKey(rk)

	// New: added with Mailsail's key, as base64 PKCS #1.
	st, created, err := ses.RegisterDomain(ctx, "northquay.test", "ms1", pkcs8)
	if err != nil || !created || st.Verified || len(st.Records) != 0 {
		t.Fatalf("new: %+v %v %v", st, created, err)
	}
	der, err := base64.StdEncoding.DecodeString(f.keys[0])
	if err != nil {
		t.Fatal(err)
	}
	if got, err := x509.ParsePKCS1PrivateKey(der); err != nil || !got.Equal(rk) {
		t.Fatalf("key sent: %v", err)
	}

	// Known: asked, not changed; verified once SES says so.
	f.ids["northquay.test"]["VerifiedForSendingStatus"] = true
	st, created, err = ses.RegisterDomain(ctx, "northquay.test", "ms1", pkcs8)
	if err != nil || created || !st.Verified || len(f.keys) != 1 {
		t.Fatalf("known: %+v %v %v keys %d", st, created, err, len(f.keys))
	}

	// Given up on (FAILED) with our key: handed over again.
	f.ids["northquay.test"]["VerifiedForSendingStatus"] = false
	f.ids["northquay.test"]["DkimAttributes"].(map[string]any)["Status"] = "FAILED"
	if _, _, err = ses.RegisterDomain(ctx, "northquay.test", "ms1", pkcs8); err != nil || len(f.keys) != 2 {
		t.Fatalf("retry: %v keys %d", err, len(f.keys))
	}

	// Set up by hand with SES's own DKIM: never touched.
	f.ids["eastgate.test"] = map[string]any{"VerifiedForSendingStatus": false, "DkimAttributes": map[string]any{
		"Status": "FAILED", "SigningAttributesOrigin": "AWS_SES", "Tokens": []string{"abc", "def", "ghi"}}}
	if st, created, err = ses.RegisterDomain(ctx, "eastgate.test", "ms1", pkcs8); err != nil || created || st.Verified || len(f.keys) != 2 {
		t.Fatalf("by hand: %+v %v %v keys %d", st, created, err, len(f.keys))
	}

	// Removed; removing again is fine.
	for range 2 {
		if err := ses.RemoveDomain(ctx, "northquay.test"); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := f.ids["northquay.test"]; ok {
		t.Fatal("not removed")
	}

	// Credentials that may only send.
	f.denyMgmt = true
	if _, _, err := ses.RegisterDomain(ctx, "westpier.test", "ms1", pkcs8); !errors.Is(err, ErrNoDomainAccess) {
		t.Fatalf("no access: %v", err)
	}
}
