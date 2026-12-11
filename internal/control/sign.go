package control

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Request signing. Every control-plane request carries:
//
//	X-Mailsail-Timestamp  Unix seconds; at most SignatureWindow from the server's clock
//	X-Mailsail-Nonce      a fresh random value, never reused
//	X-Mailsail-Operator   who is acting: an operator's address, or a system such as "billing"
//	X-Mailsail-Signature  hex(HMAC-SHA256(key, canonical))
//
// where canonical is these lines joined by "\n": the method, the request
// URI (path and query, as sent), the timestamp, the nonce, the operator,
// and hex(SHA-256(body)).
const (
	HeaderTimestamp = "X-Mailsail-Timestamp"
	HeaderNonce     = "X-Mailsail-Nonce"
	HeaderOperator  = "X-Mailsail-Operator"
	HeaderSignature = "X-Mailsail-Signature"
)

// SignatureWindow is how far a request's timestamp may be from the
// server's clock.
const SignatureWindow = 5 * time.Minute

func canonical(method, uri, ts, nonce, operator string, body []byte) string {
	sum := sha256.Sum256(body)
	return strings.Join([]string{method, uri, ts, nonce, operator, hex.EncodeToString(sum[:])}, "\n")
}

func mac(key []byte, s string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(s))
	return hex.EncodeToString(m.Sum(nil))
}

// Sign adds the signature headers to req, reading and restoring its body.
// The hosted service's own systems use it to call the control plane.
func Sign(req *http.Request, key []byte, operator string, now time.Time) error {
	var body []byte
	if req.Body != nil {
		var err error
		if body, err = io.ReadAll(req.Body); err != nil {
			return err
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	n := make([]byte, 18)
	if _, err := rand.Read(n); err != nil {
		return err
	}
	ts, nonce := strconv.FormatInt(now.Unix(), 10), base64.RawURLEncoding.EncodeToString(n)
	req.Header.Set(HeaderTimestamp, ts)
	req.Header.Set(HeaderNonce, nonce)
	req.Header.Set(HeaderOperator, operator)
	req.Header.Set(HeaderSignature, mac(key, canonical(req.Method, req.URL.RequestURI(), ts, nonce, operator, body)))
	return nil
}

// verify checks the signature headers against body; it returns the
// operator and nonce, or a reason the request is refused.
func verify(r *http.Request, key, body []byte, now time.Time) (operator, nonce, reason string) {
	ts, nonce, operator, sig := r.Header.Get(HeaderTimestamp), r.Header.Get(HeaderNonce), r.Header.Get(HeaderOperator), r.Header.Get(HeaderSignature)
	if ts == "" || nonce == "" || operator == "" || sig == "" {
		return "", "", "missing signature headers"
	}
	if len(nonce) < 16 || len(nonce) > 100 || len(operator) > 200 {
		return "", "", "bad nonce or operator"
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return "", "", "bad timestamp"
	}
	if d := now.Sub(time.Unix(sec, 0)); d > SignatureWindow || d < -SignatureWindow {
		return "", "", "timestamp outside the window"
	}
	want := mac(key, canonical(r.Method, r.URL.RequestURI(), ts, nonce, operator, body))
	if !hmac.Equal([]byte(want), []byte(strings.ToLower(sig))) {
		return "", "", "bad signature"
	}
	return operator, nonce, ""
}
